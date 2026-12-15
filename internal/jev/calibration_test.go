package jev

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"nexus/internal/planner"
)

func TestCalibrationBucketsWilsonAndActivationCriterion(t *testing.T) {
	records := make([]planner.JevAuditRecord, 0, 200)
	for i := 0; i < 100; i++ {
		records = append(records, planner.JevAuditRecord{
			DecisionID: fmt.Sprintf("perm-%d", i), Type: "permission", Choice: "low", Probability: 0.95,
			Threshold: 0.90, ThresholdMet: true, AutoApproved: true, Allowlisted: true,
			Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceRunResult, CostUSD: 0.001,
		})
	}
	for i := 0; i < 50; i++ {
		records = append(records,
			planner.JevAuditRecord{
				DecisionID: fmt.Sprintf("step-%d", i), Type: "step", Choice: "continue", Probability: 0.93,
				Threshold: 0.90, ThresholdMet: true, Applied: true,
				Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceRunResult, CostUSD: 0.0002,
				FailureClass: "transient", FailureProbability: 0.91, FailureThresholdMet: true,
			},
			planner.JevAuditRecord{
				DecisionID: fmt.Sprintf("route-%d", i), Type: "route", Choice: "economic", Probability: 0.92,
				Threshold: 0.90, ThresholdMet: true, Applied: true,
				Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceRunResult, CostUSD: 0.0003,
			},
		)
	}
	// One below-threshold bucket entry and one unlabeled fallback to exercise buckets.
	records = append(records, planner.JevAuditRecord{
		DecisionID: "step-low", Type: "step", Choice: "continue", Probability: 0.40,
		Outcome: planner.JevOutcomeIncorrect, OutcomeSource: planner.JevOutcomeSourcePostHoc,
	})
	report := Calibrate("p1", records)
	if !report.ReadyForOn || !report.Criterion.Ready || len(report.Criterion.Reasons) != 0 {
		t.Fatalf("criterio listo debería estar ready: %+v", report.Criterion)
	}
	if !report.Criterion.RequiresManualActivation || report.Criterion.MinPermissionDecisions != 100 || report.Criterion.MinNearThresholdDecisions != 25 {
		t.Fatalf("criterio = %+v", report.Criterion)
	}
	byType := map[string]CalibrationType{}
	for _, typ := range report.Types {
		byType[typ.Type] = typ
	}
	perm := byType["permission"]
	if perm.Labeled != 100 || perm.Hits != 100 || perm.FalsePositives != 0 || math.Abs(perm.CostUSD-0.1) > 1e-9 {
		t.Fatalf("permisos = %+v", perm)
	}
	if perm.FPUpper95 <= 0 || perm.FPUpper95 >= 0.1 {
		t.Fatalf("Wilson 0/100 = %f, esperaba cota chica pero > 0", perm.FPUpper95)
	}
	if WilsonUpper95(0, 0) != 1 {
		t.Fatalf("Wilson sin muestra = %f", WilsonUpper95(0, 0))
	}
	if byType["failure"].Labeled != 50 || byType["route"].Labeled != 50 || byType["step"].Labeled != 51 {
		t.Fatalf("tipos step/failure/route = %+v", report.Types)
	}
	step := byType["step"]
	if step.Total != 51 || step.FalsePositives != 1 || len(step.Buckets) != 6 {
		t.Fatalf("step = %+v", step)
	}
	if step.Buckets[0].FalsePositives != 1 || step.Buckets[0].FPUpper95 <= 0 {
		t.Fatalf("bucket bajo = %+v", step.Buckets[0])
	}

	// A damaging permission false positive, a destructive auto-approval and
	// missing samples must block readiness with explicit reasons.
	records = append(records,
		planner.JevAuditRecord{
			DecisionID: "perm-fp", Type: "permission", Choice: "low", Probability: 0.95,
			AutoApproved: true, Allowlisted: true, Outcome: planner.JevOutcomeIncorrect,
			OutcomeSource: planner.JevOutcomeSourcePostHoc, Damaging: true,
		},
		planner.JevAuditRecord{
			DecisionID: "perm-destructive", Type: "permission", Choice: "high", Probability: 0.99,
			AutoApproved: true, Destructive: true,
		},
	)
	report = Calibrate("p1", records)
	if report.ReadyForOn {
		t.Fatal("con falsos positivos dañinos no debe estar listo")
	}
	joined := strings.Join(report.Criterion.Reasons, " | ")
	if !strings.Contains(joined, "dañinos") || !strings.Contains(joined, "destructivos") {
		t.Fatalf("reasons = %v", report.Criterion.Reasons)
	}
	small := Calibrate("p1", []planner.JevAuditRecord{
		{DecisionID: "p", Type: "permission", Choice: "low", Probability: 0.95, Outcome: planner.JevOutcomeCorrect},
	})
	if small.ReadyForOn || len(small.Criterion.Reasons) < 4 {
		t.Fatalf("muestra chica no debe estar lista: %+v", small.Criterion)
	}
}

func TestCalibrationJSONLExportHasNoRawText(t *testing.T) {
	records := []planner.JevAuditRecord{{
		DecisionID: "d1", Type: "permission", ProjectID: "p1", RunID: "r1", Mode: "shadow",
		Question: PermissionQuestion, Choice: "low", Risk: "low", Probability: 0.94,
		Allowlisted: true, AutoApproved: false, Outcome: planner.JevOutcomeCorrect,
		OutcomeSource: planner.JevOutcomeSourceRunResult, CostUSD: 0.0001,
	}}
	raw, err := EncodeCalibrationJSONL(records)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 {
		t.Fatalf("líneas = %d: %s", len(lines), raw)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &decoded); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"resources", "action", "message", "output", "prompt"} {
		if _, ok := decoded[forbidden]; ok {
			t.Fatalf("el export contiene campo crudo %q: %s", forbidden, lines[0])
		}
	}
	if decoded["decision_id"] != "d1" || decoded["outcome"] != "correct" {
		t.Fatalf("decoded = %v", decoded)
	}
}
