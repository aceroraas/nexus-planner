// Package analyzer builds a short, deterministic brief for a project folder.
// It reads only known manifests/docs (never .env, secrets or arbitrary files)
// so "analyze folder" is fast and does not spend model tokens.
package analyzer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type Brief struct {
	Name        string   `json:"name,omitempty"`
	Description string   `json:"description"`
	Stack       []string `json:"stack,omitempty"`
	KeyDirs     []string `json:"key_dirs,omitempty"`
	Commands    []string `json:"commands,omitempty"`
}

const (
	maxDescriptionRunes = 2000
	maxSummaryRunes     = 600
	maxReadBytes        = 128 << 10
)

var makeTarget = regexp.MustCompile(`(?m)^([A-Za-z0-9_.-]+):`)

var junkDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true, "node_modules": true,
	"vendor": true, "dist": true, "build": true, "target": true,
	".next": true, ".nuxt": true, ".cache": true, "coverage": true,
	"tmp": true, "temp": true, ".venv": true, "venv": true,
	"bin": true, "obj": true, ".idea": true, ".vscode": true,
}

var keyDirNames = map[string]bool{
	"app": true, "apps": true, "cmd": true, "internal": true, "pkg": true,
	"src": true, "web": true, "frontend": true, "ui": true, "mobile": true,
	"docs": true, "doc": true, "deploy": true, "infra": true, "scripts": true,
	"tests": true, "test": true, "database": true, "db": true, "migrations": true,
	"public": true, "config": true, "lib": true, "packages": true, "services": true,
}

func Analyze(input string) (Brief, error) {
	root, err := resolveDir(input)
	if err != nil {
		return Brief{}, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return Brief{}, err
	}
	var dirs, files []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || junkDirs[name] {
			continue
		}
		if entry.IsDir() {
			dirs = append(dirs, name)
		} else {
			files = append(files, name)
		}
	}
	sort.Strings(dirs)
	sort.Strings(files)

	stack := []string{}
	commands := []string{}
	addStack := func(value string) {
		for _, existing := range stack {
			if existing == value {
				return
			}
		}
		stack = append(stack, value)
	}
	addCommand := func(value string) {
		for _, existing := range commands {
			if existing == value {
				return
			}
		}
		commands = append(commands, value)
	}

	if _, ok := readKnown(root, "go.mod"); ok {
		addStack("Go")
		addCommand("go test ./...")
		addCommand("go build ./...")
	}
	if data, ok := readKnown(root, "tsconfig.json"); ok {
		_ = data
		addStack("TypeScript")
	}
	if data, ok := readKnown(root, "package.json"); ok {
		parsePackage(data, "", addStack, addCommand)
	}
	for _, sub := range []string{"web", "frontend", "ui", "app"} {
		if data, ok := readKnown(filepath.Join(root, sub), "package.json"); ok {
			parsePackage(data, sub, addStack, addCommand)
			break
		}
	}
	if data, ok := readKnown(root, "composer.json"); ok {
		parseComposer(data, addStack, addCommand)
	}
	if _, ok := readKnown(root, "requirements.txt"); ok {
		addStack("Python")
		addCommand("pytest")
	}
	if _, ok := readKnown(root, "pyproject.toml"); ok {
		addStack("Python")
		addCommand("pytest")
	}
	if _, ok := readKnown(root, "Cargo.toml"); ok {
		addStack("Rust")
		addCommand("cargo test")
	}
	if _, ok := readKnown(root, "pubspec.yaml"); ok {
		addStack("Flutter")
		addStack("Dart")
	}
	if _, ok := readKnown(root, "Gemfile"); ok {
		addStack("Ruby")
		addCommand("bundle exec rake test")
	}
	if _, ok := readKnown(root, "pom.xml"); ok {
		addStack("Java")
		addCommand("mvn test")
	}
	if _, ok := readKnown(root, "build.gradle"); ok {
		addStack("JVM")
		addCommand("gradle test")
	}
	if _, ok := readKnown(root, "build.gradle.kts"); ok {
		addStack("JVM")
		addCommand("gradle test")
	}
	if _, ok := readKnown(root, "Dockerfile"); ok {
		addStack("Docker")
	}
	if _, ok := readKnown(root, "docker-compose.yml"); ok {
		addStack("Docker Compose")
		addCommand("docker compose up -d")
	}
	if _, ok := readKnown(root, "docker-compose.yaml"); ok {
		addStack("Docker Compose")
		addCommand("docker compose up -d")
	}
	if data, ok := readKnown(root, "Makefile"); ok {
		addStack("Make")
		for _, match := range makeTarget.FindAllStringSubmatch(string(data), -1) {
			if len(match) < 2 {
				continue
			}
			target := match[1]
			if target == "dev" || target == "build" || target == "test" || target == "run" {
				addCommand("make " + target)
			}
		}
	}

	keyDirs := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if len(keyDirs) >= 10 {
			break
		}
		if keyDirNames[dir] || len(keyDirs) < 6 {
			keyDirs = append(keyDirs, dir)
		}
	}

	summary := readSummary(root)
	var subprojects []string
	if summary == "" || len(stack) == 0 {
		for _, dir := range dirs {
			if len(subprojects) >= 8 {
				break
			}
			sub := filepath.Join(root, dir)
			subSummary := readSummary(sub)
			subStack := detectSubStack(sub)
			if subSummary == "" && len(subStack) == 0 {
				continue
			}
			label := dir
			if subSummary != "" {
				label += ": " + truncateRunes(subSummary, 180)
			} else {
				label += ": " + strings.Join(subStack, ", ")
			}
			subprojects = append(subprojects, label)
			for _, value := range subStack {
				addStack(value)
			}
		}
	}
	name := humanName(filepath.Base(root))
	if name == "" {
		name = filepath.Base(root)
	}
	var b strings.Builder
	if summary != "" {
		b.WriteString(summary)
		b.WriteString("\n\n")
	}
	if len(stack) > 0 {
		b.WriteString("Stack: ")
		b.WriteString(strings.Join(stack, ", "))
		b.WriteString("\n")
	}
	if len(keyDirs) > 0 {
		b.WriteString("Estructura: ")
		b.WriteString(strings.Join(keyDirs, ", "))
		b.WriteString("\n")
	}
	if len(subprojects) > 0 {
		b.WriteString("Subproyectos:\n")
		for _, line := range subprojects {
			b.WriteString("- ")
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	if len(commands) > 0 {
		b.WriteString("Cómo correr/tests: ")
		b.WriteString(strings.Join(commands, ", "))
		b.WriteString("\n")
	}
	b.WriteString("Reglas: revisar AGENTS.md y la documentación del repo.")
	description := truncateRunes(strings.TrimSpace(b.String()), maxDescriptionRunes)
	return Brief{Name: name, Description: description, Stack: stack, KeyDirs: keyDirs, Commands: commands}, nil
}

func resolveDir(input string) (string, error) {
	value := strings.TrimSpace(input)
	if value == "" {
		return "", fmt.Errorf("carpeta vacía")
	}
	if strings.HasPrefix(value, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		value = filepath.Join(home, strings.TrimPrefix(value, "~"))
	}
	abs, err := filepath.Abs(value)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("carpeta no encontrada: %s", abs)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s no es una carpeta", abs)
	}
	return abs, nil
}

func readKnown(root, name string) ([]byte, bool) {
	path := filepath.Join(root, name)
	info, err := os.Lstat(path)
	if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return nil, false
	}
	if len(data) > maxReadBytes {
		data = data[:maxReadBytes]
	}
	return data, true
}

func parsePackage(data []byte, prefix string, addStack, addCommand func(string)) {
	var pkg struct {
		Name            string            `json:"name"`
		Scripts         map[string]string `json:"scripts"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return
	}
	addStack("Node.js")
	all := map[string]bool{}
	for name := range pkg.Dependencies {
		all[name] = true
	}
	for name := range pkg.DevDependencies {
		all[name] = true
	}
	for _, dep := range []struct{ key, label string }{
		{"react", "React"}, {"next", "Next.js"}, {"vue", "Vue"}, {"svelte", "Svelte"},
		{"vite", "Vite"}, {"express", "Express"}, {"nestjs", "NestJS"}, {"electron", "Electron"},
		{"typescript", "TypeScript"},
	} {
		if all[dep.key] {
			addStack(dep.label)
		}
	}
	base := "npm run "
	if prefix != "" {
		base = "npm --prefix " + prefix + " run "
	}
	for _, script := range []string{"dev", "build", "test", "lint"} {
		if _, ok := pkg.Scripts[script]; ok {
			addCommand(base + script)
		}
	}
}

func parseComposer(data []byte, addStack, addCommand func(string)) {
	var composer struct {
		Require map[string]string `json:"require"`
	}
	if json.Unmarshal(data, &composer) != nil {
		return
	}
	addStack("PHP")
	for dep := range composer.Require {
		switch {
		case strings.Contains(dep, "laravel"):
			addStack("Laravel")
		case strings.Contains(dep, "symfony"):
			addStack("Symfony")
		}
	}
	addCommand("composer install")
	addCommand("composer test")
}

func detectSubStack(root string) []string {
	var out []string
	line := strings.ToLower(projectLine(root))
	for _, pair := range []struct{ key, label string }{
		{"php", "PHP"}, {"laravel", "Laravel"}, {"flutter", "Flutter"},
		{"dart", "Dart"}, {"go ", "Go"}, {"rust", "Rust"}, {"python", "Python"},
		{"java", "Java"}, {"react", "React"}, {"node", "Node.js"},
	} {
		if strings.Contains(line, pair.key) {
			out = append(out, pair.label)
		}
	}
	add := func(value string) {
		for _, existing := range out {
			if existing == value {
				return
			}
		}
		out = append(out, value)
	}
	if _, ok := readKnown(root, "go.mod"); ok {
		add("Go")
	}
	if data, ok := readKnown(root, "package.json"); ok {
		var pkg struct {
			Dependencies    map[string]string `json:"dependencies"`
			DevDependencies map[string]string `json:"devDependencies"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			add("Node.js")
			all := map[string]bool{}
			for name := range pkg.Dependencies {
				all[name] = true
			}
			for name := range pkg.DevDependencies {
				all[name] = true
			}
			for _, dep := range []struct{ key, label string }{
				{"react", "React"}, {"next", "Next.js"}, {"vue", "Vue"}, {"svelte", "Svelte"},
				{"vite", "Vite"}, {"typescript", "TypeScript"}, {"express", "Express"},
				{"dhtmlx", "DHTMLX"}, {"jquery", "jQuery"},
			} {
				if all[dep.key] {
					add(dep.label)
				}
			}
		}
	}
	if data, ok := readKnown(root, "composer.json"); ok {
		var composer struct {
			Require map[string]string `json:"require"`
		}
		if json.Unmarshal(data, &composer) == nil {
			add("PHP")
			for dep := range composer.Require {
				if strings.Contains(dep, "laravel") {
					add("Laravel")
				}
				if strings.Contains(dep, "symfony") {
					add("Symfony")
				}
			}
		}
	}
	if _, ok := readKnown(root, "pubspec.yaml"); ok {
		add("Flutter")
		add("Dart")
	}
	if _, ok := readKnown(root, "Cargo.toml"); ok {
		add("Rust")
	}
	if _, ok := readKnown(root, "requirements.txt"); ok {
		add("Python")
	}
	if _, ok := readKnown(root, "pyproject.toml"); ok {
		add("Python")
	}
	if _, ok := readKnown(root, "Gemfile"); ok {
		add("Ruby")
	}
	return out
}

func projectLine(root string) string {
	data, ok := readKnown(root, "AGENTS.md")
	if !ok {
		return ""
	}
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		lower := strings.ToLower(line)
		if !strings.HasPrefix(lower, "proyecto:") && !strings.HasPrefix(lower, "project:") {
			continue
		}
		value := line
		if idx := strings.Index(value, ":"); idx >= 0 {
			value = value[idx+1:]
		}
		value = strings.ReplaceAll(value, "**", "")
		value = strings.ReplaceAll(value, "`", "")
		value = strings.TrimSpace(value)
		if usefulSummary(value) {
			return truncateRunes(value, 500)
		}
	}
	return ""
}

func usefulSummary(text string) bool {
	text = strings.TrimSpace(text)
	if len([]rune(text)) < 20 {
		return false
	}
	lower := strings.ToLower(strings.TrimLeft(text, "*`_> "))
	for _, bad := range []string{"sudo ", "para asistentes", "instructions", "versión actual", "version actual", "última verificación", "ultima verificacion"} {
		if strings.HasPrefix(lower, bad) {
			return false
		}
	}
	return true
}

func readSummary(root string) string {
	if line := projectLine(root); line != "" {
		return line
	}
	for _, name := range []string{"README.md", "README.MD", "readme.md", "README", "AGENTS.md"} {
		data, ok := readKnown(root, name)
		if !ok {
			continue
		}
		if text := firstParagraph(string(data)); text != "" && usefulSummary(text) {
			return truncateRunes(text, maxSummaryRunes)
		}
	}
	return ""
}

func firstParagraph(text string) string {
	lines := strings.Split(text, "\n")
	var kept []string
	inParagraph := false
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			if inParagraph && len(kept) > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "[![") || strings.HasPrefix(line, "![") || strings.HasPrefix(line, "```") || strings.HasPrefix(line, "---") {
			continue
		}
		if strings.HasPrefix(line, "<") && strings.HasSuffix(line, ">") {
			continue
		}
		inParagraph = true
		kept = append(kept, line)
		if len(kept) >= 6 {
			break
		}
	}
	return strings.TrimSpace(strings.Join(kept, " "))
}

func humanName(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(name, "_", " "), "-", " "))
	if name == "" {
		return ""
	}
	runes := []rune(name)
	return strings.ToUpper(string(runes[0])) + string(runes[1:])
}

func truncateRunes(value string, max int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= max {
		return string(runes)
	}
	return strings.TrimSpace(string(runes[:max]))
}
