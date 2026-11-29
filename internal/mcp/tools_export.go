package mcp

// 批量导出（CSV）的 MCP 入口。
//
// 为什么需要：MCP 原先只有两条导出路径 —— create_export_task（index 走 helper.SearchKey 的 13 个检索索引）
// 与 export_task_workbook（按任务名导五个集合）。而 REST 的 /api/export/batch 覆盖的是 15 个 batch 类型
// （exportSpecs），两者不是同一个集合：preview_batch_export 能预览 15 个，却没有对应的「真的导出」，
// 于是 fileleak / npoc_service 这两张表在 MCP 侧永远导不出来（它们不在 SearchKey 里）。
//
// 做法：Prepare 出计划（列、命中行数、集合），后台流式写 CSV 到导出目录，并登记进导出记录 ——
// 这样 list_export_records 看得到、REST /api/export/download 取得到、delete_export_files 删得掉。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/config"
	"github.com/Autumn-27/ScopeSentry/internal/logger"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/services/export"
	"github.com/Autumn-27/ScopeSentry/internal/utils/helper"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type exportBatchCSVInput struct {
	Type      string   `json:"type" jsonschema:"batch 导出类型（与 get_export_fields 的集合名不是同一套）；传错会返回 supported 列表"`
	Project   string   `json:"project,omitempty" jsonschema:"只导该项目（项目名）"`
	TaskName  string   `json:"taskName,omitempty" jsonschema:"只导该任务的产出（任务名，不是任务 ID）"`
	StartTime string   `json:"startTime,omitempty" jsonschema:"起始时间 YYYY-MM-DD HH:MM:SS（含）"`
	EndTime   string   `json:"endTime,omitempty" jsonschema:"结束时间 YYYY-MM-DD HH:MM:SS（含）"`
	Fields    []string `json:"fields,omitempty" jsonschema:"限定列；留空用该类数据默认列（可用 preview_batch_export 的 availableFields 查）"`
}

func exportBatchCSV(ctx context.Context, _ *mcp.CallToolRequest, input exportBatchCSVInput) (*mcp.CallToolResult, any, error) {
	if d.exportService == nil {
		return errorResult("导出服务未初始化", nil)
	}
	exportType := strings.TrimSpace(input.Type)
	if exportType == "" {
		return errorResult("type 不能为空", nil)
	}

	plan, err := export.NewBatchService().Prepare(ctx, models.BatchExportRequest{
		Type:      exportType,
		Project:   strings.TrimSpace(input.Project),
		TaskName:  strings.TrimSpace(input.TaskName),
		StartTime: strings.TrimSpace(input.StartTime),
		EndTime:   strings.TrimSpace(input.EndTime),
		Fields:    input.Fields,
	})
	if err != nil {
		return errorResult("准备批量导出失败", err)
	}

	fileName := uuid.NewString() + ".csv"
	if err := d.exportService.CreateExportTask(ctx, &models.ExportTask{
		FileName:   fileName,
		CreateTime: helper.GetNowTimeString(),
		Quantity:   int(plan.RowCount),
		DataType:   "batch:" + plan.Type,
		FileType:   "csv",
		State:      0,
	}); err != nil {
		return errorResult("创建导出记录失败", err)
	}

	// 与 export_task_workbook 一致：大表可能几十万行，不能让调用方等在这里。
	go func(p *export.ExportPlan, fileName string) {
		bg := context.Background()
		path := filepath.Join(config.GlobalConfig.System.ExportPath(), fileName)
		f, ferr := os.Create(path)
		if ferr != nil {
			logger.Error("mcp export_batch_csv: create file: " + ferr.Error())
			return
		}
		written, serr := p.Stream(bg, f)
		_ = f.Close()
		if serr != nil {
			logger.Error("mcp export_batch_csv: stream: " + serr.Error())
			return
		}
		info, statErr := os.Stat(path)
		if statErr != nil {
			logger.Error("mcp export_batch_csv: stat: " + statErr.Error())
			return
		}
		if err := d.exportService.FinishExportTask(bg, fileName, float64(info.Size())/1024/1024); err != nil {
			logger.Error("mcp export_batch_csv: finish: " + err.Error())
		}
		logger.Info(fmt.Sprintf("mcp export_batch_csv: %s done type=%s rows=%d bytes=%d", fileName, p.Type, written, info.Size()))
	}(plan, fileName)

	return jsonToolResult(ginH{
		"ok": true, "fileName": fileName, "format": "csv",
		"type": plan.Type, "collection": plan.Collection,
		"columns": plan.Fields, "rows": plan.RowCount,
		"startTime": strings.TrimSpace(input.StartTime), "endTime": strings.TrimSpace(input.EndTime),
		"note": "文件在后台写；用 list_export_records 看 state（1=完成），再用 REST /api/export/download 取",
	})
}
