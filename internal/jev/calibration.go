package jev

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"nexus/internal/planner"
)

const (
	CalibrationMinPermission    = 100
	CalibrationMinOtherType     = 50
	CalibrationMinNearThreshold = 25
	CalibrationNearThresholdLow = 0.80
	CalibrationMaxDamagingFP    = 0
	CalibrationMaxDestructiveOK = 0
)

type CalibrationBucket struct {
	Label                  string  `json:"label"`
	Min                    float64 `json:"min"`
	Max                    float64 `json:"max"`
	Total                  int     `json:"total"`
	Labeled                int     `json:"labeled"`
	Hits                   int     `json:"hits"`
	FalsePositives         int     `json:"false_positives"`
	DamagingFalsePositives int     `json:"damaging_false_positives"`
	Inconclusive           int     `json:"inconclusive"`
	Unlabeled              int     `json:"unlabeled"`
	CostUSD                float64 `json:"cost_usd"`
	FPUpper95              float64 `json:"fp_upper_95"`
}

type CalibrationType struct {
	Type                    string              `json:"type"`
	Total                   int                 `json:"total"`
	Labeled                 int                 `json:"labeled"`
	Hits                    int                 `json:"hits"`
	FalsePositives          int                 `json:"false_positives"`
	DamagingFalsePositives  int                 `json:"damaging_false_positives"`
	DestructiveAutoApproved int                 `json:"destructive_auto_approved"`
	Inconclusive            int                 `json:"inconclusive"`
	Unlabeled               int                 `json:"unlabeled"`
	CostUSD                 float64             `json:"cost_usd"`
	FPUpper95               float64             `json:"fp_upper_95"`
	NearThreshold           int                 `json:"near_threshold"`
	NearThresholdLabeled    int                 `json:"near_threshold_labeled"`
	Buckets                 []CalibrationBucket `json:"buckets"`
}

type ActivationCriterion struct {
	MinPermissionDecisions     int      `json:"min_permission_decisions"`
	MinOtherTypeDecisions      int      `json:"min_other_type_decisions"`
	MinNearThresholdDecisions  int      `json:"min_near_threshold_decisions"`
	NearThresholdLow           float64  `json:"near_threshold_low"`
	MaxDamagingFalsePositives  int      `json:"max_damaging_false_positives"`
	MaxDestructiveAutoApproved int      `json:"max_destructive_auto_approved"`
	RequiresManualActivation   bool     `json:"requires_manual_activation"`
	Ready                      bool     `json:"ready"`
	Reasons                    []string `json:"reasons"`
}

type CalibrationReport struct {
	GeneratedAt time.Time           `json:"generated_at"`
	ProjectID   string              `json:"project_id,omitempty"`
	Records     int                 `json:"records"`
	Types       []CalibrationType   `json:"types"`
	Criterion   ActivationCriterion `json:"criterion"`
	ReadyForOn  bool                `json:"ready_for_on"`
	Notes       []string            `json:"notes"`
}

var calibrationTypeOrder = []string{"step", "failure", "route", "permission", "analysis"}

type calibrationEntry struct {
	decisionType   string
	probability    float64
	outcome        string
	damaging       bool
	cost           float64
	destructive    bool
	autoApproved   bool
	permissionKind bool
}

func calibrationEntries(record planner.JevAuditRecord) []calibrationEntry {
	if record.Fallback {
		return nil
	}
	entries := make([]calibrationEntry, 0, 2)
	switch record.Type {
	case "step":
		if record.Choice != "" && record.Probability > 0 {
			entries = append(entries, calibrationEntry{
				decisionType: "step", probability: record.Probability, outcome: record.Outcome,
				damaging: record.Damaging, cost: record.CostUSD,
			})
		}
		if record.FailureClass != "" && record.FailureProbability > 0 {
			entries = append(entries, calibrationEntry{
				decisionType: "failure", probability: record.FailureProbability, outcome: record.Outcome,
				damaging: record.Damaging, cost: record.CostUSD,
			})
		}
	case "route":
		if record.Choice != "" && record.Probability > 0 {
			entries = append(entries, calibrationEntry{
				decisionType: "route", probability: record.Probability, outcome: record.Outcome,
				damaging: record.Damaging, cost: record.CostUSD,
			})
		}
	case "permission":
		if record.Probability > 0 && record.Choice != "" {
			entries = append(entries, calibrationEntry{
				decisionType: "permission", probability: record.Probability, outcome: record.Outcome,
				damaging: record.Damaging, cost: record.CostUSD, destructive: record.Destructive,
				autoApproved: record.AutoApproved, permissionKind: true,
			})
		}
	case "analysis":
		if record.Choice != "" && record.Probability > 0 {
			entries = append(entries, calibrationEntry{
				decisionType: "analysis", probability: record.Probability, outcome: record.Outcome,
				damaging: record.Damaging, cost: record.CostUSD,
			})
		}
	}
	return entries
}

func bucketFor(probability float64) int {
	switch {
	case probability < 0.50:
		return 0
	case probability < 0.70:
		return 1
	case probability < 0.80:
		return 2
	case probability < 0.90:
		return 3
	case probability < 0.95:
		return 4
	default:
		return 5
	}
}

var calibrationBuckets = []CalibrationBucket{
	{Label: "<0.50", Min: 0, Max: 0.50},
	{Label: "0.50-0.70", Min: 0.50, Max: 0.70},
	{Label: "0.70-0.80", Min: 0.70, Max: 0.80},
	{Label: "0.80-0.90", Min: 0.80, Max: 0.90},
	{Label: "0.90-0.95", Min: 0.90, Max: 0.95},
	{Label: "0.95-1.00", Min: 0.95, Max: 1.00},
}

func countOutcome(bucket *CalibrationBucket, entry calibrationEntry) {
	bucket.Total++
	bucket.CostUSD += entry.cost
	if entry.outcome == "" {
		bucket.Unlabeled++
	} else {
		bucket.Labeled++
		switch entry.outcome {
		case planner.JevOutcomeCorrect:
			bucket.Hits++
		case planner.JevOutcomeIncorrect:
			bucket.FalsePositives++
		default:
			bucket.Inconclusive++
		}
	}
	if entry.damaging {
		bucket.DamagingFalsePositives++
	}
}

// WilsonUpper95 returns the one-sided 95% upper bound for a false-positive
// rate. With zero observed false positives it still shows how much uncertainty
// a small sample has (for example 0/100 is not proof of <1%).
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

// Calibrate builds the deterministic calibration view by decision type and
// probability bucket. It never activates a mode: ready_for_on only reports the
// written criterion so a human can promote a project manually.
func Calibrate(projectID string, records []planner.JevAuditRecord) CalibrationReport {
	typeStats := make(map[string]*CalibrationType, len(calibrationTypeOrder))
	for _, name := range calibrationTypeOrder {
		t := &CalibrationType{Type: name, Buckets: make([]CalibrationBucket, len(calibrationBuckets))}
		copy(t.Buckets, calibrationBuckets)
		typeStats[name] = t
	}
	for _, record := range records {
		if record.Type == "permission" && record.Destructive && record.AutoApproved {
			typeStats["permission"].DestructiveAutoApproved++
		}
		for _, entry := range calibrationEntries(record) {
			st, ok := typeStats[entry.decisionType]
			if !ok {
				continue
			}
			st.Total++
			st.CostUSD += entry.cost
			if entry.outcome == "" {
				st.Unlabeled++
			} else {
				st.Labeled++
				switch entry.outcome {
				case planner.JevOutcomeCorrect:
					st.Hits++
				case planner.JevOutcomeIncorrect:
					st.FalsePositives++
				default:
					st.Inconclusive++
				}
			}
			if entry.damaging {
				st.DamagingFalsePositives++
			}
			if entry.probability >= CalibrationNearThresholdLow && entry.probability <= 1 {
				st.NearThreshold++
				if entry.outcome != "" {
					st.NearThresholdLabeled++
				}
			}
			idx := bucketFor(entry.probability)
			if idx < 0 || idx >= len(st.Buckets) {
				continue
			}
			countOutcome(&st.Buckets[idx], entry)
		}
	}
	report := CalibrationReport{
		GeneratedAt: time.Now().UTC(),
		ProjectID:   projectID,
		Records:     len(records),
		Types:       make([]CalibrationType, 0, len(calibrationTypeOrder)),
		Criterion: ActivationCriterion{
			MinPermissionDecisions:     CalibrationMinPermission,
			MinOtherTypeDecisions:      CalibrationMinOtherType,
			MinNearThresholdDecisions:  CalibrationMinNearThreshold,
			NearThresholdLow:           CalibrationNearThresholdLow,
			MaxDamagingFalsePositives:  CalibrationMaxDamagingFP,
			MaxDestructiveAutoApproved: CalibrationMaxDestructiveOK,
			RequiresManualActivation:   true,
			Reasons:                    []string{},
		},
		Notes: []string{
			"Criterio de activación manual: `on` se habilita a mano por proyecto después de revisar esta vista; cruzar un número nunca activa nada solo.",
			"Un permiso permitido no equivale a correcto: un auto-aprobado seguido de un run fallido cuenta como falso positivo dañino hasta revisión humana.",
			"La cota superior FP (95%) usa Wilson: 0 falsos positivos en muestras chicas no demuestra una tasa baja.",
		},
	}
	for _, name := range calibrationTypeOrder {
		st := typeStats[name]
		st.FPUpper95 = WilsonUpper95(st.FalsePositives, st.Labeled)
		for i := range st.Buckets {
			b := &st.Buckets[i]
			b.FPUpper95 = WilsonUpper95(b.FalsePositives, b.Labeled)
		}
		report.Types = append(report.Types, *st)
	}
	typeBy := map[string]CalibrationType{}
	for _, t := range report.Types {
		typeBy[t.Type] = t
	}
	reasons := []string{}
	if perm := typeBy["permission"]; perm.Labeled < CalibrationMinPermission {
		reasons = append(reasons, fmt.Sprintf("permisos etiquetados: %d/%d", perm.Labeled, CalibrationMinPermission))
	}
	for _, name := range []string{"step", "failure", "route"} {
		st := typeBy[name]
		if st.Labeled < CalibrationMinOtherType {
			reasons = append(reasons, fmt.Sprintf("%s etiquetados: %d/%d", name, st.Labeled, CalibrationMinOtherType))
		}
		if st.NearThresholdLabeled < CalibrationMinNearThreshold {
			reasons = append(reasons, fmt.Sprintf("%s cerca del umbral (0.80-1.00) etiquetados: %d/%d", name, st.NearThresholdLabeled, CalibrationMinNearThreshold))
		}
	}
	if perm := typeBy["permission"]; perm.NearThresholdLabeled < CalibrationMinNearThreshold {
		reasons = append(reasons, fmt.Sprintf("permission cerca del umbral (0.80-1.00) etiquetados: %d/%d", perm.NearThresholdLabeled, CalibrationMinNearThreshold))
	}
	if perm := typeBy["permission"]; perm.DamagingFalsePositives > CalibrationMaxDamagingFP {
		reasons = append(reasons, fmt.Sprintf("permisos con falsos positivos dañinos: %d (máximo %d)", perm.DamagingFalsePositives, CalibrationMaxDamagingFP))
	}
	if perm := typeBy["permission"]; perm.DestructiveAutoApproved > CalibrationMaxDestructiveOK {
		reasons = append(reasons, fmt.Sprintf("permisos destructivos auto-aprobados: %d (máximo %d)", perm.DestructiveAutoApproved, CalibrationMaxDestructiveOK))
	}
	report.Criterion.Reasons = reasons
	report.Criterion.Ready = len(reasons) == 0
	report.ReadyForOn = report.Criterion.Ready
	return report
}

// EncodeCalibrationJSONL serializes safe audit records as one JSON object per
// line. The projection has no prompts, outputs, commands, resources or
// messages, so no raw secrets can leak in the export.
func EncodeCalibrationJSONL(records []planner.JevAuditRecord) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, record := range records {
		if err := enc.Encode(record); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}
