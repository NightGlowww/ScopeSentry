package common

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	taskrepo "github.com/Autumn-27/ScopeSentry/internal/repositories/task/task"
	"github.com/Autumn-27/ScopeSentry/internal/services/dictionary"
	"github.com/Autumn-27/ScopeSentry/internal/services/node"
	"github.com/Autumn-27/ScopeSentry/internal/services/project"
	"github.com/Autumn-27/ScopeSentry/internal/utils/diskguard"
	"github.com/Autumn-27/ScopeSentry/internal/utils/memguard"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type updateCall struct {
	filter bson.M
	update bson.M
}

type stubTaskRepo struct {
	taskrepo.Repository
	mu             sync.Mutex
	insertedTasks  []*models.Task
	insertID       string
	updates        []updateCall
	updateErr      error
	template       *models.ScanTemplate
	templateErr    error
	clearErr       error
	pushInfoErr    error
	pushNodeErrors map[string]error
	pushedNodes    []string
	lpushNodes     []string
	rpushNodes     []string
	scanAttempted  chan struct{}
}

func (r *stubTaskRepo) Insert(_ context.Context, t *models.Task) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *t
	r.insertedTasks = append(r.insertedTasks, &cp)
	if r.insertID != "" {
		return r.insertID, nil
	}
	return primitive.NewObjectID().Hex(), nil
}

func (r *stubTaskRepo) UpdateOne(_ context.Context, filter bson.M, update bson.M) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updates = append(r.updates, updateCall{filter: filter, update: update})
	return r.updateErr
}

func (r *stubTaskRepo) ClearTaskCache(_ context.Context, _ string) error {
	return r.clearErr
}

func (r *stubTaskRepo) PushTaskInfoList(_ context.Context, _ string, _ []string) error {
	return r.pushInfoErr
}

func (r *stubTaskRepo) FindTemplateByID(_ context.Context, _ string) (*models.ScanTemplate, error) {
	if r.templateErr != nil {
		return nil, r.templateErr
	}
	if r.template != nil {
		cp := *r.template
		return &cp, nil
	}
	return &models.ScanTemplate{Name: "tpl"}, nil
}

func (r *stubTaskRepo) CountQueuedByPrefix(_ context.Context, _, _ string) (int, error) {
	return 0, nil
}

func (r *stubTaskRepo) NodeQueueLen(_ context.Context, _ string) (int64, error) {
	return 0, nil
}

func (r *stubTaskRepo) LPushNodeTask(_ context.Context, name string, _ any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lpushNodes = append(r.lpushNodes, name)
	if err := r.pushNodeErrors[name]; err != nil {
		return err
	}
	r.pushedNodes = append(r.pushedNodes, name)
	return nil
}

func (r *stubTaskRepo) RPushNodeTask(_ context.Context, name string, _ any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rpushNodes = append(r.rpushNodes, name)
	if err := r.pushNodeErrors[name]; err != nil {
		return err
	}
	r.pushedNodes = append(r.pushedNodes, name)
	if r.scanAttempted != nil {
		select {
		case r.scanAttempted <- struct{}{}:
		default:
		}
	}
	return nil
}

type stubProjectService struct {
	project.Service
	projects []models.Project
	targets  string
}

func (p *stubProjectService) ListProjectsForBind(_ context.Context) ([]models.Project, error) {
	return p.projects, nil
}

func (p *stubProjectService) GetTargets(_ context.Context, _ []string) (string, error) {
	return p.targets, nil
}

type stubNodeService struct {
	node.Service
	nodes []models.NodeData
	err   error
}

func (n *stubNodeService) GetNodeData(_ context.Context, _ bool) ([]models.NodeData, error) {
	return n.nodes, n.err
}

type stubDictService struct {
	dictionary.ManageService
}

func (d *stubDictService) List(_ context.Context) ([]models.DictionaryMeta, error) {
	return nil, nil
}

type stubPortService struct {
	dictionary.PortService
}

func (p *stubPortService) Get(_ context.Context, _ string, _, _ int) ([]models.PortDoc, int64, error) {
	return nil, 0, nil
}

func newTestCommonService(repo *stubTaskRepo) *service {
	return &service{
		taskRepo:          repo,
		nodeService:       &stubNodeService{},
		dictionaryService: &stubDictService{},
		portsService:      &stubPortService{},
	}
}

func stubGuardsOK(t *testing.T) {
	t.Helper()
	origDisk := diskguard.FreePercent
	origMem := memguard.AvailablePercent
	diskguard.FreePercent = func(string) float64 { return 50.0 }
	memguard.AvailablePercent = func() float64 { return 50.0 }
	t.Cleanup(func() {
		diskguard.FreePercent = origDisk
		memguard.AvailablePercent = origMem
	})
}

func assertRejectedUpdate(t *testing.T, repo *stubTaskRepo, oid primitive.ObjectID) {
	t.Helper()
	if len(repo.updates) != 1 {
		t.Fatalf("expected 1 rejectTask UpdateOne call, got %d", len(repo.updates))
	}
	call := repo.updates[0]
	if gotID, _ := call.filter["_id"].(primitive.ObjectID); gotID != oid {
		t.Fatalf("rejectTask filter _id = %v, want %v", call.filter["_id"], oid)
	}
	set, _ := call.update["$set"].(bson.M)
	if set["status"] != constants.TaskStatusFailed {
		t.Fatalf("rejectTask status = %v, want %d", set["status"], constants.TaskStatusFailed)
	}
	if endTime, _ := set["endTime"].(string); endTime == "" {
		t.Fatalf("rejectTask endTime must be non-empty")
	}
	if set["failCode"] != "queueRejected" {
		t.Fatalf("rejectTask failCode = %v, want queueRejected", set["failCode"])
	}
	if reason, _ := set["failReason"].(string); reason == "" {
		t.Fatalf("rejectTask failReason must be non-empty")
	}
}

func TestRejectTaskSetsEndTimeAndGuardsNilDB(t *testing.T) {
	repo := &stubTaskRepo{}
	svc := newTestCommonService(repo)
	oid := primitive.NewObjectID()

	svc.rejectTask(context.Background(), models.Task{ID: oid, Name: "demo"}, "boom")
	assertRejectedUpdate(t, repo, oid)

	// Zero ObjectID must be a no-op.
	repo.updates = nil
	svc.rejectTask(context.Background(), models.Task{Name: "zero"}, "boom")
	if len(repo.updates) != 0 {
		t.Fatalf("expected zero ID rejectTask to skip UpdateOne, got %d", len(repo.updates))
	}
}

func TestCreateScanRejectsEarlyFailuresWhenNotResume(t *testing.T) {
	oid := primitive.NewObjectID()
	baseTask := models.Task{
		Name:     "scan-demo",
		Target:   "example.com",
		Node:     []string{"node-1"},
		Template: "tpl-1",
	}

	t.Run("diskguard failure rejects with parsed ID", func(t *testing.T) {
		stubGuardsOK(t)
		diskguard.FreePercent = func(string) float64 { return 1.0 }
		repo := &stubTaskRepo{}
		svc := newTestCommonService(repo)

		if _, err := svc.CreateTaskScan(context.Background(), baseTask, oid.Hex(), false); err == nil {
			t.Fatal("expected diskguard error")
		}
		assertRejectedUpdate(t, repo, oid)
	})

	t.Run("memguard failure rejects with parsed ID", func(t *testing.T) {
		stubGuardsOK(t)
		memguard.AvailablePercent = func() float64 { return 5.0 }
		repo := &stubTaskRepo{}
		svc := newTestCommonService(repo)

		if _, err := svc.CreateTaskScan(context.Background(), baseTask, oid.Hex(), false); err == nil {
			t.Fatal("expected memguard error")
		}
		assertRejectedUpdate(t, repo, oid)
	})

	t.Run("empty node list rejects", func(t *testing.T) {
		stubGuardsOK(t)
		repo := &stubTaskRepo{}
		svc := newTestCommonService(repo)
		taskNoNode := baseTask
		taskNoNode.Node = nil

		if _, err := svc.CreateTaskScan(context.Background(), taskNoNode, oid.Hex(), false); err == nil {
			t.Fatal("expected error for empty node list")
		}
		assertRejectedUpdate(t, repo, oid)
	})

	t.Run("GetScanTemplate error rejects", func(t *testing.T) {
		stubGuardsOK(t)
		repo := &stubTaskRepo{templateErr: errors.New("template db down")}
		svc := newTestCommonService(repo)

		if _, err := svc.CreateTaskScan(context.Background(), baseTask, oid.Hex(), false); err == nil {
			t.Fatal("expected GetScanTemplate error")
		}
		assertRejectedUpdate(t, repo, oid)
	})

	t.Run("all nodes fail push rejects", func(t *testing.T) {
		stubGuardsOK(t)
		repo := &stubTaskRepo{
			pushNodeErrors: map[string]error{
				"node-1": errors.New("redis down"),
				"node-2": errors.New("redis down"),
			},
		}
		svc := newTestCommonService(repo)
		multiNode := baseTask
		multiNode.Node = []string{"node-1", "node-2"}

		if _, err := svc.CreateTaskScan(context.Background(), multiNode, oid.Hex(), false); err == nil {
			t.Fatal("expected error when all nodes fail push")
		}
		assertRejectedUpdate(t, repo, oid)
	})

	t.Run("partial node push failure succeeds without reject", func(t *testing.T) {
		stubGuardsOK(t)
		repo := &stubTaskRepo{
			pushNodeErrors: map[string]error{
				"node-1": errors.New("redis timeout"),
			},
		}
		svc := newTestCommonService(repo)
		multiNode := baseTask
		multiNode.Node = []string{"node-1", "node-2"}

		if _, err := svc.CreateTaskScan(context.Background(), multiNode, oid.Hex(), false); err != nil {
			t.Fatalf("expected partial success, got err: %v", err)
		}
		if len(repo.updates) != 0 {
			t.Fatalf("partial push success must not call rejectTask, got %d updates", len(repo.updates))
		}
		if len(repo.pushedNodes) != 1 || repo.pushedNodes[0] != "node-2" {
			t.Fatalf("pushedNodes = %v, want [node-2]", repo.pushedNodes)
		}
	})
}

func TestCreateScanResumeNeverCallsRejectTask(t *testing.T) {
	oid := primitive.NewObjectID()
	baseTask := models.Task{
		Name:     "resume-demo",
		Target:   "example.com",
		Node:     []string{"node-1"},
		Template: "tpl-1",
	}

	cases := []struct {
		name  string
		setup func(*stubTaskRepo)
		task  models.Task
	}{
		{
			name: "diskguard",
			setup: func(_ *stubTaskRepo) {
				diskguard.FreePercent = func(string) float64 { return 1.0 }
			},
			task: baseTask,
		},
		{
			name: "memguard",
			setup: func(_ *stubTaskRepo) {
				memguard.AvailablePercent = func() float64 { return 5.0 }
			},
			task: baseTask,
		},
		{
			name:  "empty nodes",
			setup: func(_ *stubTaskRepo) {},
			task:  models.Task{Name: "resume-empty", Template: "tpl-1"},
		},
		{
			name: "template error",
			setup: func(r *stubTaskRepo) {
				r.templateErr = errors.New("missing template")
			},
			task: baseTask,
		},
		{
			name: "all nodes fail LPushNodeTask",
			setup: func(r *stubTaskRepo) {
				r.pushNodeErrors = map[string]error{"node-1": errors.New("redis down")}
			},
			task: baseTask,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubGuardsOK(t)
			repo := &stubTaskRepo{}
			tc.setup(repo)
			svc := newTestCommonService(repo)

			if _, err := svc.CreateTaskScanResume(context.Background(), tc.task, oid.Hex()); err == nil {
				t.Fatalf("%s: expected error", tc.name)
			}
			if len(repo.updates) != 0 {
				t.Fatalf("%s: resume=true must NEVER call rejectTask, got %d updates", tc.name, len(repo.updates))
			}
		})
	}
}

func TestResolveBindProject(t *testing.T) {
	pidA := primitive.NewObjectID()
	pidB := primitive.NewObjectID()
	pidC := primitive.NewObjectID()
	projects := []models.Project{
		{ID: pidA, Name: "etoro-2026-11", RootDomains: []string{"etoro.com", "etoro.co.uk"}},
		{ID: pidB, Name: "Acme-Corp", RootDomains: []string{"*.acme.com", "shared.example.com"}},
		{ID: pidC, Name: "artex-own-infra", RootDomains: []string{"shared.example.com"}},
	}

	// 1. 已显式设置 bindProject：保持不变
	if got := ResolveBindProject(&models.Task{BindProject: "  explicit-id  ", TargetSource: "project", Project: []string{pidA.Hex()}}, projects); got != "explicit-id" {
		t.Fatalf("explicit bindProject = %q, want explicit-id", got)
	}

	// 2. targetSource == "project" 且 project 切片只有 1 个项目
	if got := ResolveBindProject(&models.Task{TargetSource: "project", Project: []string{" " + pidA.Hex() + " ", ""}}, projects); got != pidA.Hex() {
		t.Fatalf("single project source = %q, want %s", got, pidA.Hex())
	}
	// 多项目不自动绑定
	if got := ResolveBindProject(&models.Task{TargetSource: "project", Project: []string{pidA.Hex(), pidB.Hex()}}, projects); got != "" {
		t.Fatalf("multi project source should not bind, got %q", got)
	}

	// 3. PSL 根域名匹配（含多段后缀 .co.uk、URL、子域名）
	if got := ResolveBindProject(&models.Task{
		Name:   "map-auto-1",
		Target: "https://api.etoro.co.uk:8443/v1\napp.etoro.com",
	}, projects); got != pidA.Hex() {
		t.Fatalf("PSL root domain match = %q, want %s", got, pidA.Hex())
	}

	// 已命中 + 未命中混合：所有命中的目标唯一指向 pidA
	if got := ResolveBindProject(&models.Task{
		Name:   "map-auto-2",
		Target: "sub.etoro.com\n1.2.3.4\nunrelated-new.org",
	}, projects); got != pidA.Hex() {
		t.Fatalf("matched+unmatched = %q, want %s", got, pidA.Hex())
	}

	// 歧义：两个不同项目各自命中
	if got := ResolveBindProject(&models.Task{
		Name:   "map-ambig-1",
		Target: "etoro.com\nacme.com",
	}, projects); got != "" {
		t.Fatalf("cross-project ambiguity must not bind, got %q", got)
	}

	// 歧义：同一根域被两个项目共有
	if got := ResolveBindProject(&models.Task{
		Name:   "map-ambig-2",
		Target: "sub.shared.example.com",
	}, projects); got != "" {
		t.Fatalf("shared domain ambiguity must not bind, got %q", got)
	}

	// 4. Fallback：huntdeck-<platform>-<slug>-YYYYMMDD-HHMMSS... 名称匹配（含大小写不敏感与连字符 slug）
	if got := ResolveBindProject(&models.Task{
		Name:   "huntdeck-hackerone-acme-corp-20261201-120000",
		Target: "new-scope.example.net",
	}, projects); got != pidB.Hex() {
		t.Fatalf("huntdeck slug case-insensitive match = %q, want %s", got, pidB.Hex())
	}
	if got := ResolveBindProject(&models.Task{
		Name:   "huntdeck-bugcrowd-artex-own-infra-20261201-120000-2",
		Target: "10.0.0.1",
	}, projects); got != pidC.Hex() {
		t.Fatalf("huntdeck hyphenated slug match = %q, want %s", got, pidC.Hex())
	}
	// 同名域名歧义时，仍可通过 HuntDeck 名称反查唯一项目
	if got := ResolveBindProject(&models.Task{
		Name:   "huntdeck-intigriti-artex-own-infra-20261201-120000",
		Target: "shared.example.com",
	}, projects); got != pidC.Hex() {
		t.Fatalf("huntdeck fallback on ambiguous domain = %q, want %s", got, pidC.Hex())
	}
	// 非 huntdeck 格式不匹配
	if got := ResolveBindProject(&models.Task{
		Name:   "manual-acme-corp-20261201-120000",
		Target: "unknown.example.net",
	}, projects); got != "" {
		t.Fatalf("non-huntdeck name should not match, got %q", got)
	}
}

func TestApplyProjectConsistency(t *testing.T) {
	pid := primitive.NewObjectID().Hex()

	// targetSource=project 仅传 bindProject 时回填 Project 切片
	t1 := &models.Task{TargetSource: "project", BindProject: " " + pid + " "}
	ApplyProjectConsistency(t1, nil)
	if t1.BindProject != pid || !reflect.DeepEqual(t1.Project, []string{pid}) {
		t.Fatalf("unexpected project source consistency: bind=%q proj=%v", t1.BindProject, t1.Project)
	}

	// general 任务自动绑定时保持 Project 一致
	oid := primitive.NewObjectID()
	t2 := &models.Task{TargetSource: "general", Target: "sub.example.com"}
	ApplyProjectConsistency(t2, []models.Project{{ID: oid, Name: "demo", RootDomains: []string{"example.com"}}})
	if t2.BindProject != oid.Hex() || !reflect.DeepEqual(t2.Project, []string{oid.Hex()}) {
		t.Fatalf("general task consistency: bind=%q proj=%v", t2.BindProject, t2.Project)
	}

	// asset 检索来源不回写 Project，避免收窄计划任务后续检索范围
	t3 := &models.Task{TargetSource: "asset", Target: "sub.example.com"}
	ApplyProjectConsistency(t3, []models.Project{{ID: oid, Name: "demo", RootDomains: []string{"example.com"}}})
	if t3.BindProject != oid.Hex() || len(t3.Project) != 0 {
		t.Fatalf("asset source must not backfill Project slice: bind=%q proj=%v", t3.BindProject, t3.Project)
	}
}

func TestInsertAutoBindsBindProject(t *testing.T) {
	stubGuardsOK(t)
	pid := primitive.NewObjectID()
	repo := &stubTaskRepo{scanAttempted: make(chan struct{}, 4)}
	svc := &service{
		taskRepo:          repo,
		projectService:    &stubProjectService{projects: []models.Project{{ID: pid, Name: "etoro", RootDomains: []string{"etoro.com"}}}, targets: "app.etoro.com"},
		nodeService:       &stubNodeService{},
		dictionaryService: &stubDictService{},
		portsService:      &stubPortService{},
	}

	// 1. PSL 根域名在 Insert 中自动绑定 bindProject 并写入 taskRepo
	task1 := &models.Task{
		Name:         "map-etoro-scan",
		Target:       "https://trade.etoro.com/login",
		Node:         []string{"node-1"},
		Template:     "tpl-1",
		TargetSource: "general",
	}
	if _, err := svc.Insert(context.Background(), task1); err != nil {
		t.Fatalf("Insert PSL task failed: %v", err)
	}
	<-repo.scanAttempted
	if task1.BindProject != pid.Hex() {
		t.Fatalf("task1.BindProject = %q, want %s", task1.BindProject, pid.Hex())
	}
	repo.mu.Lock()
	saved := repo.insertedTasks[len(repo.insertedTasks)-1]
	repo.mu.Unlock()
	if saved.BindProject != pid.Hex() {
		t.Fatalf("saved task BindProject = %q, want %s", saved.BindProject, pid.Hex())
	}

	// 2. targetSource == "project" 且只传 bindProject 时回填 Project 切片并正常取目标
	task2 := &models.Task{
		Name:         "proj-scan",
		Node:         []string{"node-1"},
		Template:     "tpl-1",
		TargetSource: "project",
		BindProject:  pid.Hex(),
	}
	if _, err := svc.Insert(context.Background(), task2); err != nil {
		t.Fatalf("Insert project task failed: %v", err)
	}
	<-repo.scanAttempted
	if !reflect.DeepEqual(task2.Project, []string{pid.Hex()}) || task2.Target != "app.etoro.com" {
		t.Fatalf("unexpected task2 project/target: project=%v target=%q", task2.Project, task2.Target)
	}
}
