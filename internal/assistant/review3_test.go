package assistant

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nexus/internal/jev"
	"nexus/internal/opencode"
	"nexus/internal/planner"
)

type blockingAssistantJev struct {
	decision jev.PermissionDecision
	entered  chan struct{}
	release  chan struct{}
	once     sync.Once
}

func (f *blockingAssistantJev) Configured(context.Context) bool { return true }
func (f *blockingAssistantJev) Threshold() float64              { return 0.90 }
func (f *blockingAssistantJev) JudgePermission(context.Context, jev.PermissionInput) (jev.PermissionDecision, error) {
	f.once.Do(func() { close(f.entered) })
	<-f.release
	return f.decision, nil
}

func TestAssistantAutoApprovalFailsClosedWhenBarrierRejectsAudit(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: root, JevMode: planner.JevModeOn})
	replies := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/reply") {
			replies++
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	judge := &blockingAssistantJev{
		decision: assistantLowDecision(0.97),
		entered:  make(chan struct{}),
		release:  make(chan struct{}),
	}
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	svc.SetJev(judge)
	item := opencode.PermissionRequest{ID: "req-barrier", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	result := make(chan bool, 1)
	go func() { result <- svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeOn, item) }()
	select {
	case <-judge.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("el juicio no empezó")
	}
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	close(judge.release)
	if approved := <-result; approved {
		t.Fatal("no debe auto-aprobar sin auditoría persistida")
	}
	if replies != 0 {
		t.Fatalf("respondió opencode sin auditoría: %d", replies)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 0 {
		t.Fatalf("auditoría persistida tras barrera: %+v", sec)
	}
}

func TestAssistantAutoApprovalClaimPreventsDoubleReply(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: root, JevMode: planner.JevModeOn})
	var mu sync.Mutex
	replies := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/reply") {
			mu.Lock()
			replies++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	svc.SetJev(&fakeAssistantJev{configured: true, decision: assistantLowDecision(0.97)})
	item := opencode.PermissionRequest{ID: "req-claim", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeOn, item)
		}()
	}
	wg.Wait()
	mu.Lock()
	gotReplies := replies
	mu.Unlock()
	if gotReplies != 1 {
		t.Fatalf("doble respuesta sin claim: %d", gotReplies)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	approved := 0
	for _, rec := range sec {
		if rec.AutoApproved {
			approved++
		}
	}
	if approved != 1 {
		t.Fatalf("auditorías auto-aprobadas = %d: %+v", approved, sec)
	}
}
