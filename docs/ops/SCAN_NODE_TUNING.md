# 扫描节点调参记录

节点侧（`prod-cb-tyo-app-01`，容器 `scopesentry-scan`）与扫描模板里改过的参数。
每条都写明「为什么」和「怎么验证」，否则下次没人知道那个数字是怎么来的。

## compose.yaml

| 参数 | 值 | 理由 |
|---|---|---|
| `cpus` | `6.0` | 8 核实测只用 39%；4 核时 30 秒被节流 25 秒。留 2 核给系统 |
| `mem_limit` | `16g` | 实测常驻 2～11 GiB；`GOMEMLIMIT` 1/2 留给 chrome/katana 子进程 |
| `GOMAXPROCS` | `6` | Go 1.24 不读 cgroup CPU 限额，必须显式给 |
| `GOMEMLIMIT` | `8GiB` | 约为 mem_limit 的 50% |
| `SS_SKIP_MODULES` | `DirScan,WafScan,VulnerabilityScan,WebCrawler,URLScan` | 纯测绘档：这些模块不产资产。**URLScan 是 2026-12-04 00:20 加进去的** —— 它按 URL 逐个爬（`-et 5` 只限单次），20 条 URL 最多 100 分钟，期间 CPU 接近 0；实测运行中任务全部卡在它上面、节点 CPU 只有 7.5% |
| `MAX_TASKS` | `8` | 6→8 提高并发；实测 CPU 峰值 957%/600% 有节流，静态 310% |
| `STALL_TIMEOUT_MIN` | `30` | 进程级停滞：全局 30 分钟无进展就退出重启 |
| `LOOP_STALL_TIMEOUT_MIN` | `180` | 单条取任务循环：既不取任务、也没取到过目标，180 分钟才判死 |

> **2026-12-04 更新**：URLScan 已通过「直接旁路」跳过（见 node-patches/2026-12-04-urlscan-direct-bypass.patch）。
> 下面关于 `-et` 的段落保留作为历史：当时想靠超时压缩，实测无效——katana 按 URL 逐个调用，
> `-et` 只限单次，一个 50 URL 的目标就是最多 50 分钟。真正有效的是旁路整段（任务中位 91→44 分钟）。

## 扫描模板（Mongo `plugins` / `ScanTemplates`）

| 模板 | 参数 | 理由 |
|---|---|---|
| RustScan（PortScan） | `-port {port.top1000} -b 200 -t 600 -et 6` | `-et` 是**每个批次**的超时（分钟），默认 15。2026-12-03 实测有任务跑 168 分钟还没结束 —— 端口扫描对着不回应的大段 IP 一批批等超时。压到 6 分钟后，单批最多 6 分钟 |
| URLScan（katana） | **已旁路**（`SS_SKIP_MODULES` 含 URLScan，镜像 urlbypass-1204） | `-et` 同样是**分钟**，默认 20。2026-12-03 20:00 实测 5 个任务全部卡在 80%（`currentModule=URLScan`），创建 25 分钟仍未收尾 —— 单目标 20 分钟的爬取就是长尾主力。压到 5 分钟 |

> 注意：`-et` 在 RustScan 插件里是**分钟**（`executionTimeout * time.Minute`），
> 而在 ksubdomain（SubdomainScan）里是**秒**（`-et 300` = 5 分钟）。同一个名字两种单位，改之前先看代码。

## 怎么验证改动生效

```bash
# 参数是否写进库
docker exec -i scopesentry-mongodb mongosh ... --eval 'db.plugins.findOne({module:"PortScan"}).parameter'
# 新任务的 payload 里是否带上（队列里随便取一条）
docker exec scopesentry-redis redis-cli -a *** lindex NodeTask:node-jp-01 0 | head -c 500
# 任务时长是否收敛（按完成时间看 P90）
python3 scripts/ops/yield_report.py --hours 3
```

## 已知未解

- 端口扫描阶段对「大量不回应 IP」没有整体上限，只有单批 `-et`；一个多批次的大目标仍可能跑很久。
- `MAX_TASKS=8` 与 6 核配额的关系还没定论（8 槽位峰值超配额，静态有余量）。
> **参数存在哪：** `ScanTemplates.<name>.Parameters.PortScan.<pluginHash>`。
> 三个地方容易搞混，改之前先确认：
> - `plugins.parameter` 是**插件默认值**（新建模板时用），改它不影响已有模板；
> - `ScanTemplates.<name>.PortScan` 是**插件选择**（hash 数组），不是参数；
> - `ScanTemplates.<name>.Parameters.*` 才是**实际生效的参数**。
> 2026-12-03 我先改错了前两处，队列里的 payload 一直没变，才定位到这里。
### 2026-12-03 22:50 并发 8 → 10：超卖，已回退

| 配置 | CPU 采样（配额 600%）| 宿主 load（8 核）| 结论 |
|---|---|---|---|
| MAX_TASKS=8 | 156 / 180 / 365 / 602 % | 2.4 | 正常，有余量 |
| MAX_TASKS=10 | 616 / 1223 / 957 % | **7.95** | 超卖，宿主被打满 |
| 回退到 8 | 164 / 214 / 501 % | 2.6 | 恢复 |

**结论：这台 6 核配额上 8 个并发已经是上限。** 队列长期压在 20 条不是槽位不够，
是六核撑不住更多并发；再要提吞吐只能靠「第二个节点」或「让单任务更便宜」，
加槽位只会让每个任务都变慢。

### 2026-12-04 00:55：关掉 URLScan 之后，瓶颈移到资产探测

节点日志（单目标耗时）：

```
AssetMapping  mercadopago.com  11m34s
AssetHandle   mercadopago.com  11m39s
PortFingerprint canva.com      13m20s
AssetHandle   canva.com        13m43s
AssetHandle   github.com       15m05s
```

同期 **CPU 只有 1.7%** —— 全在等网络（HTTP 探测超时）。

也就是说：URLScan 关掉后，时间并没有省下来，只是从「爬 URL」换成了「探测资产」。
两个阶段都是「目标数 × 每条的网络等待」，真正要治的是**并发**而不是超时。

### 关于「重启后 running 到 13 个」的更正

先说结论：**恢复逻辑本身是对的，不用改**。

`GetTask()` 启动时把 pebbledb 里的缓存任务放在一个 goroutine 里**串行**恢复（一次一个），
同时起 MAX_TASKS 个 Redis 取任务循环。所以恢复期间的并发上限是 **MAX_TASKS + 1**，
不是「恢复多少就跑多少」。

那 13 是怎么来的：换镜像那一刻，8 个循环各自领满、加上正在恢复的 1 个，
再叠上停止集清空前的残留，短时间内接近 13；一两分钟后回落到 8（01:00 实测 = 8）。
属于重启瞬间的瞬态，不是持续超卖。

真正要治的还是上一条：资产探测阶段「每目标 11-15 分钟、CPU 1.7%」——那是并发的锅，不是超时的锅。

### 2026-12-04 01:10：资产探测的并发瓶颈（`maxGoroutineCount`）

现象：单目标 AssetMapping/AssetHandle 要 11-15 分钟，而同节点 CPU 只有 1.7%。

日志给出了答案：

```
task target pool running goroutines: 6 → 7 → 8 → 10   （卡在 10）
```

**所有模块工作共用一个名为 `task` 的池，容量 10**，而并发任务是 8 个 →
每个任务实际只有约 1.25 个并发探测位，其余时间都在等 HTTP 超时。

改了 `maxGoroutineCount: 10 → 40`（两处都试过）：

1. `/opt/scopesentry/scan/config/modules.yaml`（节点本地文件）；
2. Mongo `config` 集合里的 `ModulesConfig`（服务端下发的权威配置）。

**两次都没生效**：重启后文件被写回 10、池子仍卡在 10。说明启动时还有第三个来源覆盖它
（可能在 pebbledb 的本地缓存里，或 configupdater 的初始化顺序），**没有查完**。

下次要做的：
- 在节点启动路径上打点，确认 `modules.yaml` 是在哪一步被覆写的；
- 确认后把池容量提到 40-60（CPU 1.7% 说明还有大量余量），再测单目标耗时。

#### 补充（01:15）：真正的限流是**每模块自己的 goroutineCount**

节点上报的模块配置（Redis `node:<n>` 的 modulesConfig）：

```yaml
maxGoroutineCount: 10          # 全局目标池
subdomainScan:      2          # 子域枚举
subdomainSecurity:  3
assetMapping:       3          # 资产探测：全节点只有 3 个并发
assetHandle:        6          # 资产处理：6 个
portScanPreparation: 6
```

**assetMapping 只有 3 个并发**——这才是「单目标 11-15 分钟、CPU 1.7%」的直接原因，
比 maxGoroutineCount=10 更紧。

尝试改这个文件（`config/modules.yaml`）**无效**：不论在容器运行中改、还是先 `compose stop` 再改，
启动后文件都会被写回 10/3/6。启动路径上还有第三个写入方（`UpdateGlobalModulesConfig` 写的是 Mongo 的值，
而 Mongo 里 maxGoroutineCount 已经是 40，仍被覆盖成 10），**未定位到**。

下次从 `InitializeModulesPools` 与 `LoadModulesConfig` 的调用顺序入手，确认谁在开机最后一步写文件。

#### 解决（01:20）：模块配置的权威源是 Redis hash，不是本地文件也不是 Mongo

`UpdateNodeModulesConfig()` 启动时从 **`node:<节点名>` 这个 Redis hash 的 `modulesConfig` 字段**
读出 YAML、覆盖写入 `config/modules.yaml`，然后才初始化池子。所以：

- 改本地文件 → 被 Redis 覆盖；
- 改 Mongo 的 `config/ModulesConfig` → 也会被 Redis 覆盖（那是全局默认，节点级配置优先）。

**正确改法**：`redis-cli -x hset node:<节点名> modulesConfig < new.yaml`，再重启容器。

本次调整（CPU 只有 1.7%，大量余量）：

```yaml
maxGoroutineCount: 10 → 40
subdomainScan:      2 → 4
subdomainSecurity:  3 → 8
assetMapping:       3 → 20
assetHandle:        6 → 30
portScanPreparation: 6 → 10
portScan:           6 → 12
portFingerprint:    5 → 10
```

**效果**：池子并发从卡在 10 变成 21→24 持续上升；单个目标的 AssetHandle 从 11-15 分钟降到 **5m10s**（hostinger.com）。

#### 01:27 复核：并发确实上去了，但 CPU 仍然只有 10-14%

```
task target pool running goroutines: 39 → 40   （此前卡在 10）
容器 CPU 14% / 10% / 9% · 内存 693 MiB / 16 GiB
队列 45 pending · 运行 10
```

池子从 10 提到 40 已生效，单目标 AssetHandle 从 11-15 分钟降到 5m10s。
但 CPU 依旧很低、内存也没有上涨 —— 说明这些阶段基本是**网络等待**，不是计算。

也就是说：继续加并发（20→40）大概率还能再快，但要注意对 DNS/目标站点的压力；
真正的上限可能是「同一条链路上同时发多少请求」，而不是 CPU。

另：队列在 20 分钟内从 21 涨到 45 —— 供给侧现在明显跑在消费前面，
这正是想要的（槽位不该等任务）；但如果长期堆积，说明该加节点而不是加并发。

### 2026-12-04 01:45：URLScan 的耗时按「URL 数」增长，`-et` 管不住

把 URLScan 参数压到 `-et 1 -depth 1` 之后，新任务仍大面积停在 80%（`mod=URLScan`），
两个时间点采样 progress 完全不动：

```
map-auto-...18417-0  80% URLScan → 80% URLScan   （20 分钟）
map-auto-...18417-1  80% URLScan → 80% URLScan
map-auto-...18417-5  80% URLScan → 80% URLScan
```

原因：katana 是**按 URL** 逐个调用的，`-et` 限的是**单次调用**。
一个目标扫出 50 条 URL → 最多 50 × 1 分钟 = 50 分钟，`-et` 再小也挡不住次数。

**正确做法**（待做）：限制喂给 URLScan 的 URL 条数（例如每目标最多 30 条），
或者关掉 URLScan 时用 **sink（丢弃）** 而不是 **pass（透传）** 保链——
上一轮用两个 pass 同时占位导致收尾不闭合，换成 sink 不参与关闭语义，风险更低。

判断优劣的标准仍然是「每槽位分钟产出」：URL 本身不进资产表，
爬 50 条 URL 只为了多发现几条资产，这笔账要先算清楚。
