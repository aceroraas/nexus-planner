package jev

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

const (
	AnalysisCauseKey       = "run_cause"
	AnalysisPlanAdjustKey  = "plan_adjustment"
	AnalysisRetryKey       = "retry_recommendation"
	AnalysisWeakStepKey    = "weak_step"
	AnalysisMaxStateRunes  = 12000
	AnalysisMaxStepOptions = 12

	AnalysisCauseSuccess          = "success"
	AnalysisCauseFixableFailure   = "fixable_failure"
	AnalysisCausePermanentFailure = "permanent_failure"
	AnalysisCauseCostlySuccess    = "costly_success"
	AnalysisCauseUnclear          = "unclear"

	AnalysisAdjustKeep   = "keep"
	AnalysisAdjustAdjust = "adjust"
	AnalysisAdjustHuman  = "human"

	AnalysisRetryYes = "retry"
	AnalysisRetryNo  = "skip"

	AnalysisWeakNone  = "none"
	AnalysisWeakOther = "other"
)

func AnalysisCauseCriteria() map[string]string {
	return map[string]string{
		AnalysisCauseSuccess:          "El run terminó bien y logró el objetivo.",
		AnalysisCauseFixableFailure:   "Falló por una causa corregible (test, configuración, reintento, permiso faltante).",
		AnalysisCausePermanentFailure: "Falló por una causa que requiere cambiar el enfoque o el plan.",
		AnalysisCauseCostlySuccess:    "Terminó bien pero gastó demasiados tokens, tiempo o pasos.",
		AnalysisCauseUnclear:          "No se puede determinar la causa con el contexto disponible.",
	}
}

func AnalysisPlanAdjustCriteria() map[string]string {
	return map[string]string{
		AnalysisAdjustKeep:   "El plan funcionó; no hace falta cambiar pasos ni instrucciones.",
		AnalysisAdjustAdjust: "Conviene ajustar pasos, prompts, modelo, esfuerzo o criterios de aceptación.",
		AnalysisAdjustHuman:  "Hace falta revisión humana detallada antes de cambiar el plan.",
	}
}

func AnalysisRetryCriteria() map[string]string {
	return map[string]string{
		AnalysisRetryYes: "Tiene sentido reintentar el run o el paso débil.",
		AnalysisRetryNo:  "No conviene reintentar sin cambios.",
	}
}

type RunAnalysisStep struct {
	Position         int
	Title            string
	Status           string
	Model            string
	Error            string
	Output           string
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
	ReasoningTokens  int
	CostUSD          float64
}

type RunAnalysisInput struct {
	RunID                 string
	RunTitle              string
	RunStatus             string
	RunError              string
	PlanName              string
	PlanDescription       string
	ProjectName           string
	Direct                bool
	Steps                 []RunAnalysisStep
	TotalInputTokens      int
	TotalOutputTokens     int
	TotalCacheReadTokens  int
	TotalCacheWriteTokens int
	TotalReasoningTokens  int
	TotalCostUSD          float64
}

type RunAnalysisDecision struct {
	Cause                       string
	CauseProbability            float64
	CauseProbabilities          map[string]float64
	PlanAdjustment              string
	PlanAdjustmentProbability   float64
	PlanAdjustmentProbabilities map[string]float64
	RetryRecommendation         string
	RetryProbability            float64
	RetryProbabilities          map[string]float64
	WeakStep                    string
	WeakStepProbability         float64
	WeakStepProbabilities       map[string]float64
	WeakStepIndex               int
	WeakStepTitle               string
	Options                     map[string]map[string]string
	Threshold                   float64
	ThresholdMet                bool
	Model                       string
	ModelUsed                   string
	Provider                    string
	Usage                       Usage
	LatencyMS                   int
}

var analysisRedactions = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?s)-----BEGIN [^-]+-----.*?-----END [^-]+-----`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]+`), `${1} [REDACTADO]`},
	{regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|refresh[_-]?token|secret|password|passwd|token)\b\s*[:=]\s*["']?[^\s"',;]+`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b[A-Za-z0-9_]*(?:api[_-]?key|access[_-]?token|refresh[_-]?token|secret|password|passwd|token)["']?\s*[:=]\s*["']?[^\s"',;]+`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)["'][^"']*(?:api[_-]?key|secret|token|password|passwd)[^"']*["']\s*:\s*["'][^"']+["']`), `"[REDACTADO]"`},
	{regexp.MustCompile(`\b[A-Fa-f0-9]{32,}\b`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)\b[A-Z][A-Z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD)\s*=\s*[^\s"',;]+`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)(?:^|[\s"'(])--?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|token|secret|password|passwd|auth)\s+[^\s"',;]+`), "[REDACTADO]"},
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`), "sk-[REDACTADO]"},
	{regexp.MustCompile(`\b[sr]k_(?:live|test)_[A-Za-z0-9]{8,}`), "[REDACTADO]"},
	{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{10,}`), "gh_[REDACTADO]"},
	{regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{10,}`), "gh_[REDACTADO]"},
	{regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{10,}`), "glpat-[REDACTADO]"},
	{regexp.MustCompile(`\bnpm_[A-Za-z0-9]{10,}`), "npm_[REDACTADO]"},
	{regexp.MustCompile(`\bhf_[A-Za-z0-9]{10,}`), "hf_[REDACTADO]"},
	{regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{8,}`), "xox-[REDACTADO]"},
	{regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), "AKIA[REDACTADO]"},
	{regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`), "AIza[REDACTADO]"},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`), "[REDACTADO-JWT]"},
	{regexp.MustCompile(`([a-z][a-z0-9+.-]*://)[^/\s:@]+:[^/\s@]+@`), `${1}[REDACTADO]@`},
	{regexp.MustCompile(`/(?:home|Users)/[^/\s]+`), "~"},
}

var commandLikeText = regexp.MustCompile(`(?i)(?:^|[\s` + "`" + `$(])(?:sudo\s+)?(?:rm|curl|wget|bash|sh|zsh|powershell|python[0-9.]*|node|npm|pnpm|yarn|go|git|docker|kubectl|chmod|chown|cat|grep|rg|sed|awk|find|ls|cp|mv|mkdir|rmdir|dd|mkfs|nc|ncat|ssh|scp|rsync|eval|exec|echo|printf|systemctl|service|apt|apt-get|brew|pip|uv|terraform|aws|gcloud|az|openssl|tar|zip|unzip|tee|xargs|env|export|source)\b|\|\||&&|\$\(|>\s*[/~.]`)

func redactAnalysisText(s string) string {
	out := s
	for _, rule := range analysisRedactions {
		out = rule.re.ReplaceAllString(out, rule.with)
	}
	return out
}

// redactExportText removes secret formats and replaces free text that looks
// like a raw shell command. The export must never leak resources or commands.
func redactExportText(s string) string {
	out := strings.TrimSpace(redactAnalysisText(s))
	if out == "" {
		return ""
	}
	if commandLikeText.MatchString(out) {
		return "[REDACTADO]"
	}
	return out
}

func redactExportAction(s string) string {
	out := strings.TrimSpace(redactAnalysisText(s))
	if strings.ContainsAny(out, " \t\r\n|;&`$()") && commandLikeText.MatchString(out) {
		return "[REDACTADO]"
	}
	return out
}

func analysisStepCriteria(in RunAnalysisInput) (map[string]string, map[string]int, map[string]string) {
	criteria := map[string]string{
		AnalysisWeakNone: "Ningún paso en particular: el resultado fue parejo o el problema fue del run completo.",
	}
	index := map[string]int{AnalysisWeakNone: -1}
	titles := map[string]string{AnalysisWeakNone: "Ninguno"}
	for i, st := range in.Steps {
		if i >= AnalysisMaxStepOptions {
			if len(in.Steps) > AnalysisMaxStepOptions {
				criteria[AnalysisWeakOther] = "Un paso posterior al 12; revisar el final del run."
				index[AnalysisWeakOther] = -1
				titles[AnalysisWeakOther] = "Paso posterior"
			}
			break
		}
		key := fmt.Sprintf("step_%d", i+1)
		title := truncateRunes(strings.TrimSpace(st.Title), 140)
		if title == "" {
			title = fmt.Sprintf("Paso %d", i+1)
		}
		state := strings.TrimSpace(st.Status)
		if state == "" {
			state = "sin estado"
		}
		criteria[key] = fmt.Sprintf("Paso %d (%s): %s", i+1, state, title)
		index[key] = i
		titles[key] = title
	}
	return criteria, index, titles
}

func buildAnalysisState(in RunAnalysisInput, weakCriteria map[string]string) string {
	var b strings.Builder
	b.WriteString("Run terminado de Nexus Planner (estado acotado; textos sensibles redactados)\n")
	fmt.Fprintf(&b, "Proyecto: %s\n", truncateRunes(strings.TrimSpace(in.ProjectName), 200))
	fmt.Fprintf(&b, "Plan: %s\n", truncateRunes(strings.TrimSpace(in.PlanName), 300))
	if desc := strings.TrimSpace(in.PlanDescription); desc != "" {
		fmt.Fprintf(&b, "Estrategia del plan: %s\n", truncateRunes(redactAnalysisText(desc), 800))
	}
	fmt.Fprintf(&b, "Run: %s (%s)\n", truncateRunes(strings.TrimSpace(in.RunTitle), 250), defaultOr(in.RunStatus, "sin estado"))
	if in.Direct {
		b.WriteString("Tipo: tarea directa (posible plan reusable)\n")
	}
	if errText := strings.TrimSpace(in.RunError); errText != "" {
		fmt.Fprintf(&b, "Error del run: %s\n", truncateRunes(redactAnalysisText(errText), 500))
	}
	fmt.Fprintf(&b, "Costo total (USD): %.6f · tokens: %d entrada / %d salida", in.TotalCostUSD, in.TotalInputTokens, in.TotalOutputTokens)
	if in.TotalCacheReadTokens > 0 || in.TotalCacheWriteTokens > 0 {
		fmt.Fprintf(&b, " / caché %d lectura, %d escritura", in.TotalCacheReadTokens, in.TotalCacheWriteTokens)
	}
	if in.TotalReasoningTokens > 0 {
		fmt.Fprintf(&b, " / razonamiento %d", in.TotalReasoningTokens)
	}
	b.WriteString("\n")
	b.WriteString("Pasos:\n")
	for i, st := range in.Steps {
		if i >= AnalysisMaxStepOptions {
			fmt.Fprintf(&b, "- … %d pasos posteriores omitidos\n", len(in.Steps)-i)
			break
		}
		title := truncateRunes(strings.TrimSpace(st.Title), 180)
		if title == "" {
			title = fmt.Sprintf("Paso %d", i+1)
		}
		fmt.Fprintf(&b, "- #%d [%s] %s · modelo %s · tokens %d→%d",
			i+1, defaultOr(strings.TrimSpace(st.Status), "sin estado"), title,
			truncateRunes(defaultOr(strings.TrimSpace(st.Model), "heredado"), 120),
			st.InputTokens, st.OutputTokens)
		if st.CacheReadTokens > 0 || st.CacheWriteTokens > 0 {
			fmt.Fprintf(&b, " (caché %d/%d)", st.CacheReadTokens, st.CacheWriteTokens)
		}
		if st.ReasoningTokens > 0 {
			fmt.Fprintf(&b, " (razonamiento %d)", st.ReasoningTokens)
		}
		fmt.Fprintf(&b, " · costo US$ %.6f", st.CostUSD)
		if errText := strings.TrimSpace(st.Error); errText != "" {
			fmt.Fprintf(&b, "\n  Error: %s", truncateRunes(redactAnalysisText(errText), 400))
		}
		if out := strings.TrimSpace(st.Output); out != "" {
			fmt.Fprintf(&b, "\n  Salida: %s", truncateRunes(redactAnalysisText(out), 900))
		}
		b.WriteString("\n")
	}
	if len(in.Steps) == 0 {
		b.WriteString("- (sin pasos)\n")
	}
	b.WriteString("Opciones de paso débil: ")
	keys := make([]string, 0, len(weakCriteria))
	for key := range weakCriteria {
		keys = append(keys, key)
	}
	// El orden es solo cosmético para el proveedor; no afecta la validación.
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+weakCriteria[key])
	}
	b.WriteString(strings.Join(parts, " | "))
	return truncateRunes(strings.TrimSpace(b.String()), AnalysisMaxStateRunes)
}

type parsedChoice struct {
	choice string
	prob   float64
	probs  map[string]float64
}

func parseAnalysisChoice(resp *Response, key string, criteria map[string]string) (parsedChoice, string) {
	answer, ok := resp.Answers[key]
	if !ok || answer.Type != "choice" || strings.TrimSpace(answer.Choice) == "" {
		return parsedChoice{}, "respuesta sin choice para " + key
	}
	if _, valid := criteria[answer.Choice]; !valid {
		return parsedChoice{}, "choice fuera de las opciones pedidas en " + key + ": " + answer.Choice
	}
	probability, ok := answer.Probabilities[answer.Choice]
	if !ok || probability < 0 || probability > 1 {
		return parsedChoice{}, "respuesta sin probabilities[choice] válida en " + key
	}
	return parsedChoice{choice: answer.Choice, prob: probability, probs: answer.Probabilities}, ""
}

// AnalyzeRun asks the four closed post-run questions in a single bounded Jev
// call. Text sent to the provider is truncated and secret-redacted before
// leaving the daemon.
func (s *Service) AnalyzeRun(ctx context.Context, in RunAnalysisInput) (RunAnalysisDecision, error) {
	cfg, apiKey, release, err := s.beginJudge(ctx)
	if err != nil {
		return RunAnalysisDecision{}, err
	}
	defer release()
	threshold := cfg.Threshold
	if threshold <= 0 {
		threshold = DefaultThreshold
	}
	requestModel := s.judgeConfig(cfg)
	causeCriteria := AnalysisCauseCriteria()
	planCriteria := AnalysisPlanAdjustCriteria()
	retryCriteria := AnalysisRetryCriteria()
	weakCriteria, weakIndex, weakTitles := analysisStepCriteria(in)
	questions := map[string]Question{
		AnalysisCauseKey: {
			Type:         "choice",
			Instructions: "¿Cuál es la causa principal del resultado del run?",
			Criteria:     causeCriteria,
		},
		AnalysisPlanAdjustKey: {
			Type:         "choice",
			Instructions: "¿Conviene mantener, ajustar o llevar a revisión humana el plan?",
			Criteria:     planCriteria,
		},
		AnalysisRetryKey: {
			Type:         "choice",
			Instructions: "¿Conviene reintentar el run o el paso débil sin cambios?",
			Criteria:     retryCriteria,
		},
		AnalysisWeakStepKey: {
			Type:         "choice",
			Instructions: "¿Cuál fue el paso más débil del run?",
			Criteria:     weakCriteria,
		},
	}
	resp, elapsed, callErr := s.runJudgeRequest(ctx, cfg, apiKey, Request{
		Model:     requestModel,
		State:     buildAnalysisState(in, weakCriteria),
		Questions: questions,
	})
	if callErr != nil {
		return RunAnalysisDecision{}, callErr
	}
	cause, detail := parseAnalysisChoice(resp, AnalysisCauseKey, causeCriteria)
	if detail != "" {
		return RunAnalysisDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: detail}, elapsed)
	}
	adjust, detail := parseAnalysisChoice(resp, AnalysisPlanAdjustKey, planCriteria)
	if detail != "" {
		return RunAnalysisDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: detail}, elapsed)
	}
	retry, detail := parseAnalysisChoice(resp, AnalysisRetryKey, retryCriteria)
	if detail != "" {
		return RunAnalysisDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: detail}, elapsed)
	}
	weak, detail := parseAnalysisChoice(resp, AnalysisWeakStepKey, weakCriteria)
	if detail != "" {
		return RunAnalysisDecision{}, s.badJudge(ctx, cfg, &ProviderError{Kind: StatusBadResponse, Detail: detail}, elapsed)
	}
	thresholdMet := cause.prob >= threshold && adjust.prob >= threshold && retry.prob >= threshold && weak.prob >= threshold
	if err := s.judgeSuccess(ctx, cfg, elapsed); err != nil {
		return RunAnalysisDecision{}, err
	}
	s.logger.Info("jev.run_analyzed", "cause", cause.choice, "adjustment", adjust.choice, "retry", retry.choice, "weak_step", weak.choice, "threshold_met", thresholdMet, "latency_ms", elapsed)
	return RunAnalysisDecision{
		Cause: cause.choice, CauseProbability: cause.prob, CauseProbabilities: cause.probs,
		PlanAdjustment: adjust.choice, PlanAdjustmentProbability: adjust.prob, PlanAdjustmentProbabilities: adjust.probs,
		RetryRecommendation: retry.choice, RetryProbability: retry.prob, RetryProbabilities: retry.probs,
		WeakStep: weak.choice, WeakStepProbability: weak.prob, WeakStepProbabilities: weak.probs,
		WeakStepIndex: weakIndex[weak.choice], WeakStepTitle: weakTitles[weak.choice],
		Options: map[string]map[string]string{
			AnalysisCauseKey: causeCriteria, AnalysisPlanAdjustKey: planCriteria,
			AnalysisRetryKey: retryCriteria, AnalysisWeakStepKey: weakCriteria,
		},
		Threshold: threshold, ThresholdMet: thresholdMet,
		Model: requestModel, ModelUsed: resp.Model, Provider: resp.Provider,
		Usage: resp.Usage, LatencyMS: elapsed,
	}, nil
}
