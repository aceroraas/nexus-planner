package analyzer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnalyzeBuildsBriefFromKnownFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "demo-project")
	if err := os.MkdirAll(filepath.Join(root, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module demo\n\ngo 1.26\n")
	write("README.md", "# Demo\n\nAPI para gestionar pedidos y stock.\n")
	write("Makefile", "build:\n\tgo build ./...\ntest:\n\tgo test ./...\n")
	write("web/package.json", `{"scripts":{"dev":"vite","build":"vite build","test":"vitest"},"dependencies":{"react":"19","vite":"8"},"devDependencies":{"typescript":"5"}}`)
	write(".env", "SECRET_TOKEN=no-debe-salir\n")

	brief, err := Analyze(root)
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if brief.Name != "Demo project" {
		t.Fatalf("name = %q", brief.Name)
	}
	for _, want := range []string{
		"API para gestionar pedidos",
		"Stack: Go",
		"React",
		"Vite",
		"npm --prefix web run build",
		"go test ./...",
		"Estructura: web",
	} {
		if !strings.Contains(brief.Description, want) {
			t.Fatalf("description no contiene %q:\n%s", want, brief.Description)
		}
	}
	if strings.Contains(brief.Description, "SECRET_TOKEN") {
		t.Fatal("el brief leyó .env")
	}
	if len([]rune(brief.Description)) > maxDescriptionRunes {
		t.Fatalf("description demasiado larga: %d", len([]rune(brief.Description)))
	}
}

func TestAnalyzeRejectsMissingFolder(t *testing.T) {
	if _, err := Analyze(filepath.Join(t.TempDir(), "no-existe")); err == nil {
		t.Fatal("esperaba error")
	}
}

func TestAnalyzeMonorepoUsesOneLevelSubprojects(t *testing.T) {
	root := filepath.Join(t.TempDir(), "strix")
	for _, dir := range []string{"erp", "erp-app-mobile"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("erp/README.md", "ERP base con DHTMLX y MySQL.\n")
	write("erp/composer.json", `{"require":{"php":"8.3","laravel/framework":"11"}}`)
	write("erp-app-mobile/pubspec.yaml", "name: entregas\n")
	brief, err := Analyze(root)
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	for _, want := range []string{"Subproyectos:", "erp: ERP base", "PHP", "Laravel", "Flutter", "Dart"} {
		if !strings.Contains(brief.Description, want) {
			t.Fatalf("description no contiene %q:\n%s", want, brief.Description)
		}
	}
}
