package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/nexusapi"
)

func TestIgnoreProjectPath(t *testing.T) {
	for _, dir := range []string{".git", "node_modules", "dist", "build", "vendor", "target", "coverage"} {
		if !ignoreProjectPath("/p/"+dir, true) {
			t.Fatalf("esperaba ignorar %q", dir)
		}
	}
	for _, dir := range []string{"internal", "cmd", "web", "docs"} {
		if ignoreProjectPath("/p/"+dir, true) {
			t.Fatalf("no esperaba ignorar %q", dir)
		}
	}
	if ignoreProjectPath("/p/.git", false) {
		t.Fatal("un archivo no se debe ignorar solo por llamarse .git")
	}
}

func TestCloneWatchedProjects(t *testing.T) {
	in := map[string]bool{"p1": true, "p2": false, "p3": true}
	out := cloneWatchedProjects(in)
	out["p1"] = false
	if in["p1"] != true {
		t.Fatal("cloneWatchedProjects modificó el mapa original")
	}
	if out["p2"] || !out["p3"] {
		t.Fatalf("clone inesperado: %+v", out)
	}
	if cloneWatchedProjects(nil) != nil {
		t.Fatal("nil debe quedar nil")
	}
}

func TestProjectWatchPanelShowsPreviewAndActions(t *testing.T) {
	a := New(nexusapi.New("http://127.0.0.1:1", "nexus", ""))
	brief := nexusapi.ProjectBrief{Description: "nuevo brief", Stack: []string{"Go"}}
	a.state.Set(state{
		projectChanges: map[string]bool{"p1": true},
		projectBrief:   &brief,
		projectBriefID: "p1",
	})
	tt := ui.NewTester(func() {
		a.projectWatchPanel(nexusapi.Project{ID: "p1", Name: "Demo"}, a.state.Peek())
	}, 700, 400)
	tt.Frame()
	for _, want := range []string{"Cambios detectados", "Preview del brief", "Aplicar brief", "Descartar", "Marcar como visto"} {
		if !tt.HasText(want) {
			t.Fatalf("panel sin %q: %q", want, tt.Texts())
		}
	}
}
