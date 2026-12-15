package permissions

import (
	"encoding/json"
	"regexp"
	"strings"

	"nexus/internal/opencode"
)

// High-risk patterns are intentionally conservative: if any matches, Jev never
// auto-approves the tool call, even if its probability says "low risk".
var highRiskPatterns = []*regexp.Regexp{
	// Deletion / irreversible writes.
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
	// System / privilege / process control.
	regexp.MustCompile(`(?i)(^|[\s;&|])(sudo|doas|su)\s+`),
	regexp.MustCompile(`(?i)\b(chown|chmod)\s+`),
	regexp.MustCompile(`(?i)\b(kill|pkill|killall|taskkill)\b`),
	regexp.MustCompile(`(?i)\b(reboot|shutdown|poweroff|halt)\b`),
	regexp.MustCompile(`(?i)\b(systemctl|service|iptables|ufw|mount|umount|crontab)\b`),
	regexp.MustCompile(`(?i)\bstop-process\b`),
	regexp.MustCompile(`(?i)\b(format|diskpart)\b`),
	// Destructive git / database / remote shell pipes.
	regexp.MustCompile(`(?i)\bgit\s+push\b.*(\s-f\b|--force|--force-with-lease)`),
	regexp.MustCompile(`(?i)\bgit\s+reset\s+--hard\b`),
	regexp.MustCompile(`(?i)\bgit\s+clean\b.*\s-f`),
	regexp.MustCompile(`(?i)\bgit\s+filter-branch\b`),
	regexp.MustCompile(`(?i)\b(drop|truncate)\s+(table|database|schema)\b`),
	regexp.MustCompile(`(?i)\bdelete\s+from\b`),
	regexp.MustCompile(`(?i)(curl|wget)[^|]*\|\s*(sh|bash|zsh|pwsh)\b`),
	regexp.MustCompile(`(?i)\bbash\s+-c\b|\beval\s+`),
	// Sensitive paths / credentials.
	regexp.MustCompile(`(?i)(^|[\s/'"=:])(/etc/|/usr/|/bin/|/sbin/|/boot/|/dev/|/proc/|/sys/)`),
	regexp.MustCompile(`(?i)(~|\$home|/home/[^/\s]+)/\.ssh/?`),
	regexp.MustCompile(`(?i)(^|[\s/'"=:])(\.env(\.[^/\s]+)?|master\.key|id_rsa|id_ed25519|\.pem|authorized_keys|credentials(\.json)?)\b`),
}

// IsDestructive reports whether a permission request touches destructive,
// irreversible, system/privilege or credential-sensitive operations. This is
// a deterministic guard independent of Jev: destructive calls always require
// a human decision.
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
