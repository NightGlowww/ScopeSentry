package common

import (
	"context"
	"errors"
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	taskrepo "github.com/Autumn-27/ScopeSentry/internal/repositories/task/task"
	"github.com/Autumn-27/ScopeSentry/internal/services/dictionary"
	"github.com/Autumn-27/ScopeSentry/internal/services/node"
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
}

func (r *stubTaskRepo) UpdateOne(_ context.Context, filter bson.M, update bson.M) error {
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
	r.lpushNodes = append(r.lpushNodes, name)
	if err := r.pushNodeErrors[name]; err != nil {
		return err
	}
	r.pushedNodes = append(r.pushedNodes, name)
	return nil
}

func (r *stubTaskRepo) RPushNodeTask(_ context.Context, name string, _ any) error {
	r.rpushNodes = append(r.rpushNodes, name)
	if err := r.pushNodeErrors[name]; err != nil {
		return err
	}
	r.pushedNodes = append(r.pushedNodes, name)
	return nil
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
