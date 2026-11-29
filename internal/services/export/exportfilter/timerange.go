// Package exportfilter 提供导出查询条件的纯逻辑（issue #261）。
package exportfilter

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/bson"
)

// TimeLayout 是资产/漏洞等集合里 time 字段的格式。
// 同格式下字典序即时间序，所以可以直接用字符串比较做范围过滤。
const TimeLayout = "2006-01-02 15:04:05"

// ApplyTimeRange 把导出时间范围并进查询条件（issue #261），时间字段默认叫 time。
//
// 集合的时间字段不都叫 time：asset_fileleak / asset_npoc_service 只有 insert_time。
// 写死 time 的后果是「筛了就 0 条」——比不筛更糟，因为看起来像数据没了（2026-11-30 实测）。
// 需要别的字段名时用 ApplyTimeRangeField。
func ApplyTimeRange(base map[string]interface{}, start, end string) (map[string]interface{}, error) {
	return ApplyTimeRangeField(base, start, end, "time")
}

// ApplyTimeRangeField 同 ApplyTimeRange，但时间字段名由调用方指定（空串按 time 处理）。
func ApplyTimeRangeField(base map[string]interface{}, start, end, field string) (map[string]interface{}, error) {
	if field == "" {
		field = "time"
	}
	if start == "" && end == "" {
		return base, nil
	}
	if start != "" {
		if _, err := time.Parse(TimeLayout, start); err != nil {
			return nil, fmt.Errorf("invalid startTime %q, want %s", start, TimeLayout)
		}
	}
	if end != "" {
		if _, err := time.Parse(TimeLayout, end); err != nil {
			return nil, fmt.Errorf("invalid endTime %q, want %s", end, TimeLayout)
		}
	}
	if start != "" && end != "" && start > end {
		return nil, fmt.Errorf("startTime %s is after endTime %s", start, end)
	}

	rng := bson.M{}
	if start != "" {
		rng["$gte"] = start
	}
	if end != "" {
		rng["$lte"] = end
	}
	clause := bson.M{field: rng}
	if len(base) == 0 {
		return clause, nil
	}
	return bson.M{"$and": []interface{}{bson.M(base), clause}}, nil
}
