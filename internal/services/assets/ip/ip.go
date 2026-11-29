package ip

import (
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	iprepo "github.com/Autumn-27/ScopeSentry/internal/repositories/assets/ip"
	"github.com/Autumn-27/ScopeSentry/internal/utils/helper"
	"github.com/Autumn-27/ScopeSentry/internal/utils/random"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Service 定义 IP 资产服务接口
type Service interface {
	GetIPAssets(ctx *gin.Context, query models.SearchRequest) (*models.IPAssetResponse, error)
}

type service struct {
	repo iprepo.Repository
}

// NewService 创建 IP 资产服务实例
func NewService() Service {
	return &service{
		repo: iprepo.NewRepository(),
	}
}

// GetIPAssets 获取 IP 资产列表
func (s *service) GetIPAssets(ctx *gin.Context, query models.SearchRequest) (*models.IPAssetResponse, error) {
	if query.PageIndex <= 0 {
		query.PageIndex = 1
	}
	if query.PageSize <= 0 {
		query.PageSize = 10
	}
	// 单个 IP 最多展开 200 行（见 flattenIPAssets 的 maxRowsPerIP），一页 IP 数再放开的话
	// 1000 个 IP 就可能产生 20 万行、直接把浏览器表格拖死（2026-11-30）。服务端统一收敛到 50。
	if query.PageSize > maxIPAssetPageIPs {
		query.PageSize = maxIPAssetPageIPs
	}

	query.Index = "IPAsset"
	searchQuery, err := helper.GetSearchQuery(query)
	if err != nil {
		return nil, err
	}
	filter := bson.M(searchQuery)

	reqCtx := ctx.Request.Context()

	// 检测是否涉及嵌套字段查询
	hasNestedField := hasNestedFieldQuery(filter)

	var assets []models.IPAsset
	var total int64

	if hasNestedField {
		// 使用聚合管道过滤嵌套数组
		pipeline := buildAggregationPipeline(filter, query.PageIndex, query.PageSize)

		// 构建计数管道（不包含分页）
		countPipeline := buildCountPipeline(filter)
		total, err = s.repo.CountWithAggregation(reqCtx, countPipeline)
		if err != nil {
			return nil, err
		}

		assets, err = s.repo.FindWithAggregation(reqCtx, pipeline)
		if err != nil {
			return nil, err
		}
	} else {
		// 使用普通查询（只查询顶级字段，如 ip）
		total, err = s.repo.Count(reqCtx, filter)
		if err != nil {
			return nil, err
		}

		projection := bson.M{
			"ip":    1,
			"ports": 1,
			"time":  1,
		}

		opts := options.Find().
			SetProjection(projection).
			SetSkip(int64((query.PageIndex - 1) * query.PageSize)).
			SetLimit(int64(query.PageSize)).
			SetSort(bson.D{{Key: "time", Value: helper.TimeSortDir(query)}})

		assets, err = s.repo.Find(reqCtx, filter, opts)
		if err != nil {
			return nil, err
		}
	}

	rows := clampSplitGroups(flattenIPAssets(assets))

	return &models.IPAssetResponse{
		List:  rows,
		Total: total,
	}, nil
}

// hasNestedFieldQuery 检测查询条件是否涉及嵌套字段
func hasNestedFieldQuery(filter bson.M) bool {
	nestedFields := map[string]bool{
		"ports.port":                true,
		"ports.server.domain":       true,
		"ports.server.service":      true,
		"ports.server.webServer":    true,
		"ports.server.technologies": true,
	}

	return checkNestedFieldInQuery(filter, nestedFields)
}

// checkNestedFieldInQuery 递归检查查询条件中是否包含嵌套字段
func checkNestedFieldInQuery(query interface{}, nestedFields map[string]bool) bool {
	switch v := query.(type) {
	case bson.M:
		for key, value := range v {
			// 检查 key 本身是否是嵌套字段
			if nestedFields[key] {
				return true
			}
			// 检查 key 是否以 ports. 开头
			if strings.HasPrefix(key, "ports.") {
				return true
			}
			// 递归检查值
			if checkNestedFieldInQuery(value, nestedFields) {
				return true
			}
		}
	case bson.A:
		for _, item := range v {
			if checkNestedFieldInQuery(item, nestedFields) {
				return true
			}
		}
	case bson.D:
		for _, elem := range v {
			if nestedFields[elem.Key] {
				return true
			}
			if strings.HasPrefix(elem.Key, "ports.") {
				return true
			}
			if checkNestedFieldInQuery(elem.Value, nestedFields) {
				return true
			}
		}
	case []interface{}:
		for _, item := range v {
			if checkNestedFieldInQuery(item, nestedFields) {
				return true
			}
		}
	case map[string]interface{}:
		for key, value := range v {
			if nestedFields[key] {
				return true
			}
			if strings.HasPrefix(key, "ports.") {
				return true
			}
			if checkNestedFieldInQuery(value, nestedFields) {
				return true
			}
		}
	}
	return false
}

// buildAggregationPipeline 构建聚合管道，过滤嵌套数组
func buildAggregationPipeline(filter bson.M, pageIndex, pageSize int) mongo.Pipeline {
	// 分离顶级字段和嵌套字段的查询条件
	topLevelFilter := bson.M{}
	nestedFilter := bson.M{}

	topLevelFields := map[string]bool{
		"ip":         true,
		"time":       true,
		"project":    true,
		"taskName":   true,
		"rootDomain": true,
		"_id":        true,
	}

	separateFilters(filter, topLevelFilter, nestedFilter, topLevelFields)

	pipeline := mongo.Pipeline{}

	// 1. 首先匹配顶级字段（如 ip）
	if len(topLevelFilter) > 0 {
		pipeline = append(pipeline, bson.D{{Key: "$match", Value: topLevelFilter}})
	}

	// 2. 展开 ports 数组
	pipeline = append(pipeline, bson.D{{Key: "$unwind", Value: bson.M{
		"path":                       "$ports",
		"preserveNullAndEmptyArrays": true,
	}}})

	// 3. 展开 ports.server 数组
	pipeline = append(pipeline, bson.D{{Key: "$unwind", Value: bson.M{
		"path":                       "$ports.server",
		"preserveNullAndEmptyArrays": true,
	}}})

	// 4. 匹配嵌套字段条件
	if len(nestedFilter) > 0 {
		// 将嵌套字段路径转换为展开后的路径
		expandedFilter := expandNestedFilter(nestedFilter)
		pipeline = append(pipeline, bson.D{{Key: "$match", Value: expandedFilter}})
	}

	// 5. 按 IP 和端口分组，重新组合 server 数组
	pipeline = append(pipeline, bson.D{{Key: "$group", Value: bson.M{
		"_id": bson.M{
			"ip":   "$ip",
			"port": "$ports.port",
		},
		"ip":     bson.M{"$first": "$ip"},
		"port":   bson.M{"$first": "$ports.port"},
		"time":   bson.M{"$first": "$time"},
		"origId": bson.M{"$first": "$_id"},
		"server": bson.M{"$push": "$ports.server"},
	}}})

	// 6. 按 IP 分组，重新组合 ports 数组
	pipeline = append(pipeline, bson.D{{Key: "$group", Value: bson.M{
		"_id":    "$ip",
		"ip":     bson.M{"$first": "$ip"},
		"time":   bson.M{"$first": "$time"},
		"origId": bson.M{"$first": "$origId"},
		"ports": bson.M{"$push": bson.M{
			"port":   "$port",
			"server": "$server",
		}},
	}}})

	// 7. 恢复 _id 字段
	pipeline = append(pipeline, bson.D{{Key: "$addFields", Value: bson.M{
		"_id": "$origId",
	}}})

	// 移除临时字段
	pipeline = append(pipeline, bson.D{{Key: "$project", Value: bson.M{
		"origId": 0,
	}}})

	// 8. 排序
	pipeline = append(pipeline, bson.D{{Key: "$sort", Value: bson.D{
		{Key: "time", Value: -1},
	}}})

	// 9. 分页
	skip := (pageIndex - 1) * pageSize
	pipeline = append(pipeline, bson.D{{Key: "$skip", Value: skip}})
	pipeline = append(pipeline, bson.D{{Key: "$limit", Value: pageSize}})

	return pipeline
}

// buildCountPipeline 构建计数聚合管道
func buildCountPipeline(filter bson.M) mongo.Pipeline {
	topLevelFilter := bson.M{}
	nestedFilter := bson.M{}

	topLevelFields := map[string]bool{
		"ip":         true,
		"time":       true,
		"project":    true,
		"taskName":   true,
		"rootDomain": true,
		"_id":        true,
	}

	separateFilters(filter, topLevelFilter, nestedFilter, topLevelFields)

	pipeline := mongo.Pipeline{}

	if len(topLevelFilter) > 0 {
		pipeline = append(pipeline, bson.D{{Key: "$match", Value: topLevelFilter}})
	}

	pipeline = append(pipeline, bson.D{{Key: "$unwind", Value: bson.M{
		"path":                       "$ports",
		"preserveNullAndEmptyArrays": true,
	}}})

	pipeline = append(pipeline, bson.D{{Key: "$unwind", Value: bson.M{
		"path":                       "$ports.server",
		"preserveNullAndEmptyArrays": true,
	}}})

	if len(nestedFilter) > 0 {
		expandedFilter := expandNestedFilter(nestedFilter)
		pipeline = append(pipeline, bson.D{{Key: "$match", Value: expandedFilter}})
	}

	// 按 IP 去重计数
	pipeline = append(pipeline, bson.D{{Key: "$group", Value: bson.M{
		"_id": "$ip",
	}}})

	return pipeline
}

// separateFilters 分离顶级字段和嵌套字段的查询条件
func separateFilters(filter bson.M, topLevelFilter, nestedFilter bson.M, topLevelFields map[string]bool) {
	for key, value := range filter {
		if topLevelFields[key] || key == "$and" || key == "$or" {
			// 处理逻辑运算符
			if key == "$and" || key == "$or" {
				topLevelArray := []interface{}{}
				nestedArray := []interface{}{}

				if arr, ok := value.([]interface{}); ok {
					for _, item := range arr {
						if itemMap, ok := item.(bson.M); ok {
							tempTop := bson.M{}
							tempNested := bson.M{}
							separateFilters(itemMap, tempTop, tempNested, topLevelFields)

							if len(tempTop) > 0 {
								topLevelArray = append(topLevelArray, tempTop)
							}
							if len(tempNested) > 0 {
								nestedArray = append(nestedArray, tempNested)
							}
						} else if itemMap, ok := item.(map[string]interface{}); ok {
							tempTop := bson.M{}
							tempNested := bson.M{}
							separateFilters(bson.M(itemMap), tempTop, tempNested, topLevelFields)

							if len(tempTop) > 0 {
								topLevelArray = append(topLevelArray, tempTop)
							}
							if len(tempNested) > 0 {
								nestedArray = append(nestedArray, tempNested)
							}
						}
					}
				}

				if len(topLevelArray) > 0 {
					topLevelFilter[key] = topLevelArray
				}
				if len(nestedArray) > 0 {
					nestedFilter[key] = nestedArray
				}
			} else {
				topLevelFilter[key] = value
			}
		} else if strings.HasPrefix(key, "ports.") {
			// 嵌套字段
			nestedFilter[key] = value
		} else {
			// 其他字段，默认放到顶级
			topLevelFilter[key] = value
		}
	}
}

// expandNestedFilter 处理嵌套字段查询条件
// 注意：在 $unwind 之后，字段路径保持不变（ports.port 仍然是 ports.port）
func expandNestedFilter(filter bson.M) bson.M {
	expanded := bson.M{}

	for key, value := range filter {
		if key == "$and" || key == "$or" {
			// 递归处理逻辑运算符
			if arr, ok := value.([]interface{}); ok {
				expandedArr := []interface{}{}
				for _, item := range arr {
					if itemMap, ok := item.(bson.M); ok {
						expandedArr = append(expandedArr, expandNestedFilter(itemMap))
					} else if itemMap, ok := item.(map[string]interface{}); ok {
						expandedArr = append(expandedArr, expandNestedFilter(bson.M(itemMap)))
					} else {
						expandedArr = append(expandedArr, item)
					}
				}
				expanded[key] = expandedArr
			}
		} else {
			// 字段路径保持不变，因为 $unwind 后路径仍然有效
			expanded[key] = value
		}
	}

	return expanded
}

// maxRowsPerIP 单个 IP 在列表里最多展开多少条「端口×服务」行。
//
// 为什么要限：IPAsset 是按 IP 分页、按 IP×端口×服务 展开的视图，单个 IP 可能有几百个端口
// （2026-11-30 实测 194.156.202.140 有 876 个端口 → 展开 1814 行），一页只要撞上一个这样的 IP，
// 表格就要渲染上千行、接口返回几百 KB，而调用方真正要看的通常只是前几十个端口。
// 完整端口列表走单 IP 详情（get_asset_profile / 详情接口），列表只保证「前 200 行 + 明确标注」。
const maxRowsPerIP = 200

// clampSplitGroups 处理「一个 IP 的行被分页切开」的情况：把该组首行的 IPRowSpan / PortRowSpan
// 收敛到本页实际行数，并打上 SplitAcrossPages 标记。
//
// 为什么会切：带嵌套字段过滤（ports.port / ports.server.* 等）时走的是聚合管线，
// $unwind 之后再 $skip/$limit 是**按行**切的，所以第二页起可能出现「某 IP 只带回一半端口」。
// 2026-11-30 实测：ipRowSpan=28 实际 1 行（IPv6 2600:140b:…）。
// 不修的话前端 el-table 按 span 合并会把这一行撑成 28 行，整张表错位。
func clampSplitGroups(rows []models.IPAssetFlat) []models.IPAssetFlat {
	for i := 0; i < len(rows); {
		ip := rows[i].IP
		j := i
		for j < len(rows) && rows[j].IP == ip {
			j++
		}
		if want := rows[i].IPRowSpan; want != 0 && want != j-i {
			rows[i].IPRowSpan = j - i
			rows[i].SplitAcrossPages = true
		}
		// 组内再按端口切：末个端口组同样可能被切开
		for k := i; k < j; {
			port := rows[k].Port
			m := k
			for m < j && rows[m].Port == port {
				m++
			}
			if want := rows[k].PortRowSpan; want != 0 && want != m-k {
				rows[k].PortRowSpan = m - k
				rows[k].SplitAcrossPages = true
			}
			k = m
		}
		i = j
	}
	return rows
}

// maxIPAssetPageIPs IP 资产（展开视图）单页 IP 数上限。
// 一个 IP 会被展开成「端口×服务」多行（单 IP 上限 200 行），页大小放开会让行数爆炸。
const maxIPAssetPageIPs = 50

func flattenIPAssets(assets []models.IPAsset) []models.IPAssetFlat {
	var rows []models.IPAssetFlat

	for _, asset := range assets {
		id := asset.ID.Hex()

		if len(asset.Ports) == 0 {
			rows = append(rows, models.IPAssetFlat{
				IP:          asset.IP,
				IPRowSpan:   1,
				PortRowSpan: 1,
				Time:        asset.Time,
			})
			continue
		}

		// 先按「整端口」挑到行数上限：端口组被切开的话，portRowSpan 会和实际行数对不上，
		// 前端合并单元格就会错位。所以宁可少一个端口，也不切半个端口。
		kept := make([]models.IPPorts, 0, len(asset.Ports))
		keptRows := 0
		totalRows := 0
		for _, port := range asset.Ports {
			portRows := len(port.Server)
			if portRows == 0 {
				portRows = 1
			}
			totalRows += portRows
			if keptRows+portRows > maxRowsPerIP {
				continue
			}
			kept = append(kept, port)
			keptRows += portRows
		}
		// 一个端口都放不下（单端口 server 列表就超过上限）：截前 maxRowsPerIP 条服务行，
		// 保证至少有数据可看，并在回执里标出来。
		if len(kept) == 0 {
			first := asset.Ports[0]
			servers := first.Server
			if len(servers) > maxRowsPerIP {
				servers = servers[:maxRowsPerIP]
			}
			first.Server = servers
			kept = append(kept, first)
			keptRows = len(servers)
			if keptRows == 0 {
				keptRows = 1
			}
		}
		truncated := len(kept) < len(asset.Ports) || keptRows < totalRows

		ipRowAssigned := false
		for _, port := range kept {
			portRowSpan := len(port.Server)
			if portRowSpan == 0 {
				portRowSpan = 1
			}
			portRowAssigned := false

			servers := port.Server
			if len(servers) == 0 {
				servers = []models.PortServer{{}}
			}

			for _, server := range servers {
				row := models.IPAssetFlat{
					ID:        id,
					IP:        asset.IP,
					Port:      port.Port,
					Domain:    server.Domain,
					Service:   server.Service,
					WebServer: server.WebServer,
					DataKey:   random.GenerateRandomString(6),
					Products:  append([]string{}, server.Technologies...),
					Time:      asset.Time,
				}

				if !ipRowAssigned {
					// IPRowSpan 必须等于「这一页实际吐出的行数」，否则前端 rowspan 合并会错位；
					// 被截断时把原始总行数放在 PortsTotal 里，两个数各自有意义。
					row.IPRowSpan = keptRows
					if truncated {
						row.PortsTruncated = true
						row.PortsTotal = totalRows
					}
					ipRowAssigned = true
				} else {
					row.IPRowSpan = 0
				}

				if !portRowAssigned {
					row.PortRowSpan = portRowSpan
					portRowAssigned = true
				} else {
					row.PortRowSpan = 0
				}

				rows = append(rows, row)
			}
		}
	}

	return rows
}
