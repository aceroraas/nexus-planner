package planner

import (
	"regexp"
	"strings"
)

var redactionRules = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?s)-----BEGIN [^-]+-----.*`), "[REDACTADO]"},
	{regexp.MustCompile(`-----END [^-]+-----`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]+`), `${1} [REDACTADO]`},
	{regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|refresh[_-]?token|secret|password|passwd|token)\b\s*[:=]\s*["']?[^\s"',;]+`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b[A-Za-z0-9_]*(?:api[_-]?key|access[_-]?token|refresh[_-]?token|secret|password|passwd|token)["']?\s*[:=]\s*["']?[^\s"',;]+`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)["'][^"']*(?:api[_-]?key|secret|token|password|passwd)[^"']*["']\s*:\s*["'][^"']+["']`), `"[REDACTADO]"`},
	{regexp.MustCompile(`\b[A-Fa-f0-9]{32,}\b`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)\b[A-Z][A-Z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD)\s*=\s*[^\s"',;]+`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)(?:^|[\s"'(])--?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|token|secret|password|passwd|auth)\s+[^\s"',;]+`), "[REDACTADO]"},
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`), "sk-[REDACTADO]"},
	{regexp.MustCompile(`\b[sr]k_(?:live|test)_[A-Za-z0-9]{8,}`), "[REDACTADO]"},
	{regexp.MustCompile(`\bwhsec_[A-Za-z0-9_-]{8,}`), "whsec_[REDACTADO]"},
	{regexp.MustCompile(`(?i)\b(?:bot)?\d{6,13}:[A-Za-z0-9_-]{30,}\b`), "[REDACTADO-TELEGRAM]"},
	{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{10,}`), "gh_[REDACTADO]"},
	{regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{10,}`), "gh_[REDACTADO]"},
	{regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{10,}`), "glpat-[REDACTADO]"},
	{regexp.MustCompile(`\bnpm_[A-Za-z0-9]{10,}`), "npm_[REDACTADO]"},
	{regexp.MustCompile(`\bhf_[A-Za-z0-9]{10,}`), "hf_[REDACTADO]"},
	{regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{8,}`), "xox-[REDACTADO]"},
	{regexp.MustCompile(`\bxapp-[A-Za-z0-9-]{10,}`), "xapp-[REDACTADO]"},
	{regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), "AKIA[REDACTADO]"},
	{regexp.MustCompile(`\bASIA[0-9A-Z]{16}\b`), "ASIA[REDACTADO]"},
	{regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`), "AIza[REDACTADO]"},
	{regexp.MustCompile(`\bya29\.[A-Za-z0-9_-]{10,}`), "ya29.[REDACTADO]"},
	{regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`), "SG.[REDACTADO]"},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`), "[REDACTADO-JWT]"},
	{regexp.MustCompile(`([a-z][a-z0-9+.-]*://)[^/\s:@]+:[^/\s@]+@`), `${1}[REDACTADO]@`},
	{regexp.MustCompile(`/(?:home|Users)/[^/\s]+`), "~"},
}

var commandLikeText = regexp.MustCompile(`(?i)(?:^|[\s` + "`" + `$(])(?:sudo\s+)?(?:rm|curl|wget|bash|sh|zsh|powershell|python[0-9.]*|node|npm|pnpm|yarn|go|git|docker|kubectl|chmod|chown|cat|grep|rg|sed|awk|find|ls|cp|mv|mkdir|rmdir|dd|mkfs|nc|ncat|ssh|scp|rsync|eval|exec|echo|printf|systemctl|service|apt|apt-get|brew|pip|uv|terraform|aws|gcloud|az|openssl|tar|zip|unzip|tee|xargs|env|export|source)\b|\|\||&&|\$\(|>\s*[/~.]`)

// RedactJevSecrets removes known secret/token/credential formats.
func RedactJevSecrets(s string) string {
	out := s
	for _, rule := range redactionRules {
		out = rule.re.ReplaceAllString(out, rule.with)
	}
	return out
}

// RedactJevText removes secrets and redacts free text that looks like a raw
// shell command. Used both when storing layers and when exporting them.
func RedactJevText(s string) string {
	out := strings.TrimSpace(RedactJevSecrets(s))
	if out == "" {
		return ""
	}
	if commandLikeText.MatchString(out) {
		return "[REDACTADO]"
	}
	return out
}

// RedactJevAction redacts secrets and command lines while preserving simple
// tool names such as bash/edit/shell.
func RedactJevAction(s string) string {
	out := strings.TrimSpace(RedactJevSecrets(s))
	if strings.ContainsAny(out, " \t\r\n|;&`$()") && commandLikeText.MatchString(out) {
		return "[REDACTADO]"
	}
	return out
}

func RedactJevOptions(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[RedactJevText(k)] = RedactJevText(v)
	}
	return out
}

func sanitizeLearningDecision(row LearningDecision) LearningDecision {
	row.Mode = RedactJevSecrets(row.Mode)
	row.Question = RedactJevText(row.Question)
	row.Options = RedactJevOptions(row.Options)
	row.Choice = RedactJevText(row.Choice)
	row.Risk = RedactJevSecrets(row.Risk)
	row.Action = RedactJevAction(row.Action)
	row.FallbackReason = RedactJevText(row.FallbackReason)
	row.SkippedReason = RedactJevText(row.SkippedReason)
	row.Outcome = RedactJevSecrets(row.Outcome)
	row.OutcomeSource = RedactJevSecrets(row.OutcomeSource)
	row.OutcomeNote = RedactJevText(row.OutcomeNote)
	row.HumanDecision = RedactJevText(row.HumanDecision)
	row.RetryOutcome = RedactJevText(row.RetryOutcome)
	return row
}

func sanitizeJevDecision(d JevDecision) JevDecision {
	d.Question = RedactJevText(d.Question)
	d.Options = RedactJevOptions(d.Options)
	d.Choice = RedactJevText(d.Choice)
	d.FallbackReason = RedactJevText(d.FallbackReason)
	d.SkippedReason = RedactJevText(d.SkippedReason)
	d.Model = RedactJevSecrets(d.Model)
	d.ModelUsed = RedactJevSecrets(d.ModelUsed)
	d.WouldAction = RedactJevSecrets(d.WouldAction)
	d.OutcomeNote = RedactJevText(d.OutcomeNote)
	d.HumanDecision = RedactJevText(d.HumanDecision)
	d.RetryOutcome = RedactJevText(d.RetryOutcome)
	return d
}

func sanitizeJevRouting(r JevRouting) JevRouting {
	r.Question = RedactJevText(r.Question)
	r.Options = RedactJevOptions(r.Options)
	r.Choice = RedactJevText(r.Choice)
	r.FallbackReason = RedactJevText(r.FallbackReason)
	r.SkippedReason = RedactJevText(r.SkippedReason)
	r.Model = RedactJevSecrets(r.Model)
	r.ModelUsed = RedactJevSecrets(r.ModelUsed)
	r.OutcomeNote = RedactJevText(r.OutcomeNote)
	return r
}

func sanitizePermissionDecision(p JevPermissionDecision) JevPermissionDecision {
	p.Mode = RedactJevSecrets(p.Mode)
	p.Question = RedactJevText(p.Question)
	p.Options = RedactJevOptions(p.Options)
	p.Action = RedactJevAction(p.Action)
	if len(p.Resources) > 0 {
		resources := make([]string, 0, len(p.Resources))
		for _, res := range p.Resources {
			resources = append(resources, RedactJevText(res))
		}
		p.Resources = resources
	}
	p.Risk = RedactJevSecrets(p.Risk)
	p.SkippedReason = RedactJevText(p.SkippedReason)
	p.FallbackReason = RedactJevText(p.FallbackReason)
	p.Model = RedactJevSecrets(p.Model)
	p.ModelUsed = RedactJevSecrets(p.ModelUsed)
	p.OutcomeNote = RedactJevText(p.OutcomeNote)
	p.HumanDecision = RedactJevText(p.HumanDecision)
	return p
}

func sanitizePlanReview(r JevPlanReview) JevPlanReview {
	r.Mode = RedactJevSecrets(r.Mode)
	r.Question = RedactJevText(r.Question)
	r.Options = RedactJevOptions(r.Options)
	r.Choice = RedactJevText(r.Choice)
	r.FallbackReason = RedactJevText(r.FallbackReason)
	r.SkippedReason = RedactJevText(r.SkippedReason)
	r.Model = RedactJevSecrets(r.Model)
	r.ModelUsed = RedactJevSecrets(r.ModelUsed)
	r.OutcomeNote = RedactJevText(r.OutcomeNote)
	return r
}

func sanitizeRunAnalysis(a JevAnalysis) JevAnalysis {
	a.Mode = RedactJevSecrets(a.Mode)
	a.FallbackReason = RedactJevText(a.FallbackReason)
	a.SkippedReason = RedactJevText(a.SkippedReason)
	a.Model = RedactJevSecrets(a.Model)
	a.ModelUsed = RedactJevSecrets(a.ModelUsed)
	a.OutcomeNote = RedactJevText(a.OutcomeNote)
	a.WeakStepTitle = RedactJevText(a.WeakStepTitle)
	a.WeakStep = RedactJevText(a.WeakStep)
	return a
}
