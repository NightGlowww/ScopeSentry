package models

// NodeData 表示节点数据
type NodeData struct {
	Name          string `json:"name"`
	Running       string `json:"running"`
	Finished      string `json:"finished"`
	State         string `json:"state"`
	CPUNum        string `json:"cpuNum"`
	MemNum        string `json:"memNum"`
	UpdateTime    string `json:"updateTime"`
	MaxTaskNum    string `json:"maxTaskNum"`
	Version       string `json:"version"`
	ModulesConfig string `json:"modulesConfig"`
	// QueueLen 该节点待领取的任务数（节点一次只跑一个，积压多说明排队严重）
	QueueLen int64 `json:"queueLen"`
	// QueueNuclei 队列里含 nuclei 的任务数：nuclei 占单任务耗时约九成，
	// 「6 个在等」和「6 个里有 5 个要跑 nuclei」是两种完全不同的等待。
	QueueNuclei int `json:"queueNuclei"`
	// CmdFail 外部工具失败累计（ksubdomain/rad/katana 等非零退出次数）
	CmdFail int64 `json:"cmdFail"`
	// CmdFail10m 最近 10 分钟内的工具失败次数：判断"这批任务产出可不可信"用它
	CmdFail10m int64 `json:"cmdFail10m"`
	// Stale 心跳刚过期但还没到「判定死亡」的时长：界面应显示「心跳延迟」而不是「离线」
	Stale bool `json:"stale,omitempty"`
	// ContainerMem 节点容器自身内存占用百分比（-1 或 0 表示节点版本不支持上报）
	// memNum 是宿主机占用，容器被 cgroup 限住时它看不出来（实测宿主 24% / 容器 42%）
	ContainerMem float64 `json:"containerMem"`
	// MemSoftLimitMB 节点进程的 Go 软内存上限（MiB）：0 表示节点版本不支持上报
	MemSoftLimitMB int64 `json:"memSoftLimitMB"`

	// 以下为「此刻在做什么」——队列不动的根因基本都在这几个字段里：
	// 节点在线、心跳正常、currentTask 指着一个任务，但那个任务已经 N 分钟没有产出。
	// 2026-11-29 实测：node-jp-01 卡在 VulnerabilityScan 五小时，队列 6 个任务全排在后面，
	// 而界面只有「在线 / 队列长度 6」，看不出该做什么。
	CurrentTaskID   string `json:"currentTaskId,omitempty"`
	CurrentTaskName string `json:"currentTaskName,omitempty"`
	CurrentModule   string `json:"currentModule,omitempty"`
	CurrentTarget   string `json:"currentTarget,omitempty"`
	CurrentSince    string `json:"currentSince,omitempty"`
	// CurrentSinceMinutes 当前模块已经跑了多少分钟（0 = 没有模块在跑）。
	//
	// 「在 VulnerabilityScan」和「在 VulnerabilityScan 待了 14 小时」是两句完全不同的话：
	// 前者一切正常，后者就是队列不动的原因。这个数以前只有 Redis 里能看，
	// 界面上只能凭 currentSince 自己算，而节点与服务器时区不一致时算出来是负的。
	CurrentSinceMinutes int `json:"currentSinceMinutes"`
	// CurrentTasks 本节点此刻并行在跑的全部任务（按 id 去重，顺序不稳定）。
	//
	// 2026-11-29：节点开了常并发（MAX_TASKS>1）之后，上面几个单值字段只能报一个，
	// 第二个任务在接口层直接消失 —— 界面看着「只跑一个」，MCP list_nodes 同样少报，
	// 运维据此判断「节点没吃饱」就会去乱调并发。单个字段保留兼容，数组是权威。
	CurrentTasks []NodeRunningTask `json:"currentTasks,omitempty"`
	// IdleMinutes 当前任务最近一次进度写入距今多少分钟（无任务或未开始写进度为 0）
	IdleMinutes int `json:"idleMinutes"`
	// Stalled 超过巡检阈值仍无进度：节点该重启了（阈值与 watchdog 同一口径）
	Stalled bool `json:"stalled"`
	// QueueEtaMinutes 按最近任务平均耗时估算的排队时长（分钟，0 = 没有可用的历史样本）
	// 「队列 5」看不出严重程度，「≈3.2 小时」才让人知道今天要不要等（2026-11-29）
	QueueEtaMinutes int `json:"queueEtaMin"`
	// QueueHeavy 队列里「要跑重模块」的条数（nuclei 或目录扫描）。
	//
	// 只报 nuclei 会低估：2026-11-29 实拍 node-jp-01 队列 5 条、queueNuclei=0，
	// 界面写「（含 nuclei 0）」，但 5 条载荷里全都带着目录扫描插件 hash —— 全是重任务，
	// 这也正是 ETA 报到两天多的原因。构成标签得说重任务的条数，而不是只有 nuclei。
	QueueHeavy int `json:"queueHeavy"`
	// QueueHeavyAvgMin / QueueLightAvgMin 重任务与轻任务各自的单条中位耗时（0 = 该类没样本）。
	// 分开下发，界面才能说清「{heavy} 分钟/条 × N 条 + {light} 分钟/条 × M 条」这个算式。
	QueueHeavyAvgMin int `json:"queueHeavyAvgMin"`
	QueueLightAvgMin int `json:"queueLightAvgMin"`
	// QueueAvgMinutes 估算用的「单任务中位耗时」样本值（分钟）。
	//
	// 只给 ETA 一个数字不够诚实：队列里 6 条全是轻任务时，用它乘 6 会得到
	// 「2.1 天」，而按最近样本中位 8.4 小时/条算的其实是上限（那批中位里含 nuclei 任务）。
	// 把口径一起下发，界面才能说清「这个数是怎么来的」。
	QueueAvgMinutes int `json:"queueAvgMin"`
	// QueueHeavySamples / QueueLightSamples 两个样本池里「可用样本」的条数（已剔除 <2 分钟的）。
	//
	// 为什么要下发条数（2026-11-29 线上）：轻任务池当时只有两条我们自己造的冒烟夹具
	// （各 1 分钟），中位 1 分钟被界面当成实测基准展示，看着像「轻任务只要 1 分钟」。
	// 条数一起给，界面才能说「样本不足」，而不是把轶事当分布。
	QueueHeavySamples int `json:"queueHeavySamples"`
	QueueLightSamples int `json:"queueLightSamples"`
	// QueueEtaLowConfidence 参与累加的某一堆没样本或样本不足（<2 条）：ETA 只能当量级看。
	QueueEtaLowConfidence bool `json:"queueEtaLowConfidence"`
	// QueueUnknown 队列里快照还没覆盖到的条数（LLEN 比 30 秒快照多出来的那几条）。
	//
	// 以前界面把「queueLen - queueHeavy」一律算成轻任务，于是快照刚入队还没看到的那条
	// 被写成「轻任务 1 条」，而 ETA 里它其实走的是 unknown 兜底（2026-11-29 线上实测
	// 「heavy 4 x 779 min · light 1 x ...」）。三个数分开给，界面才不会张冠李戴。
	QueueUnknown int `json:"queueUnknown"`
}

// NodeRunningTask 节点上并行在跑的一个任务。
type NodeRunningTask struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Module  string `json:"module,omitempty"`
	Target  string `json:"target,omitempty"`
	Since   string `json:"since,omitempty"`
	// SinceMinutes / IdleMinutes 与单值字段同口径：一个是模块跑了多久，一个是多久没产出。
	SinceMinutes int `json:"sinceMinutes"`
	IdleMinutes  int `json:"idleMinutes"`
}

type Message struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Content string `json:"content"`
}

// NodeRuntime 节点此刻的运行态：在跑哪个任务的哪个模块、多久没产出。
// 由 Redis 的 node:<name>:currentTask 与 TaskInfo:progress:<id>:<target> 派生，
// 不复用任务列表的字段，因为节点视角要的是「谁堵住了队列」，不是任务详情。
type NodeRuntime struct {
	TaskID   string
	TaskName string
	Module   string
	Target   string
	Since    string
	// SinceMinutes 当前模块已运行分钟数（0 = 未知/未解析成功）
	SinceMinutes int
	IdleMinutes  int
}
