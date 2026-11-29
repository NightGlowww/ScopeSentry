package vulnverify

// 隔离区的读与处置（2026-11-30）。
//
// 背景：自动核验把证据不成立的候选挪进 vulnerabilityQuarantine 之后，
// 这条链路就断了——写进去 85 条，却没有任何读或处置入口：
// 界面上只有 quality-report 的一个数字，MCP 侧一个工具都没有。
// 结果是人（和 Agent）只能看着总数猜，既不能确认也不能否定，等于写进黑洞。
//
// 处置语义（与 vulnerability.status 的既有取值对齐）：
//   confirm → 从隔离区移回 vulnerability，status=5 已确认、statusSource=human
//   reject  → 留在隔离区但标记 status=6 已处理（保留审计痕迹，可 reopen）
//   reopen  → 回到 status=1 未处理，重新进入待复核队列
//
// 所有处置都写 operator 与时间：谁把一条被挡下的候选放回看板，这件事必须能追。

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/logger"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	QuarantineCollection    = "vulnerabilityQuarantine"
	VulnerabilityCollection = "vulnerability"
)

// QuarantineQuery 隔离区列表查询。字段与库里实际存的列对齐（url/taskName/level/vulname/reason/status）。
type QuarantineQuery struct {
	Keyword   string
	Reason    string
	Level     string
	TaskName  string
	Status    *int
	PageIndex int
	PageSize  int
}

// TriageResult 处置回执：每一条都给出真实改到的数量，不拿请求条数冒充结果。
type TriageResult struct {
	Action    string   `json:"action"`
	Requested int      `json:"requested"`
	Confirmed int      `json:"confirmed"`
	Rejected  int      `json:"rejected"`
	Reopened  int      `json:"reopened"`
	Missing   []string `json:"missing,omitempty"`
}

// NormalizeTriageAction 只接受三个受控动作，其余一律拒。
// 不直接透传字符串：动作决定数据往哪个集合走，拼错的字符串必须报错而不是静默无操作。
func NormalizeTriageAction(action string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "confirm", "confirmed", "approve":
		return "confirm", nil
	case "reject", "rejected", "deny":
		return "reject", nil
	case "reopen", "reopen_pending", "pending":
		return "reopen", nil
	default:
		return "", fmt.Errorf("action 只能是 confirm / reject / reopen")
	}
}

// ListQuarantine 分页列出隔离区记录。
func ListQuarantine(ctx context.Context, q QuarantineQuery) ([]bson.M, int64, error) {
	if mongodb.DB == nil {
		return nil, 0, fmt.Errorf("db not ready")
	}
	col := mongodb.DB.Collection(QuarantineCollection)
	filter := bson.M{}
	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		filter["$or"] = bson.A{
			bson.M{"url": primitive.Regex{Pattern: regexp.QuoteMeta(kw), Options: "i"}},
			bson.M{"vulname": primitive.Regex{Pattern: regexp.QuoteMeta(kw), Options: "i"}},
			bson.M{"matched": primitive.Regex{Pattern: regexp.QuoteMeta(kw), Options: "i"}},
		}
	}
	if v := strings.TrimSpace(q.Reason); v != "" {
		filter["reason"] = v
	}
	if v := strings.TrimSpace(q.Level); v != "" {
		filter["level"] = v
	}
	if v := strings.TrimSpace(q.TaskName); v != "" {
		filter["taskName"] = v
	}
	if q.Status != nil {
		filter["status"] = *q.Status
	}
	total, err := col.CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	opts := options.Find().SetSkip(int64((q.PageIndex - 1) * q.PageSize)).SetLimit(int64(q.PageSize)).
		SetSort(bson.D{{Key: "time", Value: -1}, {Key: "_id", Value: -1}})
	cur, err := col.Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, err
	}
	var rows []bson.M
	if err := cur.All(ctx, &rows); err != nil {
		return nil, 0, err
	}
	// 统一暴露 id：库里字段是 _id（ObjectID），直接吐给 REST/MCP/前端会得到三种写法
	// （前端读不到 row.id → 传 undefined → 处置接口回「已经该状态」，一次静默的空操作）。
	// 2026-11-30 实测就是这么踩到的：界面上点「忽略」提示已处理，实际一条都没动。
	for _, row := range rows {
		if oid, ok := row["_id"].(primitive.ObjectID); ok {
			row["id"] = oid.Hex()
		}
	}
	return rows, total, nil
}

// TriageQuarantine 处置隔离区记录：confirm 放回看板、reject 标记已处理、reopen 回到待复核。
func TriageQuarantine(ctx context.Context, ids []string, action, operator string) (TriageResult, error) {
	res := TriageResult{Requested: len(ids)}
	if mongodb.DB == nil {
		return res, fmt.Errorf("db not ready")
	}
	act, err := NormalizeTriageAction(action)
	if err != nil {
		return res, err
	}
	res.Action = act
	if operator == "" {
		operator = "unknown"
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	quar := mongodb.DB.Collection(QuarantineCollection)
	vuln := mongodb.DB.Collection(VulnerabilityCollection)

	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		oid, oerr := primitive.ObjectIDFromHex(id)
		if oerr != nil {
			res.Missing = append(res.Missing, id)
			continue
		}
		var doc bson.M
		if ferr := quar.FindOne(ctx, bson.M{"_id": oid}).Decode(&doc); ferr != nil {
			res.Missing = append(res.Missing, id)
			continue
		}

		switch act {
		case "confirm":
			// 放回看板：以 hash 去重，避免同一条候选被确认两次出现两份记录
			doc["status"] = 5
			doc["statusSource"] = "human"
			doc["confirmedBy"] = "human:" + operator
			doc["confirmedAt"] = now
			doc["releasedFrom"] = QuarantineCollection
			doc["releasedBy"] = operator
			doc["releasedAt"] = now
			delete(doc, "reason")
			delete(doc, "quarantinedAt")
			hash, _ := doc["hash"].(string)
			if hash != "" {
				if _, uerr := vuln.ReplaceOne(ctx, bson.M{"hash": hash}, doc, options.Replace().SetUpsert(true)); uerr != nil {
					return res, fmt.Errorf("放回看板失败（%s）: %w", id, uerr)
				}
			} else {
				if _, ierr := vuln.InsertOne(ctx, doc); ierr != nil {
					return res, fmt.Errorf("放回看板失败（%s）: %w", id, ierr)
				}
			}
			if _, derr := quar.DeleteOne(ctx, bson.M{"_id": oid}); derr != nil {
				return res, fmt.Errorf("移除隔离记录失败（%s）: %w", id, derr)
			}
			res.Confirmed++
		case "reject":
			ur, uerr := quar.UpdateOne(ctx, bson.M{"_id": oid}, bson.M{"$set": bson.M{
				"status": 6, "rejectedBy": operator, "rejectedAt": now,
			}})
			if uerr != nil {
				return res, fmt.Errorf("标记已处理失败（%s）: %w", id, uerr)
			}
			if ur.ModifiedCount > 0 {
				res.Rejected++
			}
		case "reopen":
			ur, uerr := quar.UpdateOne(ctx, bson.M{"_id": oid}, bson.M{"$set": bson.M{"status": 1},
				"$unset": bson.M{"rejectedBy": "", "rejectedAt": ""}})
			if uerr != nil {
				return res, fmt.Errorf("重新排队失败（%s）: %w", id, uerr)
			}
			if ur.ModifiedCount > 0 {
				res.Reopened++
			}
		}
	}
	// 一条都没匹配上必须报错，不能回一堆 0 让调用方以为「处理过了」：
	// 前端曾把这种回执显示成「已经是该状态」，其实请求里根本没有有效 id（2026-11-30 踩到）。
	if res.Confirmed+res.Rejected+res.Reopened == 0 && len(res.Missing) == res.Requested && res.Requested > 0 {
		return res, fmt.Errorf("没有匹配的隔离区记录（id 不存在或已放回看板）")
	}
	if res.Confirmed+res.Rejected+res.Reopened > 0 {
		logger.Info(fmt.Sprintf("vulnverify: quarantine triage action=%s operator=%s confirmed=%d rejected=%d reopened=%d",
			act, operator, res.Confirmed, res.Rejected, res.Reopened))
	}
	return res, nil
}
