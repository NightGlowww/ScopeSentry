# 泛解析污染：资产表 96% 集中在 7 个根域

测量时间：2026-11-29。数据源：prod Mongo `ScopeSentry.subdomain`（177,335 条）。

## 一、分布：前 7 个根域占 170,432 条（96%）

| 根域 | 子域条数 | 同一 IP 集上的主机数 |
| --- | ---: | --- |
| myconnect.com.au | 57,310 | 1,333（18.66.122.82/45/53…） |
| getdelta.io | 47,134 | — |
| coinmarketcap.com | 21,032 | — |
| felixforus.ca | 13,654 | 6,872 + 6,782（104.20.47.35 / 172.66.148.39） |
| expressvpn.com | 12,298 | 1,833 / 1,826 / 1,826 / 1,825（四个 Cloudflare 地址） |
| swapcard.com | 12,186 | 8,836（146.75.114.11，Fastly）+ 3,043 |
| lansweeper.com | 6,818 | — |

真实业务不会有 5.7 万个二级子域。同一 IP 集上挂 8,836 个主机，只有泛解析能解释。

## 二、从 prod 主机做随机标签探测（不经过本机代理，避免 fake-IP 干扰）

```
myconnect.com.au   -> [2600:9000:20e8:7800:1e:541e:c240:93a1 ...]  # CloudFront，泛解析
showpad.com        -> [18.64.211.78 18.64.211.122 18.64.211.84]      # CloudFront，泛解析
personio.com       -> [2600:9000:2013:200:1a:6007:9c40:93a1 ...]     # CloudFront，泛解析
coinmarketcap.com  -> [2001::6ca0:a50b]                              # 泛解析
expressvpn.com     -> [2001::1]                                      # 泛解析
getdelta.io        -> []                                             # 未见泛解析
felixforus.ca      -> []                                             # 未见泛解析
swapcard.com       -> []                                             # 未见泛解析
lansweeper.com     -> []                                             # 未见泛解析
```

**注意**：在本机探测会得到 `198.18.76.x` 这类假地址（本机 Surge 的 fake-IP 模式），不能作为判据；
上面的结果是在 prod 主机上用 `getent hosts <rand>.<root>` 得到的。

## 三、为什么要紧

每一个「发现」出来的伪子域都会变成扫描目标走完整流水线（子域/端口/指纹/资产映射/URL/爬虫/目录扫描）。
按今天实测的单目标成本（发现类 60–75 秒 + 目录扫描 1–11 分钟），5.7 万条伪资产本身就是队列永远排不完的原因；
这比调目录扫描线程、加并发影响大一个数量级。

## 四、已落地的代码

`internal/utils/wildcard`（含 4 个单测）：

- `Detect(ctx, root, lookup)`：每个根域用两个随机标签各查一次，任一命中即判定泛解析，收集落点地址；
  两次是为了不让单次上游抽风把真泛解析判成「干净」。
- `Covers(wildcardIPs, hostIPs)`：子域地址**完全**落在泛解析落点里才算伪资产，
  真实子域指向自己的源站（地址集与合作集不同）不会被误伤。

## 五、下一步（需要动扫描链路，单独一轮）

1. 后台任务：按根域探测泛解析 → 给命中的子域打 `wildcard` 标签（用现有 tags 字段，界面已有按标签筛选，不需要改 schema）；
2. 把 `wildcard` 标签的子域排除在「新目标入队」之外，这是吞吐的真正开关；
3. 存量 17 万条先打标再看比例，避免一次删数据。
## 六、补充：泛解析发生在子层级，不是根域（2026-11-29 复查）

把 myconnect.com.au 的 57,310 条按 type / taskName 拆开看：

```
type 分布：CNAME 56,908 / A 398 / UNKNOWN 3 / SOA 1
task 分布：huntdeck-bugcrowd-origin-energy-20261121-084515 -> 56,794
          huntdeck-bugcrowd-origin-energy-20261121-084515-2 -> 516
样本：tehran.portal.myconnect.com.au  CNAME  3.163.24.54 / .19 / .9 / .95
      version.portal.myconnect.com.au CNAME  同上（顺序不同）
      sailor.portal.myconnect.com.au  CNAME  13.249.74.123 / .41 / .40 / .83
```

也就是说：**泛解析在 `*.portal.myconnect.com.au` 这一层，不在根域**。
节点侧的探测函数 `wildcardDNSRecords(target)` 只查 `<随机>.<target>`（即 `<随机>.myconnect.com.au`），
这个层级的随机名字不解析，于是「没有泛解析」，过滤直接跳过 —— 字典/证书源产出的
`<任意词>.portal.myconnect.com.au` 全部被当成真实资产收下，56,794 条来自同一个任务。

这解释了为什么：

1. 服务端 DNS 探测（`wildcard.Detect`）在根域上只能确认 9 个根域，抓不全；
2. 服务端按「同一地址集 ≥200 主机」的簇规则反而更准（89,438 条），因为它看的是数据本身；
3. 节点侧的过滤几乎不起作用 —— 它只保护了根域这一层。

**结论**：节点侧要真正止血，探测必须按「正在爆破的父后缀」做（`<随机>.portal.myconnect.com.au`），
而不是只查根域。这是下一轮在扫描 agent 里要改的地方（`modules/subdomainscan/ksubdomain`）——
改完要重新构建 JP 节点镜像并重启容器。

## 判据补充（2026-11-29）：apex 探测挡不住的野生 CNAME，用「每条 IP 摊到的子域数」挡

生产实测七个根域（subs = 库内子域条数，ips = 去重 IP 数）：

| 根域 | subs | ips | 每条 IP 子域数 | 结论 |
| --- | ---: | ---: | ---: | --- |
| getdelta.io | 47,156 | 596 | 79.1 | 泛解析，抓到 |
| lansweeper.com | 7,113 | 74 | 96.1 | 泛解析，抓到 |
| felixforus.ca | 13,654 | 2 | 6,827 | 泛解析，抓到 |
| swapcard.com | 12,186 | 8 | 1,523 | 泛解析，抓到 |
| coinmarketcap.com | 21,032 | 592 | 35.5 | 泛解析，抓到 |
| telenor.se | 1,153 | 400 | 2.9 | 正常，不误杀 |
| nubank.com.br | 366 | 157 | 2.3 | 正常，不误杀 |

为什么原来的 apex 随机标签探测挡不住：

```
getent hosts sswc<rand>.getdelta.io       -> NXDOMAIN   （探测判「干净」）
getent hosts sswc<rand>.coinmarketcap.com -> A 记录      （探测判「泛解析」）
```

野生 CNAME 只挂在特定层级（如 *.portal.myconnect.com.au），apex 下随便编的标签解析不出来，
所以「随机标签能解析」这个判据对这类泛解析天然失效。数据形状是唯一不依赖标签、也不依赖 DNS 行为的判据。

落点：scripts/ops/mapping_feeder.py 的 wildcard_by_data(n, ips)，两条并列判据 ——
ips <= 3 且 n/ips >= 50（极少数 IP 扛全部子域），或 n >= 5000 且 n/ips >= 20（条数与 IP 密度失衡）。
回归测试 scripts/ops/test_mapping_feeder.py 覆盖上表七例与边界。

同一判据对「已标签占比」是互补的：标签靠 sweep 慢慢回填，入队闸门必须当场就能判断，
否则被污染的根域会被反复排进队列，每次再灌进上万条同源子域。