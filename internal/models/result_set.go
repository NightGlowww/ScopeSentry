package models

import "time"

// ResultSet 是「把当前筛出来的资产存下来」的结果集（对标 ARL-Next 的 result_set）。
//
// 为什么需要：create_scan_task 的 targetTp=select 能「选完立刻扫」，但选完就散了 ——
// 想把一批站点留到明天再扫、或者发给别人扫，只能自己抄一遍 URL。
// 结果集就是这份「留得住的选中项」：存 items（去重后的目标串），带 type 说明来源维度。
type ResultSet struct {
	ID        string    `json:"id" bson:"-"`
	Items     []string  `json:"items" bson:"items"`
	Type      string    `json:"type" bson:"type"`
	Total     int       `json:"total" bson:"total"`
	Note      string    `json:"note" bson:"note"`
	CreatedBy string    `json:"createdBy" bson:"createdBy"`
	CreatedAt time.Time `json:"createdAt" bson:"createdAt"`
}

// ResultSetMaxItems 单个结果集的条目上限。
// 上游是 500（按勾选 _id 提交时）；这里放宽到 5000，但必须挡住「一不小心存了全库」。
const ResultSetMaxItems = 5000
