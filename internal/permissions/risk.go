package permissions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"nexus/internal/opencode"
)

// High-risk patterns are used only to label/audit a denied call. Auto-approval
// is NEVER decided by this blocklist: see CanAutoApprove's allowlist below.
var highRiskPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\brm\s+(-[a-z]*\s+)*`),
	regexp.MustCompile(`(?i)\brmdir\b`),
	regexp.MustCompile(`(?i)\bunlink\b`),
	regexp.MustCompile(`(?i)\bshred\b`),
	regexp.MustCompile(`(?i)\btruncate\b`),
	regexp.MustCompile(`(?i)\bmkfs(\.\w+)?\b`),
	regexp.MustCompile(`(?i)\bdd\s+`),
	regexp.MustCompile(`(?i)\bwipefs\b`),
	regexp.MustCompile(`(?i)\bfdisk\b|\bparted\b`),
	regexp.MustCompile(`(?i)\bdel\s+/[a-z]`),
	regexp.MustCompile(`(?i)\b(rd|rmdir)\s+/s\b`),
	regexp.MustCompile(`(?i)remove-item\s+.*(-recurse|-force)`),
	regexp.MustCompile(`(?i)(^|[\s;&|])(sudo|doas|su)\s+`),
	regexp.MustCompile(`(?i)\b(chown|chmod)\s+`),
	regexp.MustCompile(`(?i)\b(kill|pkill|killall|taskkill)\b`),
	regexp.MustCompile(`(?i)\b(reboot|shutdown|poweroff|halt)\b`),
	regexp.MustCompile(`(?i)\b(systemctl|service|iptables|ufw|mount|umount|crontab)\b`),
	regexp.MustCompile(`(?i)\bstop-process\b`),
	regexp.MustCompile(`(?i)\b(format|diskpart)\b`),
	regexp.MustCompile(`(?i)\bgit\s+push\b.*(\s-f\b|--force|--force-with-lease)`),
	regexp.MustCompile(`(?i)\bgit\s+reset\s+--hard\b`),
	regexp.MustCompile(`(?i)\bgit\s+clean\b.*\s-f`),
	regexp.MustCompile(`(?i)\bgit\s+filter-branch\b`),
	regexp.MustCompile(`(?i)\b(drop|truncate)\s+(table|database|schema)\b`),
	regexp.MustCompile(`(?i)\bdelete\s+from\b`),
	regexp.MustCompile(`(?i)(curl|wget)[^|]*\|\s*(sh|bash|zsh|pwsh)\b`),
	regexp.MustCompile(`(?i)\bbash\s+-c\b|\beval\s+`),
	regexp.MustCompile(`(?i)(^|[\s/'"=:])(/etc/|/usr/|/bin/|/sbin/|/boot/|/dev/|/proc/|/sys/)`),
	regexp.MustCompile(`(?i)(~|\$home|/home/[^/\s]+)/\.ssh/?`),
	regexp.MustCompile(`(?i)(^|[\s/'"=:])(\.env(\.[^/\s]+)?|master\.key|id_rsa|id_ed25519|\.pem|authorized_keys|credentials(\.json)?)\b`),
}

// IsDestructive labels obviously destructive/sensitive requests for audit
// messages. It is not used as the auto-approval decision.
func IsDestructive(req opencode.PermissionRequest) bool {
	parts := []string{req.Action, req.Message}
	parts = append(parts, req.Resources...)
	if req.Metadata != nil {
		if raw, err := json.Marshal(req.Metadata); err == nil {
			parts = append(parts, string(raw))
		}
	}
	text := strings.Join(parts, " \n ")
	for _, pattern := range highRiskPatterns {
		if pattern.MatchString(text) {
			return true
		}
	}
	return false
}

// Classification is the deterministic, key-free permission classifier. It
// only labels and orders requests: it never approves anything by itself.
type Classification struct {
	Label       string `json:"label"`
	Order       int    `json:"order"`
	Allowlisted bool   `json:"allowlisted"`
	Destructive bool   `json:"destructive"`
	Reason      string `json:"reason"`
}

const (
	PermissionLabelDestructive = "destructive"
	PermissionLabelManual      = "manual"
	PermissionLabelAllowlisted = "allowlisted"

	// Lower order means it should be shown/handled first.
	PermissionOrderDestructive = 0
	PermissionOrderManual      = 1
	PermissionOrderAllowlisted = 2
)

// Classify labels a permission request using the deterministic allowlist and
// destructive guard. It works without a Jev key and never grants access.
func Classify(req opencode.PermissionRequest, projectRoot string) Classification {
	destructive := IsDestructive(req)
	allowlisted := !destructive && CanAutoApprove(req, projectRoot)
	switch {
	case destructive:
		return Classification{
			Label: PermissionLabelDestructive, Order: PermissionOrderDestructive,
			Destructive: true, Reason: "acción destructiva o sensible: siempre requiere humano",
		}
	case allowlisted:
		return Classification{
			Label: PermissionLabelAllowlisted, Order: PermissionOrderAllowlisted,
			Allowlisted: true, Reason: "operación conocida segura; solo etiqueta, no aprueba",
		}
	default:
		return Classification{
			Label: PermissionLabelManual, Order: PermissionOrderManual,
			Reason: "fuera de allowlist segura: requiere humano o Jev en modo activo",
		}
	}
}

// CanAutoApprove is the deterministic allowlist: only known-safe operations
// may even be considered for auto-approval. Unknown commands, globs, flags,
// symlinks escaping the project and sensitive paths always go to a human
// without asking Jev. projectRoot is required for path/symlink validation.
func CanAutoApprove(req opencode.PermissionRequest, projectRoot string) bool {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case "edit", "write":
		return allowlistedWrite(req.Resources, projectRoot)
	case "bash", "shell":
		return allowlistedCommand(req.Resources, projectRoot)
	default:
		return false
	}
}

func sensitiveComponent(component string) bool {
	component = strings.ToLower(component)
	switch component {
	case ".git", ".github", ".ssh", ".aws", ".gnupg":
		return true
	}
	if component == ".env" || strings.HasPrefix(component, ".env.") {
		return true
	}
	if component == "master.key" || component == "id_rsa" || component == "id_ed25519" || component == "authorized_keys" {
		return true
	}
	if strings.HasSuffix(component, ".pem") || strings.HasSuffix(component, ".key") {
		return true
	}
	if component == "credentials" || strings.HasPrefix(component, "credentials.") {
		return true
	}
	if component == ".gitlab-ci.yml" || component == "jenkinsfile" {
		return true
	}
	return false
}

func safeComponents(rel string) bool {
	rel = filepath.ToSlash(rel)
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
		if sensitiveComponent(part) {
			return false
		}
	}
	return true
}

func insideRoot(abs, root string) (bool, string) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return false, ""
	}
	rel, err := filepath.Rel(rootAbs, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false, ""
	}
	return true, rel
}

func rejectPathText(raw string) bool {
	if raw == "" || strings.ContainsAny(raw, "\x00\n\r*?[]~") {
		return true
	}
	if strings.HasPrefix(raw, "~") {
		return true
	}
	for _, part := range strings.Split(filepath.ToSlash(raw), "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func rawPathSafe(raw, root string) (string, bool) {
	if rejectPathText(raw) || strings.TrimSpace(root) == "" {
		return "", false
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	p := raw
	if !filepath.IsAbs(p) {
		p = filepath.Join(rootAbs, p)
	}
	p = filepath.Clean(p)
	ok, rel := insideRoot(p, rootAbs)
	if !ok || !safeComponents(rel) {
		return "", false
	}
	return p, true
}

// resolvedExistingPath resolves symlinks and requires the final target to be
// inside the project, non-sensitive and of the requested kind.
func resolvedExistingPath(raw, root string, wantDir bool) bool {
	abs, ok := rawPathSafe(raw, root)
	if !ok {
		return false
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return false
	}
	ok, rel := insideRoot(resolved, root)
	if !ok || !safeComponents(rel) {
		return false
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return false
	}
	if wantDir {
		return info.IsDir()
	}
	if !info.Mode().IsRegular() {
		return false
	}
	return !hardlinked(info)
}

func allowlistedWrite(resources []string, projectRoot string) bool {
	if len(resources) == 0 || strings.TrimSpace(projectRoot) == "" {
		return false
	}
	rootAbs, err := filepath.Abs(projectRoot)
	if err != nil {
		return false
	}
	for _, raw := range resources {
		raw = strings.TrimSpace(raw)
		abs, ok := rawPathSafe(raw, rootAbs)
		if !ok {
			return false
		}
		// Resolve the nearest existing ancestor so a symlinked directory
		// cannot redirect the write outside the project.
		parent := filepath.Dir(abs)
		existing := parent
		for {
			if _, err := os.Lstat(existing); err == nil {
				break
			}
			next := filepath.Dir(existing)
			if next == existing {
				return false
			}
			existing = next
		}
		resolvedAncestor, err := filepath.EvalSymlinks(existing)
		if err != nil {
			return false
		}
		if resolvedAncestor != rootAbs {
			ok, rel := insideRoot(resolvedAncestor, rootAbs)
			if !ok || !safeComponents(rel) {
				return false
			}
		}
		// If the target already exists, reject symlinks and directories.
		if info, err := os.Lstat(abs); err == nil {
			if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
				return false
			}
			if info.Mode().IsRegular() && hardlinked(info) {
				return false
			}
			resolvedTarget, err := filepath.EvalSymlinks(abs)
			if err != nil {
				return false
			}
			if ok, rel := insideRoot(resolvedTarget, rootAbs); !ok || !safeComponents(rel) {
				return false
			}
		}
	}
	return true
}

const shellMetaChars = ";|&<>`$(){}\\'\"\n\r!\x00*?[]"

func containsShellMeta(s string) bool {
	for _, r := range s {
		if r < 0x20 || strings.ContainsRune(shellMetaChars, r) {
			return true
		}
	}
	return false
}

// tokenPathSafe validates a non-flag argument: no home expansion, no parent
// traversal, no glob, no sensitive components (including git's HEAD:.env form)
// and absolute paths must resolve inside projectRoot.
func tokenPathSafe(token, projectRoot string) bool {
	if token == "" {
		return false
	}
	if strings.ContainsAny(token, shellMetaChars) {
		return false
	}
	if strings.HasPrefix(token, "-") {
		if idx := strings.Index(token, "="); idx >= 0 {
			return tokenPathSafe(token[idx+1:], projectRoot)
		}
		return true
	}
	if strings.Contains(token, "~") {
		return false
	}
	// Git object syntax like HEAD:.env or main:.git/config.
	if idx := strings.LastIndex(token, ":"); idx >= 0 {
		suffix := token[idx+1:]
		if suffix != "" {
			if strings.HasPrefix(suffix, "/") || strings.HasPrefix(suffix, "~") {
				return false
			}
			for _, part := range strings.Split(filepath.ToSlash(suffix), "/") {
				if part == ".." || sensitiveComponent(part) {
					return false
				}
			}
		}
	}
	for _, part := range strings.Split(filepath.ToSlash(token), "/") {
		if part == ".." {
			return false
		}
	}
	if strings.HasPrefix(token, "/") {
		_, ok := rawPathSafe(token, projectRoot)
		return ok
	}
	for _, part := range strings.Split(filepath.ToSlash(token), "/") {
		if part != "" && part != "." && sensitiveComponent(part) {
			return false
		}
	}
	return true
}

func allArgsSafe(args []string, projectRoot string) bool {
	for _, arg := range args {
		if !tokenPathSafe(arg, projectRoot) {
			return false
		}
	}
	return true
}

func allowlistedCommand(resources []string, projectRoot string) bool {
	if len(resources) != 1 || strings.TrimSpace(projectRoot) == "" {
		return false
	}
	command := strings.TrimSpace(resources[0])
	if command == "" || len(command) > 2000 || containsShellMeta(command) {
		return false
	}
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return false
	}
	base := fields[0]
	if strings.ContainsAny(base, "/\\") {
		return false
	}
	args := fields[1:]

	switch base {
	case "git":
		return allowlistedGit(args, projectRoot)
	case "go":
		return allowlistedGo(args, projectRoot)
	case "npm", "yarn", "pnpm":
		return allowlistedNodeScript(args)
	case "pytest":
		return allowlistedPytest(args, projectRoot)
	case "cargo":
		return allowlistedCargo(args, projectRoot)
	case "make":
		return len(args) == 1 && (args[0] == "test" || args[0] == "build" || args[0] == "lint" || args[0] == "check")
	case "grep", "rg":
		return allowlistedGrep(base, args, projectRoot)
	case "ls", "pwd", "cat", "head", "tail", "wc", "file", "stat", "diff":
		return allowlistedReadOnly(base, args, projectRoot)
	default:
		return false
	}
}

func gitSafeArg(arg, projectRoot string) bool {
	low := strings.ToLower(arg)
	if strings.HasPrefix(arg, "-O") {
		return false
	}
	for _, blocked := range []string{"--output", "-o", "--ext-diff", "--textconv", "--open-files-in-pager", "--exec-path", "--pager", "--upload-pack"} {
		if low == blocked || strings.HasPrefix(low, blocked+"=") {
			return false
		}
	}
	if strings.HasPrefix(low, "--open-files-in-pager") {
		return false
	}
	return tokenPathSafe(arg, projectRoot)
}

func gitCountFlag(arg string) bool {
	if len(arg) < 2 || arg[0] != '-' {
		return false
	}
	rest := arg[1:]
	if strings.HasPrefix(rest, "n") {
		rest = rest[1:]
	}
	if rest == "" {
		return false
	}
	for _, r := range rest {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func allowlistedGit(args []string, projectRoot string) bool {
	if len(args) == 0 {
		return false
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "status", "rev-parse", "ls-files":
		for _, arg := range rest {
			if !gitSafeArg(arg, projectRoot) {
				return false
			}
		}
		return true
	case "log":
		// Solo metadatos: sin parches ni salida de contenido.
		for i := 0; i < len(rest); i++ {
			arg := rest[i]
			switch {
			case arg == "--oneline" || arg == "--stat" || arg == "--name-only" || arg == "--name-status":
				continue
			case arg == "-n":
				if i+1 >= len(rest) || !gitCountFlag("-"+rest[i+1]) {
					return false
				}
				i++
			case gitCountFlag(arg):
				continue
			case strings.HasPrefix(arg, "--max-count="):
				if !gitCountFlag("-" + strings.TrimPrefix(arg, "--max-count=")) {
					return false
				}
			case strings.HasPrefix(arg, "-"):
				return false
			default:
				if !gitSafeArg(arg, projectRoot) {
					return false
				}
			}
		}
		return true
	case "diff":
		// diff sin flag de metadatos imprime parches; exigir al menos una.
		hasMetadata := false
		for _, arg := range rest {
			switch arg {
			case "--stat", "--name-only", "--name-status":
				hasMetadata = true
			default:
				if strings.HasPrefix(arg, "-") {
					return false
				}
				if !gitSafeArg(arg, projectRoot) {
					return false
				}
			}
		}
		return hasMetadata
	default:
		// show, grep y cualquier otro subcomando quedan fuera: pueden
		// imprimir contenido versionado (incluido .env) sin nombrarlo.
		return false
	}
}

func allowlistedGo(args []string, projectRoot string) bool {
	if len(args) == 0 {
		return false
	}
	sub := args[0]
	if sub != "test" && sub != "build" && sub != "vet" {
		return false
	}
	for _, arg := range args[1:] {
		if strings.HasPrefix(arg, "-") {
			if strings.Contains(arg, "=") {
				key := strings.SplitN(arg, "=", 2)[0]
				switch key {
				case "-race", "-v", "-short", "-failfast", "-cover", "-covermode", "-count", "-run", "-timeout", "-mod", "-tags":
				default:
					return false
				}
				val := strings.SplitN(arg, "=", 2)[1]
				if strings.ContainsAny(val, shellMetaChars) || strings.HasPrefix(val, "/") || strings.Contains(val, "~") {
					return false
				}
				continue
			}
			switch arg {
			case "-race", "-v", "-short", "-failfast", "-cover":
				continue
			default:
				return false
			}
		}
		if !strings.HasPrefix(arg, ".") {
			return false
		}
		if !tokenPathSafe(arg, projectRoot) {
			return false
		}
	}
	return true
}

func allowlistedNodeScript(args []string) bool {
	if len(args) == 1 && (args[0] == "test" || args[0] == "build" || args[0] == "lint" || args[0] == "typecheck" || args[0] == "check") {
		return true
	}
	if len(args) == 2 && (args[0] == "run" || args[0] == "run-script") {
		switch args[1] {
		case "test", "build", "lint", "typecheck", "check":
			return true
		}
	}
	return false
}

func allowlistedPytest(args []string, projectRoot string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") {
			switch {
			case arg == "-q" || arg == "-v" || arg == "-vv" || arg == "-x" || arg == "-s" ||
				arg == "--exitfirst" || arg == "--disable-warnings" ||
				strings.HasPrefix(arg, "--maxfail=") || strings.HasPrefix(arg, "--tb="):
				// allowed simple flags
			case (arg == "-k" || arg == "-m") && i+1 < len(args):
				pattern := args[i+1]
				if containsShellMeta(pattern) || strings.HasPrefix(pattern, "/") || strings.Contains(pattern, "~") || sensitiveComponent(pattern) {
					return false
				}
				i++
			default:
				return false
			}
			continue
		}
		// Positional path argument: resolve symlinks/directories inside project.
		if !resolvedExistingPath(arg, projectRoot, false) && !resolvedExistingPath(arg, projectRoot, true) {
			return false
		}
	}
	return true
}

func allowlistedCargo(args []string, projectRoot string) bool {
	if len(args) == 0 {
		return false
	}
	sub := args[0]
	if sub != "test" && sub != "build" && sub != "check" {
		return false
	}
	for _, arg := range args[1:] {
		if strings.HasPrefix(arg, "-") {
			switch {
			case arg == "-q" || arg == "--quiet" || arg == "-v" || arg == "--verbose" || arg == "--release" || arg == "--all-targets" || arg == "--workspace":
				continue
			default:
				return false
			}
		}
		if !tokenPathSafe(arg, projectRoot) {
			return false
		}
	}
	return true
}

func allowlistedGrep(base string, args []string, projectRoot string) bool {
	var positional []string
	allowFlag := func(arg string) bool {
		if base == "grep" {
			switch arg {
			case "-n", "-i", "-F", "-E", "-v", "-c", "-l", "-H", "-w":
				return true
			}
			return false
		}
		switch arg {
		case "-n", "-i", "-F", "-v", "-c", "-l", "-w":
			return true
		}
		return false
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			if !allowFlag(arg) {
				return false
			}
			continue
		}
		positional = append(positional, arg)
	}
	if len(positional) != 2 {
		return false
	}
	pattern, path := positional[0], positional[1]
	if pattern == "" || containsShellMeta(pattern) || strings.HasPrefix(pattern, "/") || strings.Contains(pattern, "~") || strings.Contains(filepath.ToSlash(pattern), "..") {
		return false
	}
	if sensitiveComponent(pattern) {
		return false
	}
	return resolvedExistingPath(path, projectRoot, false)
}

func allowlistedReadOnly(base string, args []string, projectRoot string) bool {
	if base == "pwd" {
		return len(args) == 0
	}
	var paths []string
	expectNumber := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if expectNumber {
			if _, err := strconv.Atoi(arg); err != nil {
				return false
			}
			expectNumber = false
			continue
		}
		if strings.HasPrefix(arg, "-") {
			switch base {
			case "ls":
				if arg != "-l" && arg != "-h" && arg != "-1" {
					return false
				}
			case "cat":
				if arg != "-n" {
					return false
				}
			case "head":
				switch arg {
				case "-n", "-c":
					expectNumber = true
				default:
					if strings.HasPrefix(arg, "-n") || strings.HasPrefix(arg, "-c") {
						if _, err := strconv.Atoi(arg[2:]); err != nil {
							return false
						}
					} else {
						return false
					}
				}
			case "tail":
				switch arg {
				case "-n", "-c":
					expectNumber = true
				default:
					if strings.HasPrefix(arg, "-n") || strings.HasPrefix(arg, "-c") {
						if _, err := strconv.Atoi(arg[2:]); err != nil {
							return false
						}
					} else {
						return false
					}
				}
			case "wc":
				switch arg {
				case "-l", "-w", "-c", "-m":
				default:
					return false
				}
			case "file":
				return false
			case "stat":
				return false
			case "diff":
				switch arg {
				case "-u", "-q", "--brief":
				default:
					return false
				}
			}
			continue
		}
		if !tokenPathSafe(arg, projectRoot) {
			return false
		}
		paths = append(paths, arg)
	}
	if expectNumber {
		return false
	}
	switch base {
	case "ls":
		for _, p := range paths {
			if !resolvedExistingPath(p, projectRoot, true) && !resolvedExistingPath(p, projectRoot, false) {
				return false
			}
		}
		return true
	case "diff":
		if len(paths) != 2 {
			return false
		}
		return resolvedExistingPath(paths[0], projectRoot, false) && resolvedExistingPath(paths[1], projectRoot, false)
	default:
		if len(paths) == 0 {
			return false
		}
		for _, p := range paths {
			if !resolvedExistingPath(p, projectRoot, false) {
				return false
			}
		}
		return true
	}
}
