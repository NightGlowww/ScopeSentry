// worker-------------------------------------
// @file      : start.go
// @author    : Autumn
// @contact   : rainy-autumn@outlook.com
// @time      : 2025/11/2 17:57
// -------------------------------------------

package worker

import (
	"context"
)

// Run 启动常驻 worker：截图回填（ScreenshotHandle）与 IP 资产聚合（IPAssetHandle）。
//
// 这里**绝不能**在返回前 cancel 自己的 ctx。两个 worker 都是常驻循环，Run 的职责只有
// 「启动」；进程起来 3 秒后把 ctx 取消，等于让它们各跑一轮就永久退出。
//
// 2026-12-01 实证后果（上一次发版就是这样）：重启后 IPAssetTmp 堆到 6.8 万条、
// IPAsset 37 小时没有新写入、资产截图全空——而任务照常跑、资产照常入库、队列照常流动，
// 所以面板、节点状态、流水线断流告警全都看不出来，是逐集合比对写入时间才发现的。
//
// 需要停下时由进程退出负责；要可取消，就把 ctx 从上层传进来（见 start）。
func Run() { start(context.Background()) }

// start 把 ctx 显式传进来，避免再出现「启动即取消」这种自伤写法能被写回 Run 里。
func start(ctx context.Context) {
	go ScreenshotHandle(ctx)
	go IPAssetHandle(ctx)
}
