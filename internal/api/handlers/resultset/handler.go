package resultset

// 结果集的 REST 面。MCP 那四个工具（create/get/list/delete）走的是同一个仓库，
// 这里补 REST 是因为界面要用 —— 只有 MCP 的话，结果集只有 agent 能用。

import (
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/api/response"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/repositories/resultset"
	"github.com/Autumn-27/ScopeSentry/internal/services/assets/asset"
	"github.com/Autumn-27/ScopeSentry/internal/services/assets/root_domain"
	"github.com/Autumn-27/ScopeSentry/internal/services/assets/subdomain"
	"github.com/Autumn-27/ScopeSentry/internal/services/assets/url"
	"github.com/gin-gonic/gin"
	"time"
)

var repo = resultset.NewRepository()

type createRequest struct {
	Items     []string `json:"items"`
	AssetType string   `json:"assetType"`
	IDs       []string `json:"ids"`
	Type      string   `json:"type"`
	Note      string   `json:"note"`
}

// resolveByIDs 把「选中的资产 ObjectID」解析成目标串。
// 复用任务创建那套 GetTaskTargetByIDs，避免界面自己按索引猜字段名（猜错就存进一堆空值）。
func resolveByIDs(c *gin.Context, assetType string, ids []string) ([]string, error) {
	switch assetType {
	case "asset":
		raw, err := asset.NewService().GetTaskTargetByIDs(c.Request.Context(), ids)
		if err != nil {
			return nil, err
		}
		return splitLines(raw), nil
	case "RootDomain":
		raw, err := root_domain.NewService().GetTaskTargetByIDs(c.Request.Context(), ids)
		if err != nil {
			return nil, err
		}
		return splitLines(raw), nil
	case "subdomain":
		raw, err := subdomain.NewService().GetTaskTargetByIDs(c.Request.Context(), ids)
		if err != nil {
			return nil, err
		}
		return splitLines(raw), nil
	case "UrlScan":
		raw, err := url.NewService().GetTaskTargetByIDs(c.Request.Context(), ids)
		if err != nil {
			return nil, err
		}
		return splitLines(raw), nil
	default:
		return nil, errUnsupportedType
	}
}

var errUnsupportedType = &unsupportedTypeError{}

type unsupportedTypeError struct{}

func (e *unsupportedTypeError) Error() string {
	return "该资产类型暂不支持按选中项保存结果集（支持 asset / RootDomain / subdomain / UrlScan）"
}

func splitLines(raw string) []string {
	parts := strings.Split(raw, "\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, strings.TrimSpace(p))
		}
	}
	return out
}

// Create 保存结果集：items 优先；没给 items 就用 assetType + ids 解析。
func Create(c *gin.Context) {
	var req createRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}
	items := req.Items
	if len(normalize(items)) == 0 {
		if len(req.IDs) == 0 {
			response.BadRequest(c, "api.invalid_params", errNoItems)
			return
		}
		resolved, err := resolveByIDs(c, req.AssetType, req.IDs)
		if err != nil {
			response.BadRequest(c, "api.invalid_params", err)
			return
		}
		items = resolved
	}
	items = normalize(items)
	if len(items) == 0 {
		response.BadRequest(c, "api.invalid_params", errNoItems)
		return
	}
	if len(items) > models.ResultSetMaxItems {
		response.BadRequest(c, "api.invalid_params", errTooMany)
		return
	}
	rs := &models.ResultSet{
		Items: items, Type: strings.TrimSpace(req.Type), Total: len(items),
		Note: strings.TrimSpace(req.Note), CreatedBy: "ui", CreatedAt: time.Now(),
	}
	id, err := repo.Create(c.Request.Context(), rs)
	if err != nil {
		response.InternalServerError(c, "api.export_failed", err)
		return
	}
	response.Success(c, gin.H{"resultSetId": id, "total": len(items), "type": rs.Type}, "api.success")
}

var errNoItems = &simpleErr{"没有可保存的目标（items 为空，或选中的资产解析不出目标）"}
var errTooMany = &simpleErr{"超过单个结果集上限 5000 条"}

type simpleErr struct{ msg string }

func (e *simpleErr) Error() string { return e.msg }

func normalize(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, v := range items {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func List(c *gin.Context) {
	limit := 50
	list, err := repo.List(c.Request.Context(), limit)
	if err != nil {
		response.InternalServerError(c, "api.get_failed", err)
		return
	}
	response.Success(c, gin.H{"list": list, "total": len(list)}, "api.success")
}

func Detail(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		response.BadRequest(c, "api.invalid_params", errNoItems)
		return
	}
	rs, err := repo.GetByID(c.Request.Context(), id)
	if err != nil {
		response.NotFound(c, "api.not_found", nil)
		return
	}
	response.Success(c, rs, "api.success")
}

type deleteRequest struct {
	IDs     []string `json:"ids"`
	Confirm bool     `json:"confirm"`
}

func Delete(c *gin.Context) {
	var req deleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}
	if !req.Confirm {
		response.BadRequest(c, "api.invalid_params", &simpleErr{"删除结果集需要 confirm=true"})
		return
	}
	deleted := 0
	for _, id := range req.IDs {
		ok, err := repo.DeleteByID(c.Request.Context(), strings.TrimSpace(id))
		if err == nil && ok {
			deleted++
		}
	}
	response.Success(c, gin.H{"deleted": deleted}, "api.success")
}
