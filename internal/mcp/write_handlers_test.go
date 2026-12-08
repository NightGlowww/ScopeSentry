package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/repositories/resultset"
	"github.com/Autumn-27/ScopeSentry/internal/services/project"
	taskCommon "github.com/Autumn-27/ScopeSentry/internal/services/task/common"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/scheduler"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/task"
	"github.com/gin-gonic/gin"
	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

type fakeTaskService struct {
	task.Service
	exists bool
	err    error
}

func (f *fakeTaskService) CheckTaskNameExists(_ *gin.Context, _ string) (bool, error) {
	return f.exists, f.err
}

type fakeTaskCommonService struct {
	taskCommon.Service
	inserted *models.Task
	id       string
	err      error
}

func (f *fakeTaskCommonService) Insert(_ context.Context, t *models.Task) (string, error) {
	f.inserted = t
	if f.err != nil {
		return "", f.err
	}
	if f.id != "" {
		return f.id, nil
	}
	return "task-id-1", nil
}

type fakeSchedulerService struct {
	scheduler.Service
	created *models.Task
	err     error
}

func (f *fakeSchedulerService) CreateScheduledTask(_ *gin.Context, req *models.Task) error {
	req.ID = primitive.NewObjectID()
	f.created = req
	return f.err
}

type fakeResultSetRepo struct {
	resultset.Repository
	sets map[string]*models.ResultSet
	err  error
}

func (f *fakeResultSetRepo) GetByID(_ context.Context, id string) (*models.ResultSet, error) {
	if f.err != nil {
		return nil, f.err
	}
	rs, ok := f.sets[id]
	if !ok {
		return nil, errors.New("result set not found")
	}
	return rs, nil
}

type fakeProjectService struct {
	project.Service
	projects     map[string]*models.Project
	targets      map[string]string
	findErr      error
	getTargetErr error
	deleteCalls  [][]string
	deleteAssets []bool
	deleteErr    error
	updatedReq   *models.UpdateProject
	updateErr    error
}

func (f *fakeProjectService) FindByID(_ context.Context, id string) (*models.Project, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	return f.projects[id], nil
}

func (f *fakeProjectService) ListProjectsForBind(_ context.Context) ([]models.Project, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	out := make([]models.Project, 0, len(f.projects))
	for _, p := range f.projects {
		if p != nil {
			out = append(out, *p)
		}
	}
	return out, nil
}

func (f *fakeProjectService) GetTarget(_ *gin.Context, id string) (string, error) {
	if f.getTargetErr != nil {
		return "", f.getTargetErr
	}
	t, ok := f.targets[id]
	if !ok {
		return "", mongo.ErrNoDocuments
	}
	return t, nil
}

func (f *fakeProjectService) DeleteProjects(_ *gin.Context, ids []string, delA bool) error {
	f.deleteCalls = append(f.deleteCalls, append([]string(nil), ids...))
	f.deleteAssets = append(f.deleteAssets, delA)
	return f.deleteErr
}

func (f *fakeProjectService) UpdateProject(_ *gin.Context, p *models.UpdateProject) error {
	f.updatedReq = p
	if f.updateErr != nil {
		return f.updateErr
	}
	if cur, ok := f.projects[p.ID]; ok {
		cur.Name = p.Name
		cur.Tag = p.Tag
		cur.Logo = p.Logo
		cur.ScheduledTasks = p.ScheduledTasks
		cur.Hour = p.Hour
		cur.AllNode = p.AllNode
		cur.Node = p.Node
		cur.Duplicates = p.Duplicates
		cur.Ignore = p.Ignore
		cur.Template = p.Template
		cur.Tp = p.Tp
		cur.RootDomains = p.RootDomains
		cur.AssetCount = p.AssetCount
		f.targets[p.ID] = p.Target
	}
	return nil
}

func decodeToolJSON(t *testing.T, res *gomcp.CallToolResult) map[string]any {
	t.Helper()
	if res == nil || len(res.Content) == 0 {
		t.Fatalf("empty CallToolResult: %+v", res)
	}
	tc, ok := res.Content[0].(*gomcp.TextContent)
	if !ok {
		t.Fatalf("unexpected content type %T", res.Content[0])
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(tc.Text), &out); err != nil {
		t.Fatalf("unmarshal tool output %q: %v", tc.Text, err)
	}
	return out
}

func toolErrorText(t *testing.T, res *gomcp.CallToolResult) string {
	t.Helper()
	if res == nil || !res.IsError || len(res.Content) == 0 {
		t.Fatalf("expected error CallToolResult, got %+v", res)
	}
	tc, ok := res.Content[0].(*gomcp.TextContent)
	if !ok {
		t.Fatalf("unexpected content type %T", res.Content[0])
	}
	return tc.Text
}

func TestCreateScanTaskAllNodeAndValidation(t *testing.T) {
	origTaskSvc := d.taskService
	origCommonSvc := d.taskCommonService
	t.Cleanup(func() {
		d.taskService = origTaskSvc
		d.taskCommonService = origCommonSvc
	})

	commonSvc := &fakeTaskCommonService{id: "task-allnode-1"}
	d.taskService = &fakeTaskService{}
	d.taskCommonService = commonSvc

	// 1. 空白 name 必须被拒
	res, _, err := createScanTask(context.Background(), nil, createScanTaskInput{
		Name:    "   ",
		AllNode: true,
		Target:  "example.com",
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if txt := toolErrorText(t, res); !strings.Contains(txt, "不能为空") {
		t.Fatalf("expected 不能为空 error, got %q", txt)
	}

	// 2. allNode=false 且 node 全为空白时必须被拒
	res, _, err = createScanTask(context.Background(), nil, createScanTaskInput{
		Name:    "task-no-node",
		Node:    []string{"  "},
		AllNode: false,
		Target:  "example.com",
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if txt := toolErrorText(t, res); !strings.Contains(txt, "不能为空") {
		t.Fatalf("expected 不能为空 error, got %q", txt)
	}

	// 3. 走真实 MCP 协议栈 + schema 校验：allNode=true 且完全不传 node 字段也必须放行
	ctx := context.Background()
	srv := newServer(nil)
	st, ct := gomcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := gomcp.NewClient(&gomcp.Implementation{Name: "unit-client", Version: "0.0.1"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	callRes, err := cs.CallTool(ctx, &gomcp.CallToolParams{
		Name: "create_scan_task",
		Arguments: map[string]any{
			"name":    "task-allnode",
			"allNode": true,
			"target":  "example.com",
		},
	})
	if err != nil {
		t.Fatalf("CallTool create_scan_task failed: %v", err)
	}
	if callRes.IsError {
		t.Fatalf("create_scan_task with allNode=true returned tool error: %s", toolErrorText(t, callRes))
	}
	got := decodeToolJSON(t, callRes)
	if got["success"] != true || got["id"] != "task-allnode-1" {
		t.Fatalf("unexpected tool result: %+v", got)
	}
	if commonSvc.inserted == nil || !commonSvc.inserted.AllNode || len(commonSvc.inserted.Node) != 0 {
		t.Fatalf("unexpected taskModel passed to Insert: %+v", commonSvc.inserted)
	}
}

func TestCreateScanTaskResultSetIDWiring(t *testing.T) {
	origTaskSvc := d.taskService
	origCommonSvc := d.taskCommonService
	origSchedSvc := d.schedulerService
	origRepoFactory := newResultSetRepo
	t.Cleanup(func() {
		d.taskService = origTaskSvc
		d.taskCommonService = origCommonSvc
		d.schedulerService = origSchedSvc
		newResultSetRepo = origRepoFactory
	})

	rsRepo := &fakeResultSetRepo{
		sets: map[string]*models.ResultSet{
			"rs-1": {ID: "rs-1", Items: []string{"a.example.com", "b.example.com"}},
		},
	}
	newResultSetRepo = func() resultset.Repository { return rsRepo }

	// 1. 同时给 resultSetId 和 target 必须被拒
	d.taskService = &fakeTaskService{}
	res, _, err := createScanTask(context.Background(), nil, createScanTaskInput{
		Name:        "task-rs-conflict",
		AllNode:     true,
		Target:      "c.example.com",
		ResultSetID: "rs-1",
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if txt := toolErrorText(t, res); !strings.Contains(txt, "不能同时给") {
		t.Fatalf("expected conflict error, got %q", txt)
	}

	// 2. 一次性任务：填入 Target 且写入 ResultSetID
	commonSvc := &fakeTaskCommonService{id: "task-rs-once"}
	d.taskCommonService = commonSvc
	res, _, err = createScanTask(context.Background(), nil, createScanTaskInput{
		Name:        "task-rs-once",
		Node:        []string{"node-1"},
		ResultSetID: "  rs-1  ",
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected tool error: %s", toolErrorText(t, res))
	}
	if commonSvc.inserted == nil {
		t.Fatal("expected taskCommonService.Insert to be called")
	}
	if commonSvc.inserted.ResultSetID != "rs-1" {
		t.Fatalf("ResultSetID=%q, want rs-1", commonSvc.inserted.ResultSetID)
	}
	if commonSvc.inserted.Target != "a.example.com\nb.example.com" || commonSvc.inserted.TargetSource != "general" {
		t.Fatalf("unexpected target/source: target=%q source=%q", commonSvc.inserted.Target, commonSvc.inserted.TargetSource)
	}

	// 3. 计划任务：保留 ResultSetID 且不把 Target 冻结成创建瞬间的 items
	schedSvc := &fakeSchedulerService{}
	d.schedulerService = schedSvc
	res, _, err = createScanTask(context.Background(), nil, createScanTaskInput{
		Name:           "task-rs-sched",
		AllNode:        true,
		ResultSetID:    "rs-1",
		ScheduledTasks: true,
		CycleType:      "daily",
		Hour:           2,
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected tool error: %s", toolErrorText(t, res))
	}
	if schedSvc.created == nil {
		t.Fatal("expected schedulerService.CreateScheduledTask to be called")
	}
	if schedSvc.created.ResultSetID != "rs-1" {
		t.Fatalf("scheduled ResultSetID=%q, want rs-1", schedSvc.created.ResultSetID)
	}
	if schedSvc.created.Target != "" {
		t.Fatalf("scheduled task Target must stay empty so each tick re-reads ResultSetID, got %q", schedSvc.created.Target)
	}
	if schedSvc.created.TargetSource != "general" {
		t.Fatalf("scheduled TargetSource=%q, want general", schedSvc.created.TargetSource)
	}
}

func TestCreateScanTaskScheduledAutoBind(t *testing.T) {
	origTaskSvc := d.taskService
	origSchedSvc := d.schedulerService
	origProjSvc := d.projectService
	t.Cleanup(func() {
		d.taskService = origTaskSvc
		d.schedulerService = origSchedSvc
		d.projectService = origProjSvc
	})

	pid := primitive.NewObjectID()
	d.taskService = &fakeTaskService{}
	schedSvc := &fakeSchedulerService{}
	d.schedulerService = schedSvc
	d.projectService = &fakeProjectService{
		projects: map[string]*models.Project{
			pid.Hex(): {ID: pid, Name: "acme", RootDomains: []string{"acme.com"}},
		},
	}

	res, _, err := createScanTask(context.Background(), nil, createScanTaskInput{
		Name:           "sched-acme",
		AllNode:        true,
		Target:         "app.acme.com",
		ScheduledTasks: true,
		CycleType:      "daily",
		Hour:           3,
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected tool error: %s", toolErrorText(t, res))
	}
	if schedSvc.created == nil || schedSvc.created.BindProject != pid.Hex() {
		t.Fatalf("scheduled created BindProject = %+v, want %s", schedSvc.created, pid.Hex())
	}
	got := decodeToolJSON(t, res)
	if got["bindProject"] != pid.Hex() {
		t.Fatalf("tool result bindProject = %v, want %s", got["bindProject"], pid.Hex())
	}
}

func TestDeleteProjectsHitsAndMissing(t *testing.T) {
	origProjSvc := d.projectService
	t.Cleanup(func() { d.projectService = origProjSvc })

	// 1. 全部不存在时报错，且不调用 DeleteProjects
	svc := &fakeProjectService{
		projects: map[string]*models.Project{},
		targets:  map[string]string{},
	}
	d.projectService = svc
	res, _, err := deleteProjects(context.Background(), nil, deleteProjectsInput{
		IDs: []string{"missing-1", "missing-2"},
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if txt := toolErrorText(t, res); !strings.Contains(txt, "项目不存在") {
		t.Fatalf("expected 项目不存在, got %q", txt)
	}
	if len(svc.deleteCalls) != 0 {
		t.Fatalf("DeleteProjects should not be called when 0 hits: %+v", svc.deleteCalls)
	}

	// 2. FindByID 返回真实 DB 错误时不能伪装成项目不存在
	svc.findErr = errors.New("mongo timeout")
	res, _, err = deleteProjects(context.Background(), nil, deleteProjectsInput{
		IDs: []string{"p1"},
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if txt := toolErrorText(t, res); !strings.Contains(txt, "查询项目失败") {
		t.Fatalf("expected 查询项目失败, got %q", txt)
	}

	// 3. 部分命中 + 重复 id：只删命中的且去重，返回 deleted=1 与 missing=["missing-1"]
	svc = &fakeProjectService{
		projects: map[string]*models.Project{
			"p1": {ID: primitive.NewObjectID(), Name: "proj-1"},
		},
		targets: map[string]string{}, // 故意不放 targets，验证不依赖 ProjectTargetData
	}
	d.projectService = svc
	res, _, err = deleteProjects(context.Background(), nil, deleteProjectsInput{
		IDs:          []string{"p1", "missing-1", " p1 "},
		DeleteAssets: true,
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected tool error: %s", toolErrorText(t, res))
	}
	got := decodeToolJSON(t, res)
	if got["ok"] != true || got["deleted"] != float64(1) || got["deleteAssets"] != true {
		t.Fatalf("unexpected delete response: %+v", got)
	}
	missingRaw, ok := got["missing"].([]any)
	if !ok || len(missingRaw) != 1 || missingRaw[0] != "missing-1" {
		t.Fatalf("expected missing=[missing-1], got %+v", got["missing"])
	}
	if len(svc.deleteCalls) != 1 || len(svc.deleteCalls[0]) != 1 || svc.deleteCalls[0][0] != "p1" {
		t.Fatalf("expected DeleteProjects called with [p1], got %+v", svc.deleteCalls)
	}
}

func TestUpdateProjectErrNoDocumentsAndPreserveAssetCount(t *testing.T) {
	origProjSvc := d.projectService
	t.Cleanup(func() { d.projectService = origProjSvc })

	oid := primitive.NewObjectID()
	id := oid.Hex()
	svc := &fakeProjectService{
		projects: map[string]*models.Project{
			id: {
				ID:          oid,
				Name:        "alpha",
				Tag:         "old-tag",
				Tp:          "project",
				RootDomains: []string{"example.com"},
				AssetCount:  42,
			},
		},
		targets: map[string]string{}, // GetTarget 将返回 mongo.ErrNoDocuments
	}
	d.projectService = svc

	// 1. GetTarget 返回 mongo.ErrNoDocuments 时按空目标继续，并保留 AssetCount/Tp/RootDomains
	newTag := "new-tag"
	res, _, err := updateProject(context.Background(), nil, updateProjectInput{
		ID:  id,
		Tag: &newTag,
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected tool error: %s", toolErrorText(t, res))
	}
	if svc.updatedReq == nil {
		t.Fatal("expected UpdateProject to be called")
	}
	if svc.updatedReq.Target != "" {
		t.Fatalf("expected empty Target when ErrNoDocuments, got %q", svc.updatedReq.Target)
	}
	if svc.updatedReq.AssetCount != 42 {
		t.Fatalf("expected AssetCount=42 preserved, got %d", svc.updatedReq.AssetCount)
	}
	if svc.updatedReq.Tp != "project" || len(svc.updatedReq.RootDomains) != 1 || svc.updatedReq.RootDomains[0] != "example.com" {
		t.Fatalf("expected Tp and RootDomains preserved, got tp=%q roots=%v", svc.updatedReq.Tp, svc.updatedReq.RootDomains)
	}
	if svc.updatedReq.Tag != "new-tag" || svc.updatedReq.Name != "alpha" {
		t.Fatalf("unexpected updated fields: %+v", svc.updatedReq)
	}
	got := decodeToolJSON(t, res)
	projMap, _ := got["project"].(map[string]any)
	if projMap["assetCount"] != float64(42) {
		t.Fatalf("expected readback project.assetCount=42, got %+v", projMap["assetCount"])
	}

	// 2. GetTarget 返回非 ErrNoDocuments 的真实错误时必须报错
	svc.getTargetErr = errors.New("connection reset")
	res, _, err = updateProject(context.Background(), nil, updateProjectInput{
		ID:  id,
		Tag: &newTag,
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if txt := toolErrorText(t, res); !strings.Contains(txt, "读取项目目标失败") {
		t.Fatalf("expected 读取项目目标失败, got %q", txt)
	}
}
