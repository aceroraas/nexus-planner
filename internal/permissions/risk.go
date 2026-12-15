package permissions

import (
	"encoding/json"
	"path/filepath"
	"regexp"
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

// CanAutoApprove is the deterministic allowlist introduced after E4 review:
// only known-safe operations may be even considered for auto-approval. Unknown
// commands, tools, flags and paths always go to a human without asking Jev.
// projectRoot is used to require edit/write targets stay inside the project.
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
	case ".git", ".ssh", ".aws", ".gnupg":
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
	return false
}

func safePathComponents(rel string) bool {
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

func pathInsideProject(raw, root string) (bool, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\x00\n\r") {
		return false, ""
	}
	if strings.HasPrefix(raw, "~") {
		return false, ""
	}
	if filepath.IsAbs(raw) {
		rootAbs, err := filepath.Abs(root)
		if err != nil {
			return false, ""
		}
		clean := filepath.Clean(raw)
		rel, err := filepath.Rel(rootAbs, clean)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return false, ""
		}
		if !safePathComponents(rel) {
			return false, ""
		}
		return true, rel
	}
	// Relative path: reject any explicit parent traversal before joining.
	for _, part := range strings.Split(filepath.ToSlash(raw), "/") {
		if part == ".." {
			return false, ""
		}
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return false, ""
	}
	clean := filepath.Clean(filepath.Join(rootAbs, raw))
	rel, err := filepath.Rel(rootAbs, clean)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false, ""
	}
	if !safePathComponents(rel) {
		return false, ""
	}
	return true, rel
}

func allowlistedWrite(resources []string, projectRoot string) bool {
	if len(resources) == 0 || strings.TrimSpace(projectRoot) == "" {
		return false
	}
	for _, raw := range resources {
		ok, _ := pathInsideProject(raw, projectRoot)
		if !ok {
			return false
		}
	}
	return true
}

const shellMetaChars = ";|&<>`$(){}\\'\"\n\r!\x00"

func tokenPathSafe(token, projectRoot string) bool {
	if token == "" || strings.HasPrefix(token, "-") {
		if idx := strings.Index(token, "="); idx >= 0 {
			return tokenPathSafe(token[idx+1:], projectRoot)
		}
		return true
	}
	if strings.Contains(token, "~") {
		return false
	}
	if strings.ContainsAny(token, "\x00\n\r") {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(token), "/") {
		if part == ".." {
			return false
		}
	}
	if strings.HasPrefix(token, "/") {
		ok, _ := pathInsideProject(token, projectRoot)
		return ok
	}
	// Relative path argument: sensitive components and .env/.git etc are not
	// allowed even for read-only commands.
	for _, part := range strings.Split(filepath.ToSlash(token), "/") {
		if part != "" && part != "." && sensitiveComponent(part) {
			return false
		}
	}
	return true
}

func allArgsSafe(args []string, projectRoot string) bool {
	for _, arg := range args {
		if strings.ContainsAny(arg, shellMetaChars) {
			return false
		}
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
	if command == "" || len(command) > 2000 {
		return false
	}
	for _, r := range command {
		if r < 0x20 || strings.ContainsRune(shellMetaChars, r) {
			return false
		}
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
		return allArgsSafe(args, projectRoot)
	case "cargo":
		return allowlistedCargo(args, projectRoot)
	case "make":
		return len(args) == 1 && (args[0] == "test" || args[0] == "build" || args[0] == "lint" || args[0] == "check")
	case "ls", "pwd", "cat", "head", "tail", "grep", "rg", "wc", "file", "stat", "diff", "dirname", "basename":
		return allowlistedReadOnly(base, args, projectRoot)
	default:
		return false
	}
}

func allowlistedGit(args []string, projectRoot string) bool {
	if len(args) == 0 {
		return false
	}
	sub := args[0]
	switch sub {
	case "status", "diff", "log", "show", "rev-parse", "grep", "ls-files":
	default:
		return false
	}
	rest := args[1:]
	for _, arg := range rest {
		low := strings.ToLower(arg)
		for _, blocked := range []string{"--output", "-o", "--ext-diff", "--textconv", "--open-files-in-pager", "--exec-path", "--pager"} {
			if low == blocked || strings.HasPrefix(low, blocked+"=") {
				return false
			}
		}
	}
	return allArgsSafe(rest, projectRoot)
}

func allowlistedGo(args []string, projectRoot string) bool {
	if len(args) == 0 {
		return false
	}
	sub := args[0]
	if sub != "test" && sub != "build" && sub != "vet" {
		return false
	}
	rest := args[1:]
	for _, arg := range rest {
		if strings.HasPrefix(arg, "-") {
			if strings.Contains(arg, "=") {
				key := strings.SplitN(arg, "=", 2)[0]
				switch key {
				case "-race", "-v", "-short", "-failfast", "-cover", "-covermode", "-count", "-run", "-timeout", "-mod", "-tags":
					// allowed boolean/value flags below
				default:
					return false
				}
				val := strings.SplitN(arg, "=", 2)[1]
				if strings.HasPrefix(val, "/") || strings.Contains(val, "~") || strings.Contains(val, ";") || strings.Contains(val, "|") || strings.Contains(val, "&") || strings.Contains(val, "$") || strings.Contains(val, "`") {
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
		if strings.ContainsAny(arg, shellMetaChars) || !tokenPathSafe(arg, projectRoot) {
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

func allowlistedCargo(args []string, projectRoot string) bool {
	if len(args) == 0 {
		return false
	}
	sub := args[0]
	if sub != "test" && sub != "build" && sub != "check" {
		return false
	}
	rest := args[1:]
	for _, arg := range rest {
		if strings.HasPrefix(arg, "-") {
			// --target-dir can point anywhere; only allow common harmless flags.
			switch {
			case arg == "-q" || arg == "--quiet" || arg == "-v" || arg == "--verbose" || arg == "--release" || arg == "--all-targets" || arg == "--workspace":
				continue
			default:
				return false
			}
		}
		if strings.ContainsAny(arg, shellMetaChars) || !tokenPathSafe(arg, projectRoot) {
			return false
		}
	}
	return true
}

func allowlistedReadOnly(base string, args []string, projectRoot string) bool {
	for _, arg := range args {
		low := strings.ToLower(arg)
		switch base {
		case "rg":
			if low == "--pre" || strings.HasPrefix(low, "--pre=") || strings.HasPrefix(low, "--pre-") {
				return false
			}
		case "grep":
			if strings.HasPrefix(low, "--include=") || strings.HasPrefix(low, "--exclude") {
				// harmless filters; keep allowed
			}
		case "diff":
			if low == "--output" || strings.HasPrefix(low, "--output=") {
				return false
			}
		}
	}
	return allArgsSafe(args, projectRoot)
}
