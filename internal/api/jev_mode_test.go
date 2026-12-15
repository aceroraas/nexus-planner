package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"nexus/internal/planner"
)

func jsonString(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestProjectJevModeValidatesAndPersists(t *testing.T) {
	srv, _ := jevTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("modos no deben llamar al proveedor Jev")
	})
	dir := t.TempDir()
	rec := doJevRequest(srv, http.MethodPost, "/api/projects", `{"name":"Demo","path":`+jsonString(t, dir)+`}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create project = %d %s", rec.Code, rec.Body.String())
	}
	var project planner.Project
	if err := json.Unmarshal(rec.Body.Bytes(), &project); err != nil {
		t.Fatal(err)
	}
	if project.JevMode != planner.JevModeOff {
		t.Fatalf("default jev_mode = %q, quiero off", project.JevMode)
	}
	rec = doJevRequest(srv, http.MethodPatch, "/api/projects/"+project.ID, `{"jev_mode":"shadow"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch shadow = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &project); err != nil {
		t.Fatal(err)
	}
	if project.JevMode != planner.JevModeShadow {
		t.Fatalf("jev_mode = %q", project.JevMode)
	}
	rec = doJevRequest(srv, http.MethodPatch, "/api/projects/"+project.ID, `{"jev_mode":"inventado"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "modo Jev inválido") {
		t.Fatalf("modo inválido = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJevRequest(srv, http.MethodGet, "/api/projects/"+project.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get project = %d", rec.Code)
	}
	var detail struct {
		Project planner.Project `json:"project"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Project.JevMode != planner.JevModeShadow {
		t.Fatalf("persisted jev_mode = %q", detail.Project.JevMode)
	}
}

func TestPlanAndStepJevModeValidateAndPersist(t *testing.T) {
	srv, _ := jevTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("modos no deben llamar al proveedor Jev")
	})
	dir := t.TempDir()
	rec := doJevRequest(srv, http.MethodPost, "/api/projects", `{"name":"Demo","path":`+jsonString(t, dir)+`}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create project = %d %s", rec.Code, rec.Body.String())
	}
	var project planner.Project
	_ = json.Unmarshal(rec.Body.Bytes(), &project)

	bad := `{"project_id":` + jsonString(t, project.ID) + `,"name":"Plan","jev_mode":"raro","steps":[]}`
	rec = doJevRequest(srv, http.MethodPost, "/api/plans", bad)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "modo Jev inválido") {
		t.Fatalf("plan mode inválido = %d %s", rec.Code, rec.Body.String())
	}
	badStep := `{"project_id":` + jsonString(t, project.ID) + `,"name":"Plan","steps":[{"title":"Uno","jev_mode":"raro"}]}`
	rec = doJevRequest(srv, http.MethodPost, "/api/plans", badStep)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "modo Jev inválido") {
		t.Fatalf("step mode inválido = %d %s", rec.Code, rec.Body.String())
	}

	body := `{"project_id":` + jsonString(t, project.ID) + `,"name":"Plan","jev_mode":"shadow","steps":[{"title":"Hereda"},{"title":"On","jev_mode":"on"}]}`
	rec = doJevRequest(srv, http.MethodPost, "/api/plans", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create plan = %d %s", rec.Code, rec.Body.String())
	}
	var plan planner.Plan
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.JevMode != planner.JevModeShadow || len(plan.Steps) != 2 {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.Steps[0].JevMode != "" || plan.Steps[1].JevMode != planner.JevModeOn {
		t.Fatalf("steps modes = %q / %q", plan.Steps[0].JevMode, plan.Steps[1].JevMode)
	}

	patch := `{"name":"Plan","jev_mode":"","steps":[{"title":"Uno","jev_mode":"off"}]}`
	rec = doJevRequest(srv, http.MethodPatch, "/api/plans/"+plan.ID, patch)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch plan = %d %s", rec.Code, rec.Body.String())
	}
	var patched planner.Plan
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatal(err)
	}
	if patched.JevMode != "" || len(patched.Steps) != 1 || patched.Steps[0].JevMode != planner.JevModeOff {
		t.Fatalf("plan tras patch = %+v", patched)
	}
}
