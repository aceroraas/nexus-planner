package planner

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var redactionRules = []struct {
	re   *regexp.Regexp
	with string
}{
	// PEM blocks, including truncated headers without END.
	{regexp.MustCompile(`(?s)-----BEGIN [^-]+-----.*`), "[REDACTADO]"},
	{regexp.MustCompile(`-----END [^-]+-----`), "[REDACTADO]"},
	// HTTP credentials and cookies.
	{regexp.MustCompile(`(?i)\b(set-cookie|cookie)\s*[:=]\s*[^\r\n]+`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b(authorization|authentication|proxy-authorization)\s*[:=]\s*(?:(?:bearer|basic|token|digest|negotiate|ntlm|apikey|api-key|bot)\s+)?["']?[^\s"',;]+`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]+`), `${1} [REDACTADO]`},
	{regexp.MustCompile(`(?i)\b(?:sessionid|session_id|csrftoken|csrf_token|connect\.sid|phpsessid)\s*[:=]\s*["']?[^\s"',;]+`), "[REDACTADO]"},
	// JSON headers: quoted keys and values, including values with spaces such
	// as "Authorization": "Bearer secret" or "Cookie": "sid=...; theme=...".
	{regexp.MustCompile(`(?i)("(?:set-cookie|cookie|authorization|authentication|proxy-authorization)"\s*:\s*")[^"]*(")`), `${1}[REDACTADO]${2}`},
	{regexp.MustCompile(`(?i)('(?:set-cookie|cookie|authorization|authentication|proxy-authorization)'\s*:\s*')[^']*(')`), `${1}[REDACTADO]${2}`},
	// Generic key/value secrets.
	{regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?key(?:_id)?|secret[_-]?access[_-]?key|private[_-]?key|client[_-]?secret|access[_-]?token|refresh[_-]?token|session[_-]?token|id[_-]?token|auth[_-]?token|secret|password|passwd|token)\b\s*[:=]\s*["']?[^\s"',;]+`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b[A-Za-z0-9_]*(?:api[_-]?key|access[_-]?key(?:_id)?|secret[_-]?access[_-]?key|private[_-]?key|client[_-]?secret|access[_-]?token|refresh[_-]?token|session[_-]?token|id[_-]?token|auth[_-]?token|secret|password|passwd|token)["']?\s*[:=]\s*["']?[^\s"',;]+`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)["'][^"']*(?:api[_-]?key|access[_-]?key|private[_-]?key|client[_-]?secret|secret|token|password|passwd|credential|signature|authorization|authentication|proxy-authorization|cookie|set-cookie)[^"']*["']\s*:\s*["'][^"']+["']`), `"[REDACTADO]"`},
	// Identificadores sensibles que no tienen un formato de token propio.
	{regexp.MustCompile(`(?i)\b(?:account|tenant|subscription|organization|org|customer|client|user)[_-]?id\b\s*[:=]\s*["']?[^\s"',;]+`), "[REDACTADO]"},
	{regexp.MustCompile(`\b[A-Fa-f0-9]{32,}\b`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)\b[A-Z][A-Z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD)\s*=\s*[^\s"',;]+`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)(?:^|[\s"'(])--?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|token|secret|password|passwd|auth)\s+[^\s"',;]+`), "[REDACTADO]"},
	// Known vendor token formats.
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
	{regexp.MustCompile(`\b(?:cus|sub|acct|pi|seti|pm|price|prod|evt)_[A-Za-z0-9]{8,}`), "[REDACTADO]"},
	{regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), "AKIA[REDACTADO]"},
	{regexp.MustCompile(`\bASIA[0-9A-Z]{16}\b`), "ASIA[REDACTADO]"},
	{regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`), "AIza[REDACTADO]"},
	{regexp.MustCompile(`\bya29\.[A-Za-z0-9_-]{10,}`), "ya29.[REDACTADO]"},
	{regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`), "SG.[REDACTADO]"},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`), "[REDACTADO-JWT]"},
	// Emails, embedded URL credentials and filesystem paths.
	{regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`), "[REDACTADO]"},
	{regexp.MustCompile(`([a-z][a-z0-9+.-]*://)[^/\s:@]+:[^/\s@]+@`), `${1}[REDACTADO]@`},
	{regexp.MustCompile(`(?i)\bfile://[^\s"'<>|;,)]+`), "file://[REDACTADO]"},
	{regexp.MustCompile(`(^|[\s"'=(\[{,:-])/(?:[^/\s"'` + "`" + `<>|;,)])(?:[^\s"'` + "`" + `<>|;,)]*)`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`(^|[\s"'=(\[{,:-])~[\\/][^\s"'` + "`" + `<>|;,)]*`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`(^|[\s"'=(\[{,:-])\.\.?[\\/][^\s"'` + "`" + `<>|;,)]*`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`\\\\[A-Za-z0-9._$-]+\\[^\s"'<>|;,)]*`), "[REDACTADO]"},
	{regexp.MustCompile(`"(?:~?/|[A-Za-z]:\\\\)[^"]*"`), `"[REDACTADO]"`},
	{regexp.MustCompile(`(?i)\b[A-Za-z]:\\[^\s"'<>|;,)]+`), "[REDACTADO]"},
	// Sensitive file names/identifiers (keys, credentials, env files).
	{regexp.MustCompile(`(?i)\b(?:\.env(?:\.[A-Za-z0-9_-]+)?|master\.key|id_rsa|id_ed25519|authorized_keys|credentials(?:\.json)?)\b`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)\b[A-Za-z0-9_.-]+\.(?:pem|key)\b`), "[REDACTADO]"},
}

var commandLikeText = regexp.MustCompile(`(?i)(?:^|[;\s|&` + "`" + `$(])(?:sudo\s+)?(?:rm|curl|wget|bash|sh|zsh|fish|pwsh|powershell|cmd|python[0-9.]*|perl|ruby|php|lua|node|deno|bun|npx|npm|pnpm|yarn|go|git|docker|podman|kubectl|helm|chmod|chown|chroot|cat|tac|grep|rg|sed|awk|find|xargs|ls|cp|mv|mkdir|rmdir|ln|dd|mkfs|nc|ncat|netcat|socat|ssh|scp|sftp|ftp|telnet|rsync|eval|exec|echo|printf|systemctl|service|apt|apt-get|dpkg|brew|pip|pipx|uv|cargo|rustc|make|cmake|gcc|g\+\+|cc|clang|java|javac|mvn|gradle|dotnet|terraform|aws|gcloud|az|openssl|base64|xxd|sqlite3|mysql|psql|mongosh|redis-cli|tar|zip|unzip|tee|env|export|source|pwd|whoami|touch|kill|mount|umount|journalctl|printenv|uname|nix|nix-shell|wmic|schtasks|reg)\s+[^\s]|\|\||&&|\$\(|>\s*[/~.]`)

// RedactJevSecrets removes known secret/token/credential formats and sensitive
// paths/emails. Used for tightly constrained fields and as the first pass.
func RedactJevSecrets(s string) string {
	out := s
	for _, rule := range redactionRules {
		out = rule.re.ReplaceAllString(out, rule.with)
	}
	return out
}

// RedactJevText removes secrets, sensitive paths/emails and free text that
// looks like a raw or chained shell command. Used both when storing layers and
// when exporting/reporting them.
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

func uniqueRedactedKey(base string, used map[string]bool) string {
	if base == "" {
		base = "[REDACTADO]"
	}
	if !used[base] {
		used[base] = true
		return base
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s#%d", base, i)
		if !used[candidate] {
			used[candidate] = true
			return candidate
		}
	}
}

func sortedKeys[V any](in map[string]V) []string {
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func RedactJevOptions(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	used := make(map[string]bool, len(in))
	for _, k := range sortedKeys(in) {
		key := uniqueRedactedKey(RedactJevText(k), used)
		out[key] = RedactJevText(in[k])
	}
	return out
}

func RedactJevProbabilities(in map[string]float64) map[string]float64 {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]float64, len(in))
	used := make(map[string]bool, len(in))
	for _, k := range sortedKeys(in) {
		key := uniqueRedactedKey(RedactJevText(k), used)
		out[key] = in[k]
	}
	return out
}

func redactJevNestedOptions(in map[string]map[string]string) map[string]map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]map[string]string, len(in))
	used := make(map[string]bool, len(in))
	for _, k := range sortedKeys(in) {
		key := uniqueRedactedKey(RedactJevText(k), used)
		out[key] = RedactJevOptions(in[k])
	}
	return out
}

func sanitizeLearningDecision(row LearningDecision) LearningDecision {
	row.DecisionID = RedactJevText(row.DecisionID)
	row.Type = RedactJevText(row.Type)
	row.ProjectID = RedactJevText(row.ProjectID)
	row.RunID = RedactJevText(row.RunID)
	row.StepID = RedactJevText(row.StepID)
	row.PlanID = RedactJevText(row.PlanID)
	row.Mode = RedactJevText(row.Mode)
	row.Question = RedactJevText(row.Question)
	row.Options = RedactJevOptions(row.Options)
	row.Choice = RedactJevText(row.Choice)
	row.Risk = RedactJevText(row.Risk)
	row.Action = RedactJevAction(row.Action)
	row.FallbackReason = RedactJevText(row.FallbackReason)
	row.SkippedReason = RedactJevText(row.SkippedReason)
	row.Outcome = RedactJevText(row.Outcome)
	row.OutcomeSource = RedactJevText(row.OutcomeSource)
	row.OutcomeNote = RedactJevText(row.OutcomeNote)
	row.HumanDecision = RedactJevText(row.HumanDecision)
	row.RetryOutcome = RedactJevText(row.RetryOutcome)
	return row
}

func sanitizeJevDecision(d JevDecision) JevDecision {
	d.ID = RedactJevText(d.ID)
	d.Mode = RedactJevText(d.Mode)
	d.Question = RedactJevText(d.Question)
	d.Options = RedactJevOptions(d.Options)
	d.Choice = RedactJevText(d.Choice)
	d.Probabilities = RedactJevProbabilities(d.Probabilities)
	d.SkippedReason = RedactJevText(d.SkippedReason)
	d.FallbackReason = RedactJevText(d.FallbackReason)
	d.Model = RedactJevText(d.Model)
	d.ModelUsed = RedactJevText(d.ModelUsed)
	d.WouldAction = RedactJevText(d.WouldAction)
	d.FailureClass = RedactJevText(d.FailureClass)
	d.FailureOutcome = RedactJevText(d.FailureOutcome)
	d.FailureOutcomeSource = RedactJevText(d.FailureOutcomeSource)
	d.Outcome = RedactJevText(d.Outcome)
	d.OutcomeSource = RedactJevText(d.OutcomeSource)
	d.OutcomeNote = RedactJevText(d.OutcomeNote)
	d.HumanDecision = RedactJevText(d.HumanDecision)
	d.RetryOutcome = RedactJevText(d.RetryOutcome)
	return d
}

func sanitizeJevRouting(r JevRouting) JevRouting {
	r.ID = RedactJevText(r.ID)
	r.Mode = RedactJevText(r.Mode)
	r.Question = RedactJevText(r.Question)
	r.Options = RedactJevOptions(r.Options)
	r.Choice = RedactJevText(r.Choice)
	r.Probabilities = RedactJevProbabilities(r.Probabilities)
	r.PreviousModel = RedactJevText(r.PreviousModel)
	r.RoutedModel = RedactJevText(r.RoutedModel)
	r.FallbackReason = RedactJevText(r.FallbackReason)
	r.SkippedReason = RedactJevText(r.SkippedReason)
	r.Model = RedactJevText(r.Model)
	r.ModelUsed = RedactJevText(r.ModelUsed)
	r.Outcome = RedactJevText(r.Outcome)
	r.OutcomeSource = RedactJevText(r.OutcomeSource)
	r.OutcomeNote = RedactJevText(r.OutcomeNote)
	return r
}

func sanitizePermissionDecision(p JevPermissionDecision) JevPermissionDecision {
	p.ID = RedactJevText(p.ID)
	p.RequestID = RedactJevText(p.RequestID)
	p.SessionID = RedactJevText(p.SessionID)
	p.Mode = RedactJevText(p.Mode)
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
	p.Risk = RedactJevText(p.Risk)
	p.Probabilities = RedactJevProbabilities(p.Probabilities)
	p.SkippedReason = RedactJevText(p.SkippedReason)
	p.FallbackReason = RedactJevText(p.FallbackReason)
	p.Model = RedactJevText(p.Model)
	p.ModelUsed = RedactJevText(p.ModelUsed)
	p.HumanDecision = RedactJevText(p.HumanDecision)
	p.Outcome = RedactJevText(p.Outcome)
	p.OutcomeSource = RedactJevText(p.OutcomeSource)
	p.OutcomeNote = RedactJevText(p.OutcomeNote)
	return p
}

func sanitizePlanReview(r JevPlanReview) JevPlanReview {
	r.ID = RedactJevText(r.ID)
	r.PlanID = RedactJevText(r.PlanID)
	r.ProjectID = RedactJevText(r.ProjectID)
	r.Mode = RedactJevText(r.Mode)
	r.Question = RedactJevText(r.Question)
	r.Options = RedactJevOptions(r.Options)
	r.Choice = RedactJevText(r.Choice)
	r.Probabilities = RedactJevProbabilities(r.Probabilities)
	r.FallbackReason = RedactJevText(r.FallbackReason)
	r.SkippedReason = RedactJevText(r.SkippedReason)
	r.Model = RedactJevText(r.Model)
	r.ModelUsed = RedactJevText(r.ModelUsed)
	r.Outcome = RedactJevText(r.Outcome)
	r.OutcomeSource = RedactJevText(r.OutcomeSource)
	r.OutcomeNote = RedactJevText(r.OutcomeNote)
	return r
}

func sanitizeRunAnalysis(a JevAnalysis) JevAnalysis {
	a.ID = RedactJevText(a.ID)
	a.Mode = RedactJevText(a.Mode)
	a.Cause = RedactJevText(a.Cause)
	a.PlanAdjustment = RedactJevText(a.PlanAdjustment)
	a.RetryRecommendation = RedactJevText(a.RetryRecommendation)
	a.WeakStep = RedactJevText(a.WeakStep)
	a.WeakStepTitle = RedactJevText(a.WeakStepTitle)
	a.CauseProbabilities = RedactJevProbabilities(a.CauseProbabilities)
	a.PlanAdjustProbabilities = RedactJevProbabilities(a.PlanAdjustProbabilities)
	a.RetryProbabilities = RedactJevProbabilities(a.RetryProbabilities)
	a.WeakStepProbabilities = RedactJevProbabilities(a.WeakStepProbabilities)
	a.Options = redactJevNestedOptions(a.Options)
	a.FallbackReason = RedactJevText(a.FallbackReason)
	a.SkippedReason = RedactJevText(a.SkippedReason)
	a.Model = RedactJevText(a.Model)
	a.ModelUsed = RedactJevText(a.ModelUsed)
	a.Outcome = RedactJevText(a.Outcome)
	a.OutcomeSource = RedactJevText(a.OutcomeSource)
	a.OutcomeNote = RedactJevText(a.OutcomeNote)
	return a
}

func sanitizeAuditRecord(rec JevAuditRecord) JevAuditRecord {
	rec.DecisionID = RedactJevText(rec.DecisionID)
	rec.Type = RedactJevText(rec.Type)
	rec.ProjectID = RedactJevText(rec.ProjectID)
	rec.PlanID = RedactJevText(rec.PlanID)
	rec.RunID = RedactJevText(rec.RunID)
	rec.StepID = RedactJevText(rec.StepID)
	rec.RequestID = RedactJevText(rec.RequestID)
	rec.SessionID = RedactJevText(rec.SessionID)
	rec.Mode = RedactJevText(rec.Mode)
	rec.Question = RedactJevText(rec.Question)
	rec.Choice = RedactJevText(rec.Choice)
	rec.Probabilities = RedactJevProbabilities(rec.Probabilities)
	rec.Options = RedactJevOptions(rec.Options)
	rec.Risk = RedactJevText(rec.Risk)
	rec.SkippedReason = RedactJevText(rec.SkippedReason)
	rec.FallbackReason = RedactJevText(rec.FallbackReason)
	rec.Model = RedactJevText(rec.Model)
	rec.ModelUsed = RedactJevText(rec.ModelUsed)
	rec.FailureClass = RedactJevText(rec.FailureClass)
	rec.AnalysisCause = RedactJevText(rec.AnalysisCause)
	rec.AnalysisRetry = RedactJevText(rec.AnalysisRetry)
	rec.AnalysisWeakStep = RedactJevText(rec.AnalysisWeakStep)
	rec.AnalysisWeakTitle = RedactJevText(rec.AnalysisWeakTitle)
	rec.Outcome = RedactJevText(rec.Outcome)
	rec.OutcomeSource = RedactJevText(rec.OutcomeSource)
	rec.OutcomeNote = RedactJevText(rec.OutcomeNote)
	rec.HumanDecision = RedactJevText(rec.HumanDecision)
	rec.RetryOutcome = RedactJevText(rec.RetryOutcome)
	return rec
}
