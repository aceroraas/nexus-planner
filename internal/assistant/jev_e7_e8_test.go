package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nexus/internal/jev"
	"nexus/internal/opencode"
	"nexus/internal/planner"
)

type fakeAssistantJev struct {
	mu         sync.Mutex
	configured bool
	calls      int
	decision   jev.PermissionDecision
	err        error
}

func (f *fakeAssistantJev) Configured(context.Context) bool { return f.configured }
func (f *fakeAssistantJev) Threshold() float64              { return 0.90 }
func (f *fakeAssistantJev) JudgePermission(context.Context, jev.PermissionInput) (jev.PermissionDecision, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.decision, f.err
}
func (f *fakeAssistantJev) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func assistantLowDecision(probability float64) jev.PermissionDecision {
	return jev.PermissionDecision{
		Question: jev.PermissionQuestion, Options: jev.PermissionCriteria(),
		Risk: jev.PermissionRiskLow, Probability: probability,
		Probabilities: map[string]float64{jev.PermissionRiskLow: probability},
		Threshold:     0.90, ThresholdMet: probability >= 0.90, Model: jev.ModelOpenRouterJev,
		ModelUsed: "typesafe/jev-1.14-20261014", Usage: jev.Usage{InputTokens: 20, Cost: 0.00001}, LatencyMS: 3,
	}
}

func TestAssistantPermissionFlowAllowlistDestructiveShadowOnAndNoKey(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "archivo.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	replies := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/permission/") && strings.HasSuffix(r.URL.Path, "/reply") && r.Method == http.MethodPost {
			mu.Lock()
			replies = append(replies, r.URL.Path)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: root, JevMode: planner.JevModeOn})
	fake := &fakeAssistantJev{configured: true, decision: assistantLowDecision(0.96)}
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	svc.SetJev(fake)

	// Mode on + allowlisted + low >= threshold => replies once and audits.
	item := opencode.PermissionRequest{ID: "req-on", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	if !svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeOn, item) {
		t.Fatal("permiso allowlisted low >= umbral debería auto-aprobarse")
	}
	if fake.callCount() != 1 || len(replies) != 1 || !strings.HasSuffix(replies[0], "/permission/req-on/reply") {
		t.Fatalf("calls=%d replies=%v", fake.callCount(), replies)
	}

	// Destructive is human without asking Jev, even when Jev would say low.
	itemD := opencode.PermissionRequest{ID: "req-d", SessionID: "ses-global", Action: "bash", Resources: []string{"rm -rf /tmp/datos"}}
	if svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeOn, itemD) {
		t.Fatal("destructivo nunca se auto-aprueba")
	}
	if fake.callCount() != 1 {
		t.Fatalf("destructivo no debe llamar a Jev: calls=%d", fake.callCount())
	}

	// Unknown non-destructive command in on: human without Jev.
	itemU := opencode.PermissionRequest{ID: "req-u", SessionID: "ses-global", Action: "bash", Resources: []string{"echo hola > archivo.txt"}}
	if svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeOn, itemU) {
		t.Fatal("fuera de allowlist en on debe ir a humano")
	}
	if fake.callCount() != 1 {
		t.Fatalf("fuera de allowlist no debe llamar a Jev en on: calls=%d", fake.callCount())
	}

	// Shadow audits the Jev suggestion without replying.
	itemS := opencode.PermissionRequest{ID: "req-s", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	if svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeShadow, itemS) {
		t.Fatal("sombra nunca auto-aprueba")
	}
	if fake.callCount() != 2 || len(replies) != 1 {
		t.Fatalf("sombra calls=%d replies=%v", fake.callCount(), replies)
	}

	// Without key: no calls, no replies, no new trace.
	recordsBefore, err := store.ListJevAuditRecords(ctx, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	fake.configured = false
	itemNoKey := opencode.PermissionRequest{ID: "req-nokey", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	if svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeOn, itemNoKey) {
		t.Fatal("sin key no debe autoaprobar")
	}
	recordsAfter, _ := store.ListJevAuditRecords(ctx, project.ID)
	if fake.callCount() != 2 || len(recordsAfter) != len(recordsBefore) {
		t.Fatalf("sin key llamó=%d records=%d/%d", fake.callCount(), len(recordsBefore), len(recordsAfter))
	}

	records, _ := store.ListJevAuditRecords(ctx, project.ID)
	byRequest := map[string]planner.JevAuditRecord{}
	for _, rec := range records {
		if rec.Type == "permission" {
			byRequest[rec.RequestID] = rec
		}
	}
	if rec := byRequest["req-on"]; rec.DecisionID == "" || !rec.AutoApproved || rec.Risk != jev.PermissionRiskLow || rec.CostUSD == 0 {
		t.Fatalf("auditoría req-on = %+v", rec)
	}
	if rec := byRequest["req-d"]; !rec.Destructive || rec.AutoApproved || !strings.Contains(rec.SkippedReason, "destructiva") {
		t.Fatalf("auditoría req-d = %+v", rec)
	}
	if rec := byRequest["req-u"]; !strings.Contains(rec.SkippedReason, "allowlist") {
		t.Fatalf("auditoría req-u = %+v", rec)
	}
	if rec := byRequest["req-s"]; rec.AutoApproved || !strings.Contains(rec.SkippedReason, "sombra") || rec.Probability != 0.96 {
		t.Fatalf("auditoría req-s = %+v", rec)
	}
	if _, exists := byRequest["req-nokey"]; exists {
		t.Fatal("sin key no debe quedar rastro")
	}

	// Deterministic classifier works without key/project root and sorts labels.
	svc.setTurnPermissionContext(ctx, project.ID)
	cls := svc.ClassifyGlobalPermission(ctx, opencode.PermissionRequest{Action: "bash", Resources: []string{"go test ./..."}})
	if cls.Label != "allowlisted" || cls.Order != 2 {
		t.Fatalf("classify allowlisted = %+v", cls)
	}
	clsD := svc.ClassifyGlobalPermission(ctx, itemD)
	if clsD.Label != "destructive" || clsD.Order != 0 {
		t.Fatalf("classify destructive = %+v", clsD)
	}
	svc.clearTurnPermissionContext()
	clsNoRoot := svc.ClassifyGlobalPermission(ctx, opencode.PermissionRequest{Action: "bash", Resources: []string{"go test ./..."}})
	if clsNoRoot.Allowlisted {
		t.Fatalf("sin proyecto resoluble no debe allowlist: %+v", clsNoRoot)
	}
}

func TestAssistantWaitAutoApprovesPendingPermission(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	replied := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/wait") && r.Method == http.MethodPost:
			time.Sleep(80 * time.Millisecond)
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/permission/request" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.PermissionRequest{
				{ID: "req-wait", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}},
			}})
		case strings.HasSuffix(r.URL.Path, "/permission/req-wait/reply") && r.Method == http.MethodPost:
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			select {
			case replied <- body["decision"]:
			default:
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	store, _ := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: root, JevMode: planner.JevModeOn})
	fake := &fakeAssistantJev{configured: true, decision: assistantLowDecision(0.97)}
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	svc.SetJev(fake)
	oldInterval := globalPermissionPollInterval
	globalPermissionPollInterval = 10 * time.Millisecond
	defer func() { globalPermissionPollInterval = oldInterval }()
	if err := svc.waitGlobalWithPermissions(ctx, "ses-global", project.ID, root, planner.JevModeOn); err != nil {
		t.Fatalf("wait: %v", err)
	}
	select {
	case decision := <-replied:
		if decision != "once" {
			t.Fatalf("decisión = %q", decision)
		}
	case <-time.After(time.Second):
		t.Fatal("wait no auto-aprobó el permiso pendiente")
	}
}

func TestAnalyzeRunTypedReplacesLLMWithoutOpencode(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, planner.Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []planner.Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	if err := store.SaveRunAnalysis(ctx, run.ID, &planner.JevAnalysis{
		Mode: planner.JevModeOn, Cause: jev.AnalysisCauseSuccess, CauseProbability: 0.95,
		PlanAdjustment: jev.AnalysisAdjustKeep, PlanAdjustProbability: 0.94,
		RetryRecommendation: jev.AnalysisRetryNo, RetryProbability: 0.93,
		WeakStep: jev.AnalysisWeakNone, WeakStepProbability: 0.92, WeakStepTitle: "Ninguno",
		Threshold: 0.90, ThresholdMet: true, ReplacedLLM: true,
		ModelUsed: "typesafe/jev-1.14-20261014", CostUSD: 0.00002,
	}); err != nil {
		t.Fatal(err)
	}
	// nil opencode client: if it tried to call the LLM it would fail.
	svc := New(store, nil, nil, nil)
	if err := svc.AnalyzeRun(ctx, run.ID); err != nil {
		t.Fatalf("AnalyzeRun tipado: %v", err)
	}
	msgs, err := store.ListRunMessages(ctx, run.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || !strings.Contains(msgs[0].Content, "Análisis tipado con Decisiones con Jev") ||
		!strings.Contains(msgs[0].Content, "no se ejecutó") {
		t.Fatalf("mensajes = %+v", msgs)
	}
}

func TestAnalyzeRunShadowComparesWithLLM(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/session" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": "ses-run"}})
		case r.URL.Path == "/api/session/ses-run/prompt" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/wait") && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(r.URL.Path, "/api/session/ses-run/message") && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{
				"id": "m1", "type": "assistant",
				"content": []map[string]any{{"type": "text", "text": "Análisis LLM actual"}},
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: t.TempDir()})
	plan, _ := store.CreatePlan(ctx, planner.Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []planner.Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	if err := store.SaveRunAnalysis(ctx, run.ID, &planner.JevAnalysis{
		Mode: planner.JevModeShadow, Cause: jev.AnalysisCauseSuccess, PlanAdjustment: jev.AnalysisAdjustKeep,
		PlanAdjustProbability: 0.94, Threshold: 0.90, ThresholdMet: true,
	}); err != nil {
		t.Fatal(err)
	}
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	if err := svc.AnalyzeRun(ctx, run.ID); err != nil {
		t.Fatalf("AnalyzeRun shadow: %v", err)
	}
	msgs, _ := store.ListRunMessages(ctx, run.ID, 10)
	if len(msgs) != 1 || !strings.Contains(msgs[0].Content, "Análisis LLM actual") {
		t.Fatalf("mensajes = %+v", msgs)
	}
	got, _ := store.GetRun(ctx, run.ID)
	if got.JevAnalysis == nil || !got.JevAnalysis.ComparedWithLLM || got.JevAnalysis.ReplacedLLM {
		t.Fatalf("comparación sombra = %+v", got.JevAnalysis)
	}
}

func TestAssistantPermissionTelemetryOffKeepsMinimalSecurity(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/reply") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	store, _ := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, false); err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: root, JevMode: planner.JevModeOn})
	fake := &fakeAssistantJev{configured: true, decision: assistantLowDecision(0.97)}
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	svc.SetJev(fake)
	item := opencode.PermissionRequest{ID: "req-sec", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	if !svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeOn, item) {
		t.Fatal("la seguridad de permisos en on sigue auto-aprobando allowlisted low")
	}
	if fake.callCount() != 1 {
		t.Fatalf("clasificación de seguridad debe consultar a Jev: %d", fake.callCount())
	}
	sec, err := store.SecurityPermissionAudits(ctx, project.ID)
	if err != nil || len(sec) != 1 || !sec[0].AutoApproved || sec[0].Probability != 0.97 ||
		sec[0].CostUSD != 0 || sec[0].InputTokens != 0 || sec[0].Outcome != "" {
		t.Fatalf("security audit = %+v, %v", sec, err)
	}
	if rows, _ := store.ListLearningDecisions(ctx, project.ID); len(rows) != 0 {
		t.Fatalf("telemetría apagada no debe aprender: %+v", rows)
	}
	if events, _ := store.TelemetryEvents(ctx, project.ID, ""); len(events) != 0 {
		t.Fatalf("telemetría apagada no debe guardar eventos: %+v", events)
	}
}

func TestAssistantHumanPermissionReplyLinksSecurityOutcomeAndEvent(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	replied := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/permission/request" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.PermissionRequest{
				{ID: "req-human", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}},
			}})
		case strings.HasSuffix(r.URL.Path, "/permission/req-human/reply") && r.Method == http.MethodPost:
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			replied = body["decision"]
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	store, _ := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := store.SetGlobalAssistantSession(ctx, "ses-global"); err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: root, JevMode: planner.JevModeShadow})
	fake := &fakeAssistantJev{configured: true, decision: assistantLowDecision(0.96)}
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	svc.SetJev(fake)
	item := opencode.PermissionRequest{ID: "req-human", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	// Shadow does not apply; it leaves a security audit + learned unlabeled row + pending event.
	if svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeShadow, item) {
		t.Fatal("shadow no debe autoaprobar")
	}
	rows, _ := store.ListLearningDecisions(ctx, project.ID)
	if len(rows) != 1 || rows[0].Outcome != "" || rows[0].AutoApproved {
		t.Fatalf("learning inicial = %+v", rows)
	}
	if err := svc.ReplyGlobalPermission(ctx, "req-human", "reject", ""); err != nil {
		t.Fatal(err)
	}
	if replied != "reject" {
		t.Fatalf("reply = %q", replied)
	}
	rows, _ = store.ListLearningDecisions(ctx, project.ID)
	if len(rows) != 1 || rows[0].Outcome != planner.JevOutcomeHumanGateHit || rows[0].HumanDecision != "reject" || rows[0].OutcomeSource != planner.JevOutcomeSourceHuman {
		t.Fatalf("learning tras rechazo = %+v", rows)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].HumanDecision != "reject" || sec[0].ResolvedAt == nil {
		t.Fatalf("security tras rechazo = %+v", sec)
	}
	events, _ := store.TelemetryEvents(ctx, project.ID, "")
	if len(events) != 1 || events[0].Decision != "reject" || events[0].ResolvedAt == nil || events[0].Actor != "human" {
		t.Fatalf("events = %+v", events)
	}
}

func TestAssistantShadowTelemetryOffDoesNotCallJevForPermissions(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/reply") {
			t.Error("sombra apagada no debe responder permisos")
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	store, _ := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, false); err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: root, JevMode: planner.JevModeShadow})
	fake := &fakeAssistantJev{configured: true, decision: assistantLowDecision(0.97)}
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	svc.SetJev(fake)
	item := opencode.PermissionRequest{ID: "req-shadow-off", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	if svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeShadow, item) {
		t.Fatal("shadow apagado no debe autoaprobar")
	}
	if fake.callCount() != 0 {
		t.Fatalf("shadow con telemetría apagada llamó a Jev: %d", fake.callCount())
	}
	sec, err := store.SecurityPermissionAudits(ctx, project.ID)
	if err != nil || len(sec) != 1 || sec[0].AutoApproved || sec[0].Action != "" || len(sec[0].Resources) != 0 {
		t.Fatalf("auditoría mínima shadow = %+v, %v", sec, err)
	}
	if rows, _ := store.ListLearningDecisions(ctx, project.ID); len(rows) != 0 {
		t.Fatalf("shadow apagado no debe aprender: %+v", rows)
	}
	if events, _ := store.TelemetryEvents(ctx, project.ID, ""); len(events) != 0 {
		t.Fatalf("shadow apagado no debe guardar eventos: %+v", events)
	}
}

func TestAssistantAutoApprovalAuditsBeforeReplyAndRollsBackOnFailure(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, _ := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, planner.Project{Name: "Demo", Path: root, JevMode: planner.JevModeOn})
	var mu sync.Mutex
	checkedBeforeReply := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/reply") {
			sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
			mu.Lock()
			checkedBeforeReply = len(sec) == 1 && sec[0].AutoApproved
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	fake := &fakeAssistantJev{configured: true, decision: assistantLowDecision(0.97)}
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	svc.SetJev(fake)
	item := opencode.PermissionRequest{ID: "req-audit-before", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	if !svc.handleAssistantPermission(ctx, project.ID, root, planner.JevModeOn, item) {
		t.Fatal("debería autoaprobar")
	}
	mu.Lock()
	checked := checkedBeforeReply
	mu.Unlock()
	if !checked {
		t.Fatal("ReplyPermission no encontró la auditoría auto-aprobada persistida")
	}

	// If the reply fails, the pre-reply audit must be rolled back to not auto-approved.
	store2, _ := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	defer store2.Close()
	if _, err := store2.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	project2, _ := store2.CreateProject(ctx, planner.Project{Name: "Demo2", Path: root, JevMode: planner.JevModeOn})
	server2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/reply") {
			http.Error(w, "permiso inválido", http.StatusBadRequest)
			return
		}
		http.NotFound(w, r)
	}))
	defer server2.Close()
	svc2 := New(store2, opencode.NewClient(server2.URL, ""), nil, nil)
	svc2.SetJev(&fakeAssistantJev{configured: true, decision: assistantLowDecision(0.97)})
	item2 := opencode.PermissionRequest{ID: "req-audit-fail", SessionID: "ses-global", Action: "bash", Resources: []string{"go test ./..."}}
	if svc2.handleAssistantPermission(ctx, project2.ID, root, planner.JevModeOn, item2) {
		t.Fatal("si falla el reply no debe quedar autoaprobado")
	}
	sec2, _ := store2.SecurityPermissionAudits(ctx, project2.ID)
	if len(sec2) != 1 || sec2[0].AutoApproved {
		t.Fatalf("auditoría tras fallo de reply = %+v", sec2)
	}
}

func TestAssistantCancelsPendingQuestionFormWhileWaiting(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	cancelled := false
	cancelMessage := ""
	cancelCh := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses-form/form":
			mu.Lock()
			done := cancelled
			mu.Unlock()
			if done {
				_, _ = w.Write([]byte(`{"data":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"frm_1","sessionID":"ses-form","title":"Questions"}]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses-form/form/frm_1":
			mu.Lock()
			if !cancelled {
				cancelled = true
				cancelMessage = r.URL.Query().Get("message")
				close(cancelCh)
			}
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/experimental/session/ses-form/wait":
			select {
			case <-cancelCh:
				w.WriteHeader(http.StatusNoContent)
			case <-r.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	svc := New(store, opencode.NewClient(server.URL, ""), nil, nil)
	oldInterval := sessionFormPollInterval
	sessionFormPollInterval = 10 * time.Millisecond
	defer func() { sessionFormPollInterval = oldInterval }()
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := svc.waitSession(waitCtx, "ses-form", func(c context.Context) { svc.cancelPendingForms(c, "ses-form") }); err != nil {
		t.Fatalf("wait con formulario pendiente: %v", err)
	}
	mu.Lock()
	gotMessage := cancelMessage
	gotCancelled := cancelled
	mu.Unlock()
	if !gotCancelled || !strings.Contains(strings.ToLower(gotMessage), "formularios") || !strings.Contains(gotMessage, "question") {
		t.Fatalf("formulario no cancelado con explicación: %v %q", gotCancelled, gotMessage)
	}
	if !strings.Contains(globalPromptText("SISTEMA", "GLOBAL", nil, "hola"), "question") {
		t.Fatal("el prompt global debe advertir contra herramientas de preguntas interactivas")
	}
}
