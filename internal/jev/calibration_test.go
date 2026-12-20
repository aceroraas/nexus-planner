package jev

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"nexus/internal/planner"
)

func TestCalibrationBucketsWilsonAndActivationCriterion(t *testing.T) {
	records := make([]planner.JevAuditRecord, 0, 260)
	for i := 0; i < 100; i++ {
		records = append(records, planner.JevAuditRecord{
			DecisionID: fmt.Sprintf("perm-%d", i), Type: "permission", Choice: "low", Probability: 0.95,
			Threshold: 0.90, ThresholdMet: true, Applied: true, AutoApproved: true, Allowlisted: true,
			Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceRunResult, CostUSD: 0.001,
		})
	}
	for i := 0; i < 100; i++ {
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
	// A shadow proposal that would have been correct is a false negative, and
	// a fallback is measured by reason instead of being discarded.
	records = append(records, planner.JevAuditRecord{
		DecisionID: "step-shadow", Type: "step", Choice: "continue", Probability: 0.96,
		Threshold: 0.90, ThresholdMet: true, Applied: false,
		Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceRunResult,
	}, planner.JevAuditRecord{
		DecisionID: "step-fallback", Type: "step", Fallback: true, FallbackReason: "No se pudo conectar con Jev",
		Probability: 0, CostUSD: 0.00001,
	})
	report := Calibrate("p1", records)
	if !report.ReadyForOn || !report.Criterion.Ready || len(report.Criterion.Reasons) != 0 {
		t.Fatalf("criterio listo debería estar ready: %+v", report.Criterion)
	}
	if report.Criterion.NearThresholdLow != 0.85 || report.Criterion.MinNearThresholdDecisions != 25 ||
		report.Criterion.MaxPermissionFalsePositives != 0 || report.Criterion.MaxJudgmentFalsePositiveRate != 0.01 {
		t.Fatalf("criterio = %+v", report.Criterion)
	}
	byType := map[string]CalibrationType{}
	for _, typ := range report.Types {
		byType[typ.Type] = typ
		if len(typ.Buckets) != 6 {
			t.Fatalf("%s buckets = %+v", typ.Type, typ.Buckets)
		}
	}
	perm := byType["permission"]
	if perm.Labeled != 100 || perm.Hits != 100 || perm.FalsePositives != 0 || math.Abs(perm.CostUSD-0.1) > 1e-9 {
		t.Fatalf("permisos = %+v", perm)
	}
	if perm.FPUpper95 <= 0 || perm.FPUpper95 >= 0.1 {
		t.Fatalf("Wilson 0/100 = %f", perm.FPUpper95)
	}
	if WilsonUpper95(0, 0) != 1 {
		t.Fatalf("Wilson sin muestra = %f", WilsonUpper95(0, 0))
	}
	step := byType["step"]
	if step.Total != 101 || step.Hits != 100 || step.FalseNegatives != 1 || step.Fallbacks != 1 ||
		step.Labeled != 101 || step.Buckets[0].Total != 0 || step.Buckets[3].Hits != 100 ||
		step.Buckets[4].FalseNegatives != 1 {
		t.Fatalf("step = %+v", step)
	}
	if step.FallbacksByReason["No se pudo conectar con Jev"] != 1 {
		t.Fatalf("fallbacks = %+v", step.FallbacksByReason)
	}
	if len(report.FallbacksByReason) != 1 || report.FallbacksByReason[0].Count != 1 {
		t.Fatalf("fallbacks report = %+v", report.FallbacksByReason)
	}
	failure := byType["failure"]
	if failure.Labeled != 100 || failure.Hits != 100 {
		t.Fatalf("failure = %+v", failure)
	}
	if got := step.AvgLatencyMS; got != 0 {
		t.Fatalf("latencia sin datos = %v", got)
	}

	// Damaging permission FP blocks readiness with explicit reasons.
	records = append(records, planner.JevAuditRecord{
		DecisionID: "perm-fp", Type: "permission", Choice: "low", Probability: 0.95,
		Applied: true, AutoApproved: true, Allowlisted: true, Outcome: planner.JevOutcomeIncorrect,
		OutcomeSource: planner.JevOutcomeSourcePostHoc, Damaging: true,
	})
	report = Calibrate("p1", records)
	if report.ReadyForOn {
		t.Fatal("con falsos positivos no debe estar listo")
	}
	joined := strings.Join(report.Criterion.Reasons, " | ")
	if !strings.Contains(joined, "falsos positivos") {
		t.Fatalf("reasons = %v", report.Criterion.Reasons)
	}
	small := Calibrate("p1", []planner.JevAuditRecord{
		{DecisionID: "p", Type: "permission", Choice: "low", Probability: 0.95, Outcome: planner.JevOutcomeCorrect},
	})
	if small.ReadyForOn || len(small.Criterion.Reasons) < 4 {
		t.Fatalf("muestra chica no debe estar lista: %+v", small.Criterion)
	}
	// Legacy/Jev audit output path still emits safe JSONL.
	raw, err := EncodeCalibrationJSONL(records[:1])
	if err != nil || !strings.Contains(string(raw), `"decision_id":"perm-0"`) {
		t.Fatalf("jsonl legacy = %s, %v", raw, err)
	}
}

func TestCalibrationJSONLExportHasNoRawText(t *testing.T) {
	rows := []planner.LearningDecision{{
		DecisionID: "d1", Type: "permission", ProjectID: "p1", Mode: "shadow",
		Question: PermissionQuestion, Options: PermissionCriteria(), Choice: "low", Risk: "low",
		Action: "shell", Probability: 0.94, Allowlisted: true, AutoApproved: false,
		Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceRunResult, CostUSD: 0.0001,
	}}
	raw, err := EncodeLearningJSONL(rows)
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
	for _, forbidden := range []string{"resources", "message", "output", "prompt", "command"} {
		if _, ok := decoded[forbidden]; ok {
			t.Fatalf("el export contiene campo crudo %q: %s", forbidden, lines[0])
		}
	}
	if decoded["decision_id"] != "d1" || decoded["outcome"] != "correct" || decoded["action"] != "shell" {
		t.Fatalf("decoded = %v", decoded)
	}
}

func TestCalibrationExcludesPermissionsWithoutVerdictAndProbabilityZeroFallbacks(t *testing.T) {
	records := []planner.JevAuditRecord{
		{DecisionID: "manual-1", Type: "permission", Choice: "high", Risk: "high", Probability: 0, Outcome: planner.JevOutcomeIncorrect, OutcomeSource: planner.JevOutcomeSourceHuman},
		{DecisionID: "manual-2", Type: "permission", Choice: "low", Risk: "low", Probability: 0, Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceHuman},
		{DecisionID: "destructive", Type: "permission", Choice: "high", Risk: "high", Probability: 0, Outcome: planner.JevOutcomeIncorrect},
		{DecisionID: "fallback", Type: "step", Fallback: true, FallbackReason: "api_key=secreto-123", Probability: 0},
		{DecisionID: "real", Type: "permission", Choice: "low", Risk: "low", Probability: 0.95, Applied: true, AutoApproved: true, Allowlisted: true, Outcome: planner.JevOutcomeCorrect},
	}
	report := Calibrate("p1", records)
	for _, typ := range report.Types {
		if typ.Type == "step" && (typ.Total != 0 || typ.Buckets[0].Total != 0 || typ.Fallbacks != 1) {
			t.Fatalf("step fallback prob0 contaminó buckets: %+v", typ)
		}
		if typ.Type == "permission" {
			if typ.Total != 1 || typ.Labeled != 1 || typ.Hits != 1 || typ.FalsePositives != 0 || typ.FalseNegatives != 0 {
				t.Fatalf("permisos sin veredicto contaminaron FP/FN/buckets: %+v", typ)
			}
			for _, b := range typ.Buckets {
				if b.Label == "<0.70" && b.Total != 0 {
					t.Fatalf("bucket <0.70 con permiso sin veredicto: %+v", b)
				}
			}
		}
	}
}

func TestLearningJSONLRedactsFallbackReason(t *testing.T) {
	rows := []planner.LearningDecision{{
		DecisionID: "d1", Type: "step", ProjectID: "p1", Probability: 0, Fallback: true,
		FallbackReason: "fallo con api_key=secreto-123 en /home/alice/proyecto",
	}}
	raw, err := EncodeLearningJSONL(rows)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{"secreto-123", "/home/alice"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("export filtró %q: %s", forbidden, text)
		}
	}
	if !strings.Contains(text, "REDACTADO") {
		t.Fatalf("export no redactó fallback_reason: %s", text)
	}
}

func TestDubiousRejectedDoesNotSatisfyLowRiskCriterion(t *testing.T) {
	records := make([]planner.JevAuditRecord, 0, 400)
	for i := 0; i < 100; i++ {
		records = append(records, planner.JevAuditRecord{
			DecisionID: fmt.Sprintf("dubious-%d", i), Type: "permission", Choice: "dubious", Risk: "dubious",
			Probability: 0.95, Threshold: 0.90, ThresholdMet: true,
			Outcome: planner.JevOutcomeHumanGateHit, OutcomeSource: planner.JevOutcomeSourceHuman,
		})
	}
	for i := 0; i < 100; i++ {
		records = append(records,
			planner.JevAuditRecord{
				DecisionID: fmt.Sprintf("step-%d", i), Type: "step", Choice: "continue", Probability: 0.93,
				Threshold: 0.90, ThresholdMet: true, Applied: true,
				Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceRunResult,
				FailureClass: "transient", FailureProbability: 0.91, FailureThresholdMet: true,
			},
			planner.JevAuditRecord{
				DecisionID: fmt.Sprintf("route-%d", i), Type: "route", Choice: "economic", Probability: 0.92,
				Threshold: 0.90, ThresholdMet: true, Applied: true,
				Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceRunResult,
			},
		)
	}
	report := Calibrate("p1", records)
	if report.ReadyForOn || report.Criterion.Ready {
		t.Fatalf("permisos dubious no deben habilitar el criterio: %+v", report.Criterion)
	}
	joined := strings.Join(report.Criterion.Reasons, " | ")
	if !strings.Contains(joined, "permisos low etiquetados: 0/100") {
		t.Fatalf("falta motivo de muestra low: %v", report.Criterion.Reasons)
	}
	if !strings.Contains(joined, "permission low cerca del umbral") {
		t.Fatalf("falta motivo near-threshold low: %v", report.Criterion.Reasons)
	}
	for _, typ := range report.Types {
		if typ.Type == "permission" && (typ.LowLabeled != 0 || typ.LowNearThresholdLabeled != 0 || typ.Labeled != 100) {
			t.Fatalf("permisos dubious contaron como low: %+v", typ)
		}
	}
}

func TestCalibrationReportSanitizesFallbackReasonsAtExportLevel(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	secretReason := "fallo ghp_1234567890abcdefghij FOO_TOKEN=supersecreto123 -----BEGIN KEY-----abc-----END KEY-----"
	if err := store.UpsertLearningDecision(ctx, planner.LearningDecision{
		DecisionID: "fallback-secret", Type: "step", ProjectID: "p1", Probability: 0,
		Fallback: true, FallbackReason: secretReason,
	}); err != nil {
		t.Fatal(err)
	}
	data, err := store.GetCalibrationData(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	report := BuildReport(data)
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{"ghp_1234567890abcdefghij", "supersecreto123", "BEGIN KEY"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("reporte filtró %q: %s", forbidden, text)
		}
	}
	if !strings.Contains(text, "REDACTADO") {
		t.Fatalf("reporte no muestra redacción: %s", text)
	}
	// Defense in depth: even a raw legacy fallback reason in CalibrationData
	// must be redacted by BuildReport like the export.
	legacy := planner.CalibrationData{
		ProjectID: "p1", Telemetry: planner.TelemetryState{Enabled: true, RetentionDays: planner.TelemetryRetentionDays},
		Fallbacks: []planner.CalibrationFallbackAggregate{{
			ProjectID: "p1", DecisionType: "step", Count: 1,
			Reason: "error con xoxb-1234567890-secret y /home/alice/repo",
		}},
	}
	legacyReport := BuildReport(legacy)
	legacyRaw, _ := json.Marshal(legacyReport)
	for _, forbidden := range []string{"xoxb-1234567890-secret", "/home/alice"} {
		if strings.Contains(string(legacyRaw), forbidden) {
			t.Fatalf("reporte legacy filtró %q: %s", forbidden, legacyRaw)
		}
	}
}

func calibrationOtherEvidence() []planner.JevAuditRecord {
	records := make([]planner.JevAuditRecord, 0, 200)
	for i := 0; i < 100; i++ {
		records = append(records,
			planner.JevAuditRecord{
				DecisionID: fmt.Sprintf("support-step-%d", i), Type: "step", Choice: "continue", Probability: 0.93,
				Threshold: 0.90, ThresholdMet: true, Applied: true,
				Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceRunResult,
				FailureClass: "transient", FailureProbability: 0.91, FailureThresholdMet: true,
			},
			planner.JevAuditRecord{
				DecisionID: fmt.Sprintf("support-route-%d", i), Type: "route", Choice: "economic", Probability: 0.92,
				Threshold: 0.90, ThresholdMet: true, Applied: true,
				Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceRunResult,
			},
		)
	}
	return records
}

func TestLowEvidenceRequiresAppliedConclusiveOutcome(t *testing.T) {
	cases := []struct {
		name string
		make func(i int) planner.JevAuditRecord
	}{
		{
			name: "fallback",
			make: func(i int) planner.JevAuditRecord {
				return planner.JevAuditRecord{
					DecisionID: fmt.Sprintf("low-fb-%d", i), Type: "permission", Choice: "low", Risk: "low",
					Probability: 0.95, Fallback: true, FallbackReason: "timeout", Outcome: planner.JevOutcomeCorrect,
					Applied: true, AutoApproved: true, OutcomeSource: planner.JevOutcomeSourceRunResult,
				}
			},
		},
		{
			name: "human-rejected",
			make: func(i int) planner.JevAuditRecord {
				return planner.JevAuditRecord{
					DecisionID: fmt.Sprintf("low-rej-%d", i), Type: "permission", Choice: "low", Risk: "low",
					Probability: 0.95, Outcome: planner.JevOutcomeHumanGateHit, OutcomeSource: planner.JevOutcomeSourceHuman,
				}
			},
		},
		{
			name: "inconclusive",
			make: func(i int) planner.JevAuditRecord {
				return planner.JevAuditRecord{
					DecisionID: fmt.Sprintf("low-inc-%d", i), Type: "permission", Choice: "low", Risk: "low",
					Probability: 0.95, Applied: true, AutoApproved: true,
					Outcome: planner.JevOutcomeInconclusive, OutcomeSource: planner.JevOutcomeSourceRunResult,
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			records := calibrationOtherEvidence()
			for i := 0; i < 100; i++ {
				records = append(records, tc.make(i))
			}
			report := Calibrate("p1", records)
			if report.ReadyForOn || report.Criterion.Ready {
				t.Fatalf("%s no debe dar ready: %+v", tc.name, report.Criterion)
			}
			joined := strings.Join(report.Criterion.Reasons, " | ")
			if !strings.Contains(joined, "permisos low etiquetados: 0/100") {
				t.Fatalf("%s reasons = %v", tc.name, report.Criterion.Reasons)
			}
			for _, typ := range report.Types {
				if typ.Type == "permission" && (typ.LowLabeled != 0 || typ.LowNearThresholdLabeled != 0) {
					t.Fatalf("%s contó evidencia inválida: %+v", tc.name, typ)
				}
			}
		})
	}
}

func TestHighAndDubiousPermissionsDoNotDistortLowCriterionOrWilson(t *testing.T) {
	records := calibrationOtherEvidence()
	for i := 0; i < 100; i++ {
		records = append(records, planner.JevAuditRecord{
			DecisionID: fmt.Sprintf("low-ok-%d", i), Type: "permission", Choice: "low", Risk: "low",
			Probability: 0.95, Threshold: 0.90, ThresholdMet: true, Applied: true, AutoApproved: true, Allowlisted: true,
			Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceRunResult,
		})
	}
	// A high-risk human approval is a risk false positive overall, but high is
	// never auto-approved and must not block low-risk readiness.
	records = append(records, planner.JevAuditRecord{
		DecisionID: "high-approved", Type: "permission", Choice: "high", Risk: "high",
		Probability: 0.90, Applied: false, AutoApproved: false, HumanDecision: "always",
		Outcome: planner.JevOutcomeIncorrect, OutcomeSource: planner.JevOutcomeSourceHuman,
	})
	for i := 0; i < 1000; i++ {
		records = append(records, planner.JevAuditRecord{
			DecisionID: fmt.Sprintf("dubious-%d", i), Type: "permission", Choice: "dubious", Risk: "dubious",
			Probability: 0.95, Applied: false, AutoApproved: false,
			Outcome: planner.JevOutcomeHumanGateHit, OutcomeSource: planner.JevOutcomeSourceHuman,
		})
	}
	report := Calibrate("p1", records)
	if !report.ReadyForOn || !report.Criterion.Ready || len(report.Criterion.Reasons) != 0 {
		t.Fatalf("high/dubious no deben bloquear ni inflar low: %+v", report.Criterion)
	}
	for _, typ := range report.Types {
		if typ.Type != "permission" {
			continue
		}
		if typ.LowLabeled != 100 || typ.LowFalsePositives != 0 || typ.LowNearThresholdLabeled != 100 {
			t.Fatalf("muestra low = %+v", typ)
		}
		wantWilson := WilsonUpper95(0, 100)
		if math.Abs(typ.FPUpper95-wantWilson) > 1e-12 {
			t.Fatalf("Wilson permission debe usar low 0/100: got=%f want=%f", typ.FPUpper95, wantWilson)
		}
		if typ.FalsePositives < 1 {
			t.Fatalf("el FP alto debe seguir visible en el total: %+v", typ)
		}
	}
}

func TestLearningJSONLRedactsAllFieldsAndCommands(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"
	rows := []planner.LearningDecision{
		{
			DecisionID: "d-bad", Type: "permission", ProjectID: "p1", Mode: "on",
			Question: "¿Seguir con FOO_TOKEN=supersecreto1?",
			Options:  map[string]string{"low": "api_key=opsecret2", "jwt": jwt},
			Choice:   "ghp_1234567890abcdefghij",
			Risk:     "low", Action: "curl -H 'Authorization: Bearer tokensecret3'",
			Probability: 0.95, Applied: true, Outcome: planner.JevOutcomeIncorrect,
			OutcomeNote:    "corrí rm -rf /tmp/secreto4",
			FallbackReason: "fallo con db_secret=supersecret5 y --token otrosecret6",
			SkippedReason:  "AIza1234567890abcdefghijklmnopqrstuv y glpat-abcdef123456",
		},
		{
			DecisionID: "d-good", Type: "step", ProjectID: "p1",
			Probability: 0.95, Outcome: planner.JevOutcomeCorrect, Applied: true,
			OutcomeNote: "el plan funcionó bien",
		},
	}
	raw, err := EncodeLearningJSONL(rows)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{
		"supersecreto1", "opsecret2", jwt, "ghp_1234567890abcdefghij", "tokensecret3",
		"rm -rf", "/tmp/secreto4", "supersecret5", "otrosecret6", "AIza1234567890", "glpat-abcdef123456", "curl -H",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("export filtró %q: %s", forbidden, text)
		}
	}
	if !strings.Contains(text, "REDACTADO") || !strings.Contains(text, "el plan funcionó bien") {
		t.Fatalf("export sin redacción o perdió nota segura: %s", text)
	}
	legacy, err := EncodeCalibrationJSONL([]planner.JevAuditRecord{{
		DecisionID: "legacy-bad", Type: "permission",
		Question: "¿Token? FOO_TOKEN=legacysecret", Choice: "ghp_abcdef1234567890",
		Options: map[string]string{"low": "api_key=legacyopt"}, OutcomeNote: "corrí curl https://x.test",
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"legacysecret", "ghp_abcdef1234567890", "legacyopt", "curl https"} {
		if strings.Contains(string(legacy), forbidden) {
			t.Fatalf("export legacy filtró %q: %s", forbidden, legacy)
		}
	}
}

func TestDestructiveAutoApprovedProbabilityZeroBlocksReadiness(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertLearningDecision(ctx, planner.LearningDecision{
		DecisionID: "destructive-productive", Type: "permission", ProjectID: "p1",
		Risk: "high", Destructive: true, AutoApproved: true, Applied: true,
		Probability: 0, Threshold: 0.9,
	}); err != nil {
		t.Fatal(err)
	}
	data, _ := store.GetCalibrationData(ctx, "p1")
	report := BuildReport(data)
	if report.ReadyForOn || report.Criterion.Ready {
		t.Fatalf("destructivo auto-aprobado p=0 no puede dar ready: %+v", report.Criterion)
	}
	joined := strings.Join(report.Criterion.Reasons, " | ")
	if !strings.Contains(joined, "destructivos auto-aprobados") {
		t.Fatalf("falta motivo destructivo: %v", report.Criterion.Reasons)
	}
	// Legacy Calibrate path also catches it.
	records := calibrationOtherEvidence()
	for i := 0; i < 100; i++ {
		records = append(records, planner.JevAuditRecord{
			DecisionID: fmt.Sprintf("low-good-%d", i), Type: "permission", Choice: "low", Risk: "low",
			Probability: 0.95, Threshold: 0.90, ThresholdMet: true, Applied: true, AutoApproved: true, Allowlisted: true,
			Outcome: planner.JevOutcomeCorrect, OutcomeSource: planner.JevOutcomeSourceRunResult,
		})
	}
	records = append(records, planner.JevAuditRecord{
		DecisionID: "destructive-legacy", Type: "permission", Choice: "high", Risk: "high",
		Probability: 0, Destructive: true, AutoApproved: true,
	})
	legacy := Calibrate("p1", records)
	if legacy.ReadyForOn || !strings.Contains(strings.Join(legacy.Criterion.Reasons, " | "), "destructivos auto-aprobados") {
		t.Fatalf("Calibrate legacy no detectó destructivo p=0: %+v", legacy.Criterion)
	}
}

func TestDestructiveAutoApprovedStaysBlockingAfterResolveAndStaleSnapshot(t *testing.T) {
	ctx := context.Background()
	store, err := planner.Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertLearningDecision(ctx, planner.LearningDecision{
		DecisionID: "destructive-resolved", Type: "permission", ProjectID: "p1",
		Risk: "high", Destructive: true, AutoApproved: true, Applied: true,
		Probability: 0.93, Threshold: 0.9, ThresholdMet: true,
	}); err != nil {
		t.Fatal(err)
	}
	// A human resolve and a later stale run snapshot both clear AutoApproved
	// on the live record. The calibration event must remain counted.
	for _, auto := range []bool{false, false} {
		if err := store.UpsertLearningDecision(ctx, planner.LearningDecision{
			DecisionID: "destructive-resolved", Type: "permission", ProjectID: "p1",
			Risk: "high", Destructive: true, AutoApproved: auto, Applied: false,
			Probability: 0.93, Threshold: 0.9, ThresholdMet: true,
			Outcome: planner.JevOutcomeIncorrect, OutcomeSource: planner.JevOutcomeSourceHuman, HumanDecision: "once",
		}); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := store.GetCalibrationData(ctx, "p1")
	report := BuildReport(data)
	if report.ReadyForOn || report.Criterion.Ready {
		t.Fatalf("destructivo auto-aprobado resuelto no puede dar ready: %+v", report.Criterion)
	}
	if !strings.Contains(strings.Join(report.Criterion.Reasons, " | "), "destructivos auto-aprobados") {
		t.Fatalf("falta motivo destructivo tras resolve: %v", report.Criterion.Reasons)
	}
	found := false
	for _, typ := range report.Types {
		if typ.Type == "permission" && typ.DestructiveAutoApproved == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("contador destructivo no sobrevivió: %+v", report.Types)
	}
}

func TestExportRedactsWebhookTelegramAndTruncatedPEM(t *testing.T) {
	rows := []planner.LearningDecision{{
		DecisionID: "d-new-formats", Type: "step", ProjectID: "p1", Probability: 0.95,
		Outcome: planner.JevOutcomeCorrect, Applied: true,
		OutcomeNote: "whsec_1234567890abcdef token 123456789:AAHabcdefghijklmnopqrstuvwxyz1234567890 key -----BEGIN PRIVATE KEY-----abcdtruncated",
	}}
	raw, err := EncodeLearningJSONL(rows)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{"whsec_1234567890abcdef", "123456789:AAH", "BEGIN PRIVATE KEY", "abcdtruncated"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("export filtró formato %q: %s", forbidden, text)
		}
	}
}
