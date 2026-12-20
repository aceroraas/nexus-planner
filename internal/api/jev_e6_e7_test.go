package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"nexus/internal/assistant"
	"nexus/internal/jev"
	"nexus/internal/opencode"
	"nexus/internal/permissions"
	"nexus/internal/planner"
)

func TestPermissionClassifyEndpointWorksWithoutKey(t *testing.T) {
	srv, _ := jevTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("clasificador determinístico no debe llamar al proveedor Jev")
	})
	dir := t.TempDir()
	rec := doJevRequest(srv, http.MethodPost, "/api/projects", `{"name":"Demo","path":`+jsonString(t, dir)+`}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("project = %d %s", rec.Code, rec.Body.String())
	}
	var project planner.Project
	_ = json.Unmarshal(rec.Body.Bytes(), &project)

	var out struct {
		Classification permissions.Classification `json:"classification"`
		RootAvailable  bool                       `json:"root_available"`
		Note           string                     `json:"note"`
	}
	body := `{"project_id":` + jsonString(t, project.ID) + `,"action":"write","resources":["nota.md"]}`
	rec = doJevRequest(srv, http.MethodPost, "/api/permissions/classify", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("classify allowlist = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Classification.Label != permissions.PermissionLabelAllowlisted || !out.Classification.Allowlisted ||
		out.Classification.Order != permissions.PermissionOrderAllowlisted || !out.RootAvailable || out.Note == "" {
		t.Fatalf("classification = %+v", out)
	}

	body = `{"project_id":` + jsonString(t, project.ID) + `,"action":"bash","resources":["rm -rf /tmp/x"]}`
	rec = doJevRequest(srv, http.MethodPost, "/api/permissions/classify", body)
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Classification.Label != permissions.PermissionLabelDestructive || !out.Classification.Destructive ||
		out.Classification.Order != permissions.PermissionOrderDestructive {
		t.Fatalf("classification destructiva = %+v", out)
	}

	// Without a project root the allowlist cannot validate paths: manual only.
	rec = doJevRequest(srv, http.MethodPost, "/api/permissions/classify", `{"action":"write","resources":["nota.md"]}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Classification.Allowlisted || out.Classification.Label != permissions.PermissionLabelManual || out.RootAvailable {
		t.Fatalf("sin proyecto = %+v", out)
	}
	rec = doJevRequest(srv, http.MethodPost, "/api/permissions/classify", `{"project_id":"no-existe","action":"bash","resources":["ls"]}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("proyecto inexistente = %d %s", rec.Code, rec.Body.String())
	}
}

func TestJevCalibrationExportAndOutcomeLabel(t *testing.T) {
	srv, store := jevTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("calibración no debe llamar al proveedor")
	})
	ctx := t.Context()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	rec := doJevRequest(srv, http.MethodPost, "/api/projects", `{"name":"Demo","path":`+jsonString(t, t.TempDir())+`}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("project = %d %s", rec.Code, rec.Body.String())
	}
	var project planner.Project
	_ = json.Unmarshal(rec.Body.Bytes(), &project)
	rec = doJevRequest(srv, http.MethodPost, "/api/plans", `{"project_id":`+jsonString(t, project.ID)+`,"name":"Plan","steps":[{"title":"Paso","prompt":"uno"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("plan = %d %s", rec.Code, rec.Body.String())
	}
	var plan planner.Plan
	_ = json.Unmarshal(rec.Body.Bytes(), &plan)
	run, err := store.CreateRun(ctx, plan.ID, "", "manual")
	if err != nil {
		t.Fatal(err)
	}
	step := run.Steps[0]
	step.Status = planner.StepCompleted
	step.Output = "SALIDA_PRIVADA_NO_EXPORTAR"
	step.JevDecisions = []planner.JevDecision{{
		Mode: planner.JevModeOn, Question: jev.StepQuestion, Choice: jev.StepActionContinue,
		Probability: 0.95, Threshold: 0.90, ThresholdMet: true, Applied: true, CostUSD: 0.001,
	}}
	step.JevRouting = &planner.JevRouting{Mode: planner.JevModeOn, Choice: jev.RouteEconomic, Probability: 0.93, Threshold: 0.90, ThresholdMet: true, Applied: true, CostUSD: 0.002}
	step.JevPermissions = []planner.JevPermissionDecision{{
		Mode: planner.JevModeOn, RequestID: "p1", Action: "bash", Resources: []string{"SECRETO_RECURSO_NO_EXPORTAR"},
		Risk: jev.PermissionRiskLow, Probability: 0.96, Threshold: 0.90, ThresholdMet: true,
		Allowlisted: true, AutoApproved: true, CostUSD: 0.003,
	}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(ctx, run.ID, planner.RunCompleted, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyRunOutcomes(ctx, run.ID, planner.RunCompleted); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveRunAnalysis(ctx, run.ID, &planner.JevAnalysis{
		Mode: planner.JevModeShadow, Cause: jev.AnalysisCauseSuccess, CauseProbability: 0.95,
		PlanAdjustment: jev.AnalysisAdjustKeep, PlanAdjustProbability: 0.94, Threshold: 0.90, ThresholdMet: true,
		ModelUsed: "typesafe/jev-1.14-20261014",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyRunOutcomes(ctx, run.ID, planner.RunCompleted); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetRun(ctx, run.ID)
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, got); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordRunBaseline(ctx, project.ID, got); err != nil {
		t.Fatal(err)
	}
	permID := got.Steps[0].JevPermissions[0].ID
	if permID == "" {
		t.Fatal("la decisión de permiso debe tener id")
	}

	rec = doJevRequest(srv, http.MethodGet, "/api/jev/calibration?project_id="+project.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("calibration = %d %s", rec.Code, rec.Body.String())
	}
	var report jev.CalibrationReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.ProjectID != project.ID || report.Records < 4 || report.Criterion.Ready || len(report.Criterion.Reasons) == 0 {
		t.Fatalf("report = %+v", report)
	}
	var perm, analysis *jev.CalibrationType
	for i := range report.Types {
		switch report.Types[i].Type {
		case "permission":
			perm = &report.Types[i]
		case "analysis":
			analysis = &report.Types[i]
		}
	}
	if perm == nil || perm.Total != 1 || perm.Labeled != 1 || perm.DamagingFalsePositives != 0 || perm.FPUpper95 >= 1 {
		t.Fatalf("tipo permiso = %+v", perm)
	}
	if analysis == nil || analysis.Total != 1 || analysis.Labeled != 1 {
		t.Fatalf("tipo análisis = %+v", analysis)
	}

	// Export JSONL excludes raw outputs and permission resources.
	rec = doJevRequest(srv, http.MethodGet, "/api/jev/calibration/export?project_id="+project.ID, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/x-ndjson") {
		t.Fatalf("export = %d headers=%v", rec.Code, rec.Header())
	}
	body := rec.Body.String()
	for _, forbidden := range []string{"SECRETO_RECURSO_NO_EXPORTAR", "SALIDA_PRIVADA_NO_EXPORTAR"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("el export filtró %q:\n%s", forbidden, body)
		}
	}
	if lines := strings.Split(strings.TrimSpace(body), "\n"); len(lines) < 4 {
		t.Fatalf("export con pocas líneas: %d\n%s", len(lines), body)
	}

	// Outcome API validates and updates the decision.
	rec = doJevRequest(srv, http.MethodPost, "/api/jev/decisions/"+permID+"/outcome", `{"outcome":"banana"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("outcome inválido = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJevRequest(srv, http.MethodPost, "/api/jev/decisions/"+permID+"/outcome", `{"outcome":"incorrect","source":"run_result"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("source inválido = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJevRequest(srv, http.MethodPost, "/api/jev/decisions/"+permID+"/outcome", `{"outcome":"incorrect","source":"post_hoc","damaging":true,"note":"revisado por humano"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"type":"permission"`) {
		t.Fatalf("outcome válido = %d %s", rec.Code, rec.Body.String())
	}
	got, _ = store.GetRun(ctx, run.ID)
	p := got.Steps[0].JevPermissions[0]
	if p.Outcome != planner.JevOutcomeIncorrect || p.OutcomeSource != planner.JevOutcomeSourcePostHoc || !p.Damaging || p.OutcomeNote != "revisado por humano" {
		t.Fatalf("label persistido = %+v", p)
	}
	rec = doJevRequest(srv, http.MethodPost, "/api/jev/decisions/no-existe/outcome", `{"outcome":"correct"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("outcome inexistente = %d %s", rec.Code, rec.Body.String())
	}
}

func TestGlobalAssistantPermissionsIncludeDeterministicClassification(t *testing.T) {
	ctx := t.Context()
	ocServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/permission/request" && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []opencode.PermissionRequest{
				{ID: "req-allow", SessionID: "ses1", Action: "bash", Resources: []string{"go test ./..."}},
				{ID: "req-destructive", SessionID: "ses1", Action: "bash", Resources: []string{"rm -rf /tmp/x"}},
				{ID: "req-manual", SessionID: "ses1", Action: "bash", Resources: []string{"echo hola > archivo"}},
				{ID: "req-other", SessionID: "otra", Action: "bash", Resources: []string{"ls"}},
			}})
			return
		}
		http.NotFound(w, r)
	}))
	defer ocServer.Close()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SetGlobalAssistantSession(ctx, "ses1"); err != nil {
		t.Fatal(err)
	}
	svc := assistant.New(store, opencode.NewClient(ocServer.URL, ""), nil, nil)
	srv := New(Deps{Store: store, Assistant: svc})
	rec := doJevRequest(srv, http.MethodGet, "/api/assistant/global/permissions", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("permissions = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Data []permissionView `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 3 {
		t.Fatalf("items = %+v", out.Data)
	}
	if out.Data[0].Classification.Label != permissions.PermissionLabelDestructive ||
		out.Data[0].Classification.Order != permissions.PermissionOrderDestructive {
		t.Fatalf("el destructivo debe ordenarse primero: %+v", out.Data)
	}
	for _, item := range out.Data {
		if item.Classification.Label == "" {
			t.Fatalf("item sin clasificación: %+v", item)
		}
	}
}
