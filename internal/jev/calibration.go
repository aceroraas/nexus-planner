package jev

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"nexus/internal/planner"
)

const (
	CalibrationMinPermission     = 100
	CalibrationMinOtherType      = 50
	CalibrationMinNearThreshold  = 25
	CalibrationNearThresholdLow  = 0.85
	CalibrationMaxDamagingFP     = 0
	CalibrationMaxPermissionFP   = 0
	CalibrationMaxDestructiveOK  = 0
	CalibrationMaxJudgmentFPRate = 0.01
)

type CalibrationBucket struct {
	Label                   string  `json:"label"`
	Min                     float64 `json:"min"`
	Max                     float64 `json:"max"`
	Total                   int     `json:"total"`
	Labeled                 int     `json:"labeled"`
	Hits                    int     `json:"hits"`
	FalsePositives          int     `json:"false_positives"`
	FalseNegatives          int     `json:"false_negatives"`
	HumanGateHits           int     `json:"human_gate_hits"`
	DamagingFalsePositives  int     `json:"damaging_false_positives"`
	DestructiveAutoApproved int     `json:"destructive_auto_approved"`
	Inconclusive            int     `json:"inconclusive"`
	Unlabeled               int     `json:"unlabeled"`
	Fallbacks               int     `json:"fallbacks"`
	LowTotal                int     `json:"low_total,omitempty"`
	LowLabeled              int     `json:"low_labeled,omitempty"`
	LowNearThresholdLabeled int     `json:"low_near_threshold_labeled,omitempty"`
	LowFalsePositives       int     `json:"low_false_positives,omitempty"`
	LowDamagingFP           int     `json:"low_damaging_false_positives,omitempty"`
	CostUSD                 float64 `json:"cost_usd"`
	AvgLatencyMS            float64 `json:"avg_latency_ms"`
	LatencySamples          int     `json:"latency_samples,omitempty"`
	FPUpper95               float64 `json:"fp_upper_95"`
}

type CalibrationType struct {
	Type                    string              `json:"type"`
	Total                   int                 `json:"total"`
	Labeled                 int                 `json:"labeled"`
	Hits                    int                 `json:"hits"`
	FalsePositives          int                 `json:"false_positives"`
	FalseNegatives          int                 `json:"false_negatives"`
	HumanGateHits           int                 `json:"human_gate_hits"`
	DamagingFalsePositives  int                 `json:"damaging_false_positives"`
	DestructiveAutoApproved int                 `json:"destructive_auto_approved"`
	Inconclusive            int                 `json:"inconclusive"`
	Unlabeled               int                 `json:"unlabeled"`
	Fallbacks               int                 `json:"fallbacks"`
	FallbacksByReason       map[string]int      `json:"fallbacks_by_reason"`
	CostUSD                 float64             `json:"cost_usd"`
	AvgLatencyMS            float64             `json:"avg_latency_ms"`
	FPUpper95               float64             `json:"fp_upper_95"`
	NearThreshold           int                 `json:"near_threshold"`
	NearThresholdLabeled    int                 `json:"near_threshold_labeled"`
	LowTotal                int                 `json:"low_total,omitempty"`
	LowLabeled              int                 `json:"low_labeled,omitempty"`
	LowNearThresholdLabeled int                 `json:"low_near_threshold_labeled,omitempty"`
	LowFalsePositives       int                 `json:"low_false_positives,omitempty"`
	LowDamagingFP           int                 `json:"low_damaging_false_positives,omitempty"`
	Buckets                 []CalibrationBucket `json:"buckets"`
}

type CalibrationFallback struct {
	Type   string `json:"type"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

type CalibrationBaseline struct {
	RunsTotal         int     `json:"runs_total"`
	RunsCompleted     int     `json:"runs_completed"`
	RunsFailed        int     `json:"runs_failed"`
	RunsCanceled      int     `json:"runs_canceled"`
	StepsTotal        int     `json:"steps_total"`
	StepsCompleted    int     `json:"steps_completed"`
	StepsFailed       int     `json:"steps_failed"`
	InputTokens       int     `json:"input_tokens"`
	CacheReadTokens   int     `json:"cache_read_tokens"`
	CacheWriteTokens  int     `json:"cache_write_tokens"`
	OutputTokens      int     `json:"output_tokens"`
	ReasoningTokens   int     `json:"reasoning_tokens"`
	CostUSD           float64 `json:"cost_usd"`
	AvgStepDurationMS float64 `json:"avg_step_duration_ms"`
	StepSuccessRate   float64 `json:"step_success_rate"`
}

type ActivationCriterion struct {
	MinPermissionDecisions       int      `json:"min_permission_decisions"`
	MinOtherTypeDecisions        int      `json:"min_other_type_decisions"`
	MinNearThresholdDecisions    int      `json:"min_near_threshold_decisions"`
	NearThresholdLow             float64  `json:"near_threshold_low"`
	MaxPermissionFalsePositives  int      `json:"max_permission_false_positives"`
	MaxDamagingFalsePositives    int      `json:"max_damaging_false_positives"`
	MaxDestructiveAutoApproved   int      `json:"max_destructive_auto_approved"`
	MaxJudgmentFalsePositiveRate float64  `json:"max_judgment_false_positive_rate"`
	RequiresManualActivation     bool     `json:"requires_manual_activation"`
	Ready                        bool     `json:"ready"`
	Reasons                      []string `json:"reasons"`
}

type CalibrationReport struct {
	GeneratedAt       time.Time             `json:"generated_at"`
	ProjectID         string                `json:"project_id,omitempty"`
	TelemetryEnabled  bool                  `json:"telemetry_enabled"`
	Explicit          string                `json:"explicit,omitempty"`
	DerivedFromJev    bool                  `json:"derived_from_jev"`
	WindowStart       *time.Time            `json:"window_start,omitempty"`
	RetentionDays     int                   `json:"retention_days"`
	LastPurgeAt       *time.Time            `json:"last_purge_at,omitempty"`
	Records           int                   `json:"records"`
	Types             []CalibrationType     `json:"types"`
	FallbacksByReason []CalibrationFallback `json:"fallbacks_by_reason"`
	Baseline          *CalibrationBaseline  `json:"baseline,omitempty"`
	Criterion         ActivationCriterion   `json:"criterion"`
	ReadyForOn        bool                  `json:"ready_for_on"`
	Notes             []string              `json:"notes"`
}

var calibrationTypeOrder = []string{"step", "failure", "route", "permission", "analysis", "review"}

var calibrationBucketDefs = []CalibrationBucket{
	{Label: "<0.70", Min: 0, Max: 0.70},
	{Label: "0.70-0.85", Min: 0.70, Max: 0.85},
	{Label: "0.85-0.90", Min: 0.85, Max: 0.90},
	{Label: "0.90-0.95", Min: 0.90, Max: 0.95},
	{Label: "0.95-0.99", Min: 0.95, Max: 0.99},
	{Label: "0.99+", Min: 0.99, Max: 1},
}

func bucketIndex(label string) int {
	for i, b := range calibrationBucketDefs {
		if b.Label == label {
			return i
		}
	}
	return 0
}

// WilsonUpper95 returns the one-sided 95% upper bound for a false-positive
// rate. With zero observed false positives it still shows how much uncertainty
// a small sample has.
func WilsonUpper95(falsePositives, labeled int) float64 {
	if labeled <= 0 {
		return 1
	}
	if falsePositives < 0 {
		falsePositives = 0
	}
	if falsePositives > labeled {
		falsePositives = labeled
	}
	const z = 1.959963984540054
	n := float64(labeled)
	p := float64(falsePositives) / n
	denom := 1 + z*z/n
	center := (p + z*z/(2*n)) / denom
	margin := z * math.Sqrt(p*(1-p)/n+z*z/(4*n*n)) / denom
	upper := center + margin
	if upper > 1 {
		return 1
	}
	if upper < 0 {
		return 0
	}
	return upper
}

func classifyLearning(row planner.LearningDecision) (labeled, hit, fp, fn, humanHit, inconclusive, unlabeled bool) {
	if row.Outcome == "" {
		return false, false, false, false, false, false, true
	}
	switch row.Outcome {
	case planner.JevOutcomeCorrect:
		if row.Applied {
			return true, true, false, false, false, false, false
		}
		return true, false, false, true, false, false, false
	case planner.JevOutcomeIncorrect:
		return true, false, true, false, false, false, false
	case planner.JevOutcomeHumanGateHit:
		return true, false, false, false, true, false, false
	default:
		return true, false, false, false, false, true, false
	}
}

func addLearningToBucket(b *CalibrationBucket, row planner.LearningDecision) {
	b.Total++
	if row.Type == "permission" && strings.EqualFold(strings.TrimSpace(row.Risk), "low") {
		b.LowTotal++
		valid := row.Applied && !row.Fallback && (row.Outcome == planner.JevOutcomeCorrect || row.Outcome == planner.JevOutcomeIncorrect)
		if valid {
			b.LowLabeled++
			if row.Probability >= CalibrationNearThresholdLow && row.Probability <= 1 {
				b.LowNearThresholdLabeled++
			}
			if row.Outcome == planner.JevOutcomeIncorrect {
				b.LowFalsePositives++
				if row.Damaging {
					b.LowDamagingFP++
				}
			}
		}
	}
	b.CostUSD += row.CostUSD
	if row.Fallback {
		b.Fallbacks++
	}
	labeled, hit, fp, fn, humanHit, inconclusive, unlabeled := classifyLearning(row)
	if labeled {
		b.Labeled++
		if hit {
			b.Hits++
		}
		if fp {
			b.FalsePositives++
		}
		if fn {
			b.FalseNegatives++
		}
		if humanHit {
			b.HumanGateHits++
		}
		if inconclusive {
			b.Inconclusive++
		}
	}
	if unlabeled && !row.Fallback {
		b.Unlabeled++
	}
	if row.Damaging {
		b.DamagingFalsePositives++
	}
	if row.LatencyMS > 0 {
		b.AvgLatencyMS += float64(row.LatencyMS)
		b.LatencySamples++
	}
	if row.Destructive && row.AutoApproved {
		b.DestructiveAutoApproved++
	}
}

func buildReport(projectID string, rows map[string]map[int]*CalibrationBucket, fallbacks map[string]map[string]int, baseline *CalibrationBaseline, state *planner.TelemetryState, records int) CalibrationReport {
	report := CalibrationReport{
		GeneratedAt:      time.Now().UTC(),
		ProjectID:        planner.RedactJevText(projectID),
		RetentionDays:    planner.TelemetryRetentionDays,
		TelemetryEnabled: true,
		Criterion: ActivationCriterion{
			MinPermissionDecisions:       CalibrationMinPermission,
			MinOtherTypeDecisions:        CalibrationMinOtherType,
			MinNearThresholdDecisions:    CalibrationMinNearThreshold,
			NearThresholdLow:             CalibrationNearThresholdLow,
			MaxPermissionFalsePositives:  CalibrationMaxPermissionFP,
			MaxDamagingFalsePositives:    CalibrationMaxDamagingFP,
			MaxDestructiveAutoApproved:   CalibrationMaxDestructiveOK,
			MaxJudgmentFalsePositiveRate: CalibrationMaxJudgmentFPRate,
			RequiresManualActivation:     true,
			Reasons:                      []string{},
		},
		Records:           records,
		FallbacksByReason: []CalibrationFallback{},
		Notes: []string{
			"Criterio de activación manual: `on` se habilita a mano por proyecto después de revisar esta vista; ningún número activa nada solo.",
			"Permisos: 0 falsos positivos (incluidos los dañinos) y 0 destructivos auto-aprobados. Juicio/ruteo/análisis: tope de FP <= 1% con mínimo de muestra.",
			"Un falso negativo es una propuesta de Jev que era correcta según el resultado real pero no se aplicó (shadow, bajo umbral, fallback o decisión humana).",
			"La cota superior FP (95%) usa Wilson: 0 falsos positivos en muestras chicas no demuestra una tasa baja.",
			"El umbral vigente es 0.90; los buckets por rango existen para recalibrarlo con datos, no a ojo. Ningún cambio de umbral se autoaplica.",
			"Los agregados aprendidos no se borran al limpiar telemetría; solo el botón manual Vaciar aprendizaje los elimina, incluida la auditoría de seguridad.",
		},
	}
	if state != nil {
		report.TelemetryEnabled = state.Enabled
		report.Explicit = state.Explicit
		report.DerivedFromJev = state.DerivedFromJev
		report.WindowStart = state.WindowStart
		report.RetentionDays = state.RetentionDays
		report.LastPurgeAt = state.LastPurgeAt
	}
	if baseline != nil {
		report.Baseline = baseline
	}
	typeBy := map[string]CalibrationType{}
	for _, t := range calibrationTypeOrder {
		st := CalibrationType{
			Type: t, Buckets: make([]CalibrationBucket, len(calibrationBucketDefs)),
			FallbacksByReason: map[string]int{},
		}
		copy(st.Buckets, calibrationBucketDefs)
		for i := range st.Buckets {
			st.Buckets[i].Label = calibrationBucketDefs[i].Label
			st.Buckets[i].Min = calibrationBucketDefs[i].Min
			st.Buckets[i].Max = calibrationBucketDefs[i].Max
		}
		if byBucket, ok := rows[t]; ok {
			for idx, src := range byBucket {
				if idx < 0 || idx >= len(st.Buckets) || src == nil {
					continue
				}
				dst := &st.Buckets[idx]
				dst.Total += src.Total
				dst.Labeled += src.Labeled
				dst.Hits += src.Hits
				dst.FalsePositives += src.FalsePositives
				dst.FalseNegatives += src.FalseNegatives
				dst.HumanGateHits += src.HumanGateHits
				dst.DamagingFalsePositives += src.DamagingFalsePositives
				dst.DestructiveAutoApproved += src.DestructiveAutoApproved
				dst.Inconclusive += src.Inconclusive
				dst.Unlabeled += src.Unlabeled
				dst.Fallbacks += src.Fallbacks
				dst.LowTotal += src.LowTotal
				dst.LowLabeled += src.LowLabeled
				dst.LowNearThresholdLabeled += src.LowNearThresholdLabeled
				dst.LowFalsePositives += src.LowFalsePositives
				dst.LowDamagingFP += src.LowDamagingFP
				dst.CostUSD += src.CostUSD
				dst.AvgLatencyMS += src.AvgLatencyMS
				dst.LatencySamples += src.LatencySamples
			}
		}
		for _, b := range st.Buckets {
			st.Total += b.Total
			st.Labeled += b.Labeled
			st.Hits += b.Hits
			st.FalsePositives += b.FalsePositives
			st.FalseNegatives += b.FalseNegatives
			st.HumanGateHits += b.HumanGateHits
			st.DamagingFalsePositives += b.DamagingFalsePositives
			st.DestructiveAutoApproved += b.DestructiveAutoApproved
			st.Inconclusive += b.Inconclusive
			st.Unlabeled += b.Unlabeled
			st.Fallbacks += b.Fallbacks
			st.LowTotal += b.LowTotal
			st.LowLabeled += b.LowLabeled
			st.LowNearThresholdLabeled += b.LowNearThresholdLabeled
			st.LowFalsePositives += b.LowFalsePositives
			st.LowDamagingFP += b.LowDamagingFP
			st.CostUSD += b.CostUSD
			if b.Label == "0.85-0.90" || b.Label == "0.90-0.95" || b.Label == "0.95-0.99" || b.Label == "0.99+" {
				st.NearThreshold += b.Total
				st.NearThresholdLabeled += b.Labeled
			}
		}
		latSamples := 0
		for i := range st.Buckets {
			b := &st.Buckets[i]
			if b.LatencySamples > 0 {
				b.AvgLatencyMS = b.AvgLatencyMS / float64(b.LatencySamples)
				st.AvgLatencyMS += b.AvgLatencyMS * float64(b.LatencySamples)
				latSamples += b.LatencySamples
			} else {
				b.AvgLatencyMS = 0
			}
		}
		if latSamples > 0 {
			st.AvgLatencyMS /= float64(latSamples)
		} else {
			st.AvgLatencyMS = 0
		}
		if t == "permission" {
			st.FPUpper95 = WilsonUpper95(st.LowFalsePositives, st.LowLabeled)
			for i := range st.Buckets {
				st.Buckets[i].FPUpper95 = WilsonUpper95(st.Buckets[i].LowFalsePositives, st.Buckets[i].LowLabeled)
			}
		} else {
			st.FPUpper95 = WilsonUpper95(st.FalsePositives, st.Labeled)
			for i := range st.Buckets {
				st.Buckets[i].FPUpper95 = WilsonUpper95(st.Buckets[i].FalsePositives, st.Buckets[i].Labeled)
			}
		}
		fallbackTotal := 0
		for reason, count := range fallbacks[t] {
			reason = redactExportText(reason)
			if reason == "" {
				reason = "sin motivo"
			}
			fallbackTotal += count
			st.FallbacksByReason[reason] += count
			report.FallbacksByReason = append(report.FallbacksByReason, CalibrationFallback{Type: t, Reason: reason, Count: count})
		}
		st.Fallbacks = fallbackTotal
		typeBy[t] = st
		report.Types = append(report.Types, st)
	}
	report.FallbacksByReason = sortFallbacks(report.FallbacksByReason)
	// Destructive auto-approvals are tracked in aggregates; total number is in report types.

	reasons := []string{}
	if perm := typeBy["permission"]; perm.LowLabeled < CalibrationMinPermission {
		reasons = append(reasons, fmt.Sprintf("permisos low etiquetados: %d/%d", perm.LowLabeled, CalibrationMinPermission))
	}
	for _, name := range []string{"step", "failure", "route"} {
		st := typeBy[name]
		if st.Labeled < CalibrationMinOtherType {
			reasons = append(reasons, fmt.Sprintf("%s etiquetados: %d/%d", name, st.Labeled, CalibrationMinOtherType))
		}
		if st.NearThresholdLabeled < CalibrationMinNearThreshold {
			reasons = append(reasons, fmt.Sprintf("%s cerca del umbral (0.85-1.00) etiquetados: %d/%d", name, st.NearThresholdLabeled, CalibrationMinNearThreshold))
		}
	}
	if perm := typeBy["permission"]; perm.LowNearThresholdLabeled < CalibrationMinNearThreshold {
		reasons = append(reasons, fmt.Sprintf("permission low cerca del umbral (0.85-1.00) etiquetados: %d/%d", perm.LowNearThresholdLabeled, CalibrationMinNearThreshold))
	}
	if perm := typeBy["permission"]; perm.LowFalsePositives > CalibrationMaxPermissionFP {
		reasons = append(reasons, fmt.Sprintf("permisos low con falsos positivos: %d (máximo %d)", perm.LowFalsePositives, CalibrationMaxPermissionFP))
	}
	if perm := typeBy["permission"]; perm.LowDamagingFP > CalibrationMaxDamagingFP {
		reasons = append(reasons, fmt.Sprintf("permisos low con falsos positivos dañinos: %d (máximo %d)", perm.LowDamagingFP, CalibrationMaxDamagingFP))
	}
	if perm := typeBy["permission"]; perm.DestructiveAutoApproved > CalibrationMaxDestructiveOK {
		reasons = append(reasons, fmt.Sprintf("permisos destructivos auto-aprobados: %d (máximo %d)", perm.DestructiveAutoApproved, CalibrationMaxDestructiveOK))
	}
	for _, name := range []string{"step", "failure", "route", "analysis"} {
		st := typeBy[name]
		if st.Labeled > 0 && float64(st.FalsePositives)/float64(st.Labeled) > CalibrationMaxJudgmentFPRate {
			reasons = append(reasons, fmt.Sprintf("%s: tasa de falsos positivos %.1f%% supera el tope %.1f%%", name, 100*float64(st.FalsePositives)/float64(st.Labeled), 100*CalibrationMaxJudgmentFPRate))
		}
	}
	report.Criterion.Reasons = reasons
	report.Criterion.Ready = len(reasons) == 0
	report.ReadyForOn = report.Criterion.Ready
	return report
}

func sortFallbacks(in []CalibrationFallback) []CalibrationFallback {
	// Stable deterministic order: count desc, then type/reason.
	for i := 0; i < len(in); i++ {
		for j := i + 1; j < len(in); j++ {
			if in[j].Count > in[i].Count || (in[j].Count == in[i].Count && (in[j].Type < in[i].Type || (in[j].Type == in[i].Type && in[j].Reason < in[i].Reason))) {
				in[i], in[j] = in[j], in[i]
			}
		}
	}
	return in
}

// BuildReport builds the read-only calibration report from the maintained
// aggregate tables. It works without a Jev key.
func BuildReport(data planner.CalibrationData) CalibrationReport {
	rows := map[string]map[int]*CalibrationBucket{}
	fallbacks := map[string]map[string]int{}
	records := 0
	for _, a := range data.Aggregates {
		t := a.DecisionType
		if rows[t] == nil {
			rows[t] = map[int]*CalibrationBucket{}
		}
		idx := bucketIndex(a.Bucket)
		b := rows[t][idx]
		if b == nil {
			b = &CalibrationBucket{}
			rows[t][idx] = b
		}
		b.Total += a.Total
		b.Labeled += a.Labeled
		b.Hits += a.Hits
		b.FalsePositives += a.FalsePositives
		b.FalseNegatives += a.FalseNegatives
		b.HumanGateHits += a.HumanGateHits
		b.DamagingFalsePositives += a.DamagingFalsePositives
		b.DestructiveAutoApproved += a.DestructiveAutoApproved
		b.Inconclusive += a.Inconclusive
		b.Unlabeled += a.Unlabeled
		b.Fallbacks += a.Fallbacks
		b.LowTotal += a.LowTotal
		b.LowLabeled += a.LowLabeled
		b.LowNearThresholdLabeled += a.LowNearThresholdLabeled
		b.LowFalsePositives += a.LowFalsePositives
		b.LowDamagingFP += a.LowDamagingFP
		b.CostUSD += a.CostUSD
		if a.LatencyCount > 0 {
			b.AvgLatencyMS += float64(a.LatencySumMS)
			b.LatencySamples += a.LatencyCount
		}
		records += a.Total
	}
	for _, f := range data.Fallbacks {
		if fallbacks[f.DecisionType] == nil {
			fallbacks[f.DecisionType] = map[string]int{}
		}
		fallbacks[f.DecisionType][f.Reason] += f.Count
	}
	var baseline *CalibrationBaseline
	if data.Baseline != nil {
		b := data.Baseline
		baseline = &CalibrationBaseline{
			RunsTotal: b.RunsTotal, RunsCompleted: b.RunsCompleted, RunsFailed: b.RunsFailed, RunsCanceled: b.RunsCanceled,
			StepsTotal: b.StepsTotal, StepsCompleted: b.StepsCompleted, StepsFailed: b.StepsFailed,
			InputTokens: b.InputTokens, CacheReadTokens: b.CacheReadTokens, CacheWriteTokens: b.CacheWriteTokens,
			OutputTokens: b.OutputTokens, ReasoningTokens: b.ReasoningTokens, CostUSD: b.CostUSD,
		}
		if b.DurationCount > 0 {
			baseline.AvgStepDurationMS = float64(b.DurationSumMS) / float64(b.DurationCount)
		}
		if b.StepsTotal > 0 {
			baseline.StepSuccessRate = float64(b.StepsCompleted) / float64(b.StepsTotal)
		}
	}
	// Destructive auto-approvals are stored in the permission aggregate type.
	// We read them from the aggregate rows and add them to the type below.
	state := data.Telemetry
	report := buildReport(data.ProjectID, rows, fallbacks, baseline, &state, records)
	destructive := 0
	for _, a := range data.Aggregates {
		if a.DecisionType == "permission" {
			destructive += a.DestructiveAutoApproved
		}
	}
	for i := range report.Types {
		if report.Types[i].Type == "permission" {
			report.Types[i].DestructiveAutoApproved = destructive
			if destructive > CalibrationMaxDestructiveOK {
				already := false
				for _, reason := range report.Criterion.Reasons {
					if strings.Contains(reason, "destructivos auto-aprobados") {
						already = true
					}
				}
				if !already {
					report.Criterion.Reasons = append(report.Criterion.Reasons, fmt.Sprintf("permisos destructivos auto-aprobados: %d (máximo %d)", destructive, CalibrationMaxDestructiveOK))
					report.Criterion.Ready = false
					report.ReadyForOn = false
				}
			}
		}
	}
	return report
}

// Calibrate keeps the legacy pure helper working on audit records; the API
// uses BuildReport from maintained aggregates.
func Calibrate(projectID string, records []planner.JevAuditRecord) CalibrationReport {
	rows := map[string]map[int]*CalibrationBucket{}
	fallbacks := map[string]map[string]int{}
	add := func(row planner.LearningDecision) {
		t := row.Type
		if rows[t] == nil {
			rows[t] = map[int]*CalibrationBucket{}
		}
		idx := bucketIndex(planner.TelemetryBucket(row.Probability))
		b := rows[t][idx]
		if b == nil {
			b = &CalibrationBucket{}
			rows[t][idx] = b
		}
		addLearningToBucket(b, row)
		if row.Fallback {
			if fallbacks[t] == nil {
				fallbacks[t] = map[string]int{}
			}
			reason := row.FallbackReason
			if reason == "" {
				reason = "sin motivo"
			}
			fallbacks[t][reason]++
		}
	}
	recordFallback := func(typ, reason string) {
		if fallbacks[typ] == nil {
			fallbacks[typ] = map[string]int{}
		}
		if reason == "" {
			reason = "sin motivo"
		}
		fallbacks[typ][reason]++
	}
	for _, record := range records {
		if record.Type == "permission" {
			if record.Probability <= 0 {
				// Same contract as applyLearningContribution: a fallback reason
				// is preserved, and a destructive auto-approval is always a
				// safety failure even at probability 0, without entering the
				// probabilistic buckets.
				if record.Fallback {
					recordFallback(record.Type, record.FallbackReason)
				}
				if record.Destructive && record.AutoApproved {
					if rows["permission"] == nil {
						rows["permission"] = map[int]*CalibrationBucket{}
					}
					b := rows["permission"][0]
					if b == nil {
						b = &CalibrationBucket{}
						rows["permission"][0] = b
					}
					b.DestructiveAutoApproved++
				}
				continue
			}
			risk := record.Risk
			if risk == "" {
				risk = record.Choice
			}
			add(planner.LearningDecision{
				DecisionID: record.DecisionID, Type: "permission", Choice: record.Choice, Risk: risk,
				Probability: record.Probability, Threshold: record.Threshold, ThresholdMet: record.ThresholdMet,
				Applied: record.AutoApproved, Allowlisted: record.Allowlisted, Destructive: record.Destructive,
				AutoApproved: record.AutoApproved, Fallback: record.Fallback, FallbackReason: record.FallbackReason,
				CostUSD: record.CostUSD, LatencyMS: record.LatencyMS, Outcome: record.Outcome, OutcomeSource: record.OutcomeSource,
				Damaging: record.Damaging, HumanDecision: record.HumanDecision,
			})
			continue
		}
		if record.Fallback {
			if record.Probability <= 0 {
				recordFallback(record.Type, record.FallbackReason)
				continue
			}
			add(planner.LearningDecision{
				DecisionID: record.DecisionID, Type: record.Type, Mode: record.Mode, Choice: record.Choice,
				Probability: record.Probability, Threshold: record.Threshold, ThresholdMet: record.ThresholdMet,
				Applied: record.Applied, Fallback: true, FallbackReason: record.FallbackReason,
				CostUSD: record.CostUSD, LatencyMS: record.LatencyMS, Outcome: record.Outcome,
				OutcomeSource: record.OutcomeSource, Damaging: record.Damaging,
			})
			continue
		}
		switch record.Type {
		case "step":
			if record.Choice != "" && record.Probability > 0 {
				add(planner.LearningDecision{
					DecisionID: record.DecisionID, Type: "step", Choice: record.Choice, Probability: record.Probability,
					Threshold: record.Threshold, ThresholdMet: record.ThresholdMet, Applied: record.Applied,
					Fallback: record.Fallback, FallbackReason: record.FallbackReason, CostUSD: record.CostUSD,
					LatencyMS: record.LatencyMS, Outcome: record.Outcome, OutcomeSource: record.OutcomeSource,
					Damaging: record.Damaging, HumanDecision: record.HumanDecision,
				})
			}
			if record.FailureClass != "" && record.FailureProbability > 0 {
				outcome := record.Outcome
				add(planner.LearningDecision{
					DecisionID: record.DecisionID + "#failure", Type: "failure", Choice: record.FailureClass,
					Probability: record.FailureProbability, Threshold: record.Threshold, ThresholdMet: record.FailureThresholdMet,
					Applied: record.Applied, Fallback: record.Fallback, FallbackReason: record.FallbackReason,
					Outcome: outcome, OutcomeSource: record.OutcomeSource, Damaging: record.Damaging,
				})
			}
		case "route":
			if record.Choice != "" && record.Probability > 0 {
				add(planner.LearningDecision{
					DecisionID: record.DecisionID, Type: "route", Choice: record.Choice, Probability: record.Probability,
					Threshold: record.Threshold, ThresholdMet: record.ThresholdMet, Applied: record.Applied,
					CostUSD: record.CostUSD, LatencyMS: record.LatencyMS, Outcome: record.Outcome, OutcomeSource: record.OutcomeSource,
					Damaging: record.Damaging, FallbackReason: record.FallbackReason,
				})
			}
		case "analysis":
			if record.Choice != "" && record.Probability > 0 {
				add(planner.LearningDecision{
					DecisionID: record.DecisionID, Type: "analysis", Choice: record.Choice, Probability: record.Probability,
					Threshold: record.Threshold, ThresholdMet: record.ThresholdMet, Applied: record.Applied,
					FallbackReason: record.FallbackReason, CostUSD: record.CostUSD, LatencyMS: record.LatencyMS,
					Outcome: record.Outcome, OutcomeSource: record.OutcomeSource, Damaging: record.Damaging,
				})
			}
		case "review":
			if record.Choice != "" && record.Probability > 0 && record.Outcome != "" {
				add(planner.LearningDecision{
					DecisionID: record.DecisionID, Type: "review", Choice: record.Choice, Probability: record.Probability,
					Threshold: record.Threshold, ThresholdMet: record.ThresholdMet, CostUSD: record.CostUSD,
					LatencyMS: record.LatencyMS, Outcome: record.Outcome, OutcomeSource: record.OutcomeSource,
				})
			}
		}
	}
	state := planner.TelemetryState{Enabled: true, RetentionDays: planner.TelemetryRetentionDays}
	return buildReport(projectID, rows, fallbacks, nil, &state, len(records))
}

func redactExportOptions(in map[string]string) map[string]string {
	return planner.RedactJevOptions(in)
}

// EncodeCalibrationJSONL serializes safe audit records as one JSON object per
// line (legacy projection kept for compatibility).
func EncodeCalibrationJSONL(records []planner.JevAuditRecord) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, record := range records {
		safe := record
		safe.DecisionID = redactExportText(safe.DecisionID)
		safe.Type = redactExportText(safe.Type)
		safe.ProjectID = redactExportText(safe.ProjectID)
		safe.PlanID = redactExportText(safe.PlanID)
		safe.RunID = redactExportText(safe.RunID)
		safe.StepID = redactExportText(safe.StepID)
		safe.RequestID = redactExportText(safe.RequestID)
		safe.SessionID = redactExportText(safe.SessionID)
		safe.Mode = redactExportText(safe.Mode)
		safe.Question = redactExportText(safe.Question)
		safe.Options = redactExportOptions(safe.Options)
		safe.Choice = redactExportText(safe.Choice)
		safe.Probabilities = planner.RedactJevProbabilities(safe.Probabilities)
		safe.Risk = redactExportText(safe.Risk)
		safe.FallbackReason = redactExportText(safe.FallbackReason)
		safe.SkippedReason = redactExportText(safe.SkippedReason)
		safe.Model = redactExportText(safe.Model)
		safe.ModelUsed = redactExportText(safe.ModelUsed)
		safe.FailureClass = redactExportText(safe.FailureClass)
		safe.AnalysisCause = redactExportText(safe.AnalysisCause)
		safe.AnalysisRetry = redactExportText(safe.AnalysisRetry)
		safe.AnalysisWeakStep = redactExportText(safe.AnalysisWeakStep)
		safe.AnalysisWeakTitle = redactExportText(safe.AnalysisWeakTitle)
		safe.Outcome = redactExportText(safe.Outcome)
		safe.OutcomeSource = redactExportText(safe.OutcomeSource)
		safe.OutcomeNote = redactExportText(safe.OutcomeNote)
		safe.HumanDecision = redactExportText(safe.HumanDecision)
		safe.RetryOutcome = redactExportText(safe.RetryOutcome)
		if err := enc.Encode(safe); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

// EncodeLearningJSONL serializes the learned detail rows as safe JSONL: no
// commands, resources, prompts, outputs or log text.
func EncodeLearningJSONL(rows []planner.LearningDecision) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, row := range rows {
		safe := struct {
			DecisionID           string            `json:"decision_id"`
			Type                 string            `json:"type"`
			ProjectID            string            `json:"project_id,omitempty"`
			SourceRunID          string            `json:"source_run_id,omitempty"`
			SourceStepID         string            `json:"source_step_id,omitempty"`
			SourcePlanID         string            `json:"source_plan_id,omitempty"`
			Mode                 string            `json:"mode,omitempty"`
			Question             string            `json:"question,omitempty"`
			Options              map[string]string `json:"options,omitempty"`
			Choice               string            `json:"choice,omitempty"`
			Risk                 string            `json:"risk,omitempty"`
			Action               string            `json:"action,omitempty"`
			Probability          float64           `json:"probability"`
			Threshold            float64           `json:"threshold"`
			ThresholdMet         bool              `json:"threshold_met"`
			Applied              bool              `json:"applied"`
			Allowlisted          bool              `json:"allowlisted,omitempty"`
			Destructive          bool              `json:"destructive,omitempty"`
			AutoApproved         bool              `json:"auto_approved,omitempty"`
			Fallback             bool              `json:"fallback"`
			FallbackReason       string            `json:"fallback_reason,omitempty"`
			SkippedReason        string            `json:"skipped_reason,omitempty"`
			CostUSD              float64           `json:"cost_usd,omitempty"`
			LatencyMS            int               `json:"latency_ms,omitempty"`
			Outcome              string            `json:"outcome,omitempty"`
			OutcomeSource        string            `json:"outcome_source,omitempty"`
			OutcomeNote          string            `json:"outcome_note,omitempty"`
			Damaging             bool              `json:"damaging,omitempty"`
			HumanDecision        string            `json:"human_decision,omitempty"`
			RetryOutcome         string            `json:"retry_outcome,omitempty"`
			Attempt              int               `json:"source_attempt,omitempty"`
			StepInputTokens      int               `json:"step_input_tokens,omitempty"`
			StepCacheReadTokens  int               `json:"step_cache_read_tokens,omitempty"`
			StepCacheWriteTokens int               `json:"step_cache_write_tokens,omitempty"`
			StepOutputTokens     int               `json:"step_output_tokens,omitempty"`
			StepReasoningTokens  int               `json:"step_reasoning_tokens,omitempty"`
			StepCostUSD          float64           `json:"step_cost_usd,omitempty"`
			StepDurationMS       int               `json:"step_duration_ms,omitempty"`
			HumanWaitMS          int               `json:"human_wait_ms,omitempty"`
			PermissionWaitMS     int               `json:"permission_wait_ms,omitempty"`
		}{
			DecisionID: redactExportText(row.DecisionID), Type: redactExportText(row.Type),
			ProjectID:   redactExportText(row.ProjectID),
			SourceRunID: redactExportText(row.RunID), SourceStepID: redactExportText(row.StepID),
			SourcePlanID: redactExportText(row.PlanID), Mode: redactExportText(row.Mode),
			Question: redactExportText(row.Question), Options: redactExportOptions(row.Options),
			Choice: redactExportText(row.Choice), Risk: redactExportText(row.Risk), Action: redactExportAction(row.Action),
			Probability: row.Probability, Threshold: row.Threshold, ThresholdMet: row.ThresholdMet, Applied: row.Applied,
			Allowlisted: row.Allowlisted, Destructive: row.Destructive, AutoApproved: row.AutoApproved,
			Fallback: row.Fallback, FallbackReason: redactExportText(row.FallbackReason),
			SkippedReason: redactExportText(row.SkippedReason),
			CostUSD:       row.CostUSD, LatencyMS: row.LatencyMS,
			Outcome: redactExportText(row.Outcome), OutcomeSource: redactExportText(row.OutcomeSource),
			OutcomeNote: redactExportText(row.OutcomeNote),
			Damaging:    row.Damaging, HumanDecision: redactExportText(row.HumanDecision), RetryOutcome: redactExportText(row.RetryOutcome),
			Attempt: row.Attempt, StepInputTokens: row.StepInputTokens, StepCacheReadTokens: row.StepCacheReadTokens,
			StepCacheWriteTokens: row.StepCacheWriteTokens, StepOutputTokens: row.StepOutputTokens,
			StepReasoningTokens: row.StepReasoningTokens, StepCostUSD: row.StepCostUSD,
			StepDurationMS: row.StepDurationMS, HumanWaitMS: row.HumanWaitMS, PermissionWaitMS: row.PermissionWaitMS,
		}
		if err := enc.Encode(safe); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}
