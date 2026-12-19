package planner

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResolvePermissionDecisionKeepsDestructiveAutoApprovalCount(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	step := run.Steps[0]
	step.JevPermissions = []JevPermissionDecision{{
		ID: "perm-resolve-destructive", RequestID: "req-resolve-destructive", Mode: JevModeOn,
		Risk: "high", Probability: 0.93, Threshold: 0.9, ThresholdMet: true,
		Destructive: true, AutoApproved: true, CreatedAt: time.Now().UTC(),
	}}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	run, _ = store.GetRun(ctx, run.ID)
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, run); err != nil {
		t.Fatal(err)
	}
	assertDestructiveAutoCount := func(want int, when string) {
		t.Helper()
		data, _ := store.GetCalibrationData(ctx, project.ID)
		got := 0
		for _, a := range data.Aggregates {
			if a.DecisionType == "permission" {
				got += a.DestructiveAutoApproved
			}
		}
		if got != want {
			t.Fatalf("%s: destructivos auto-aprobados = %d, quería %d: %+v", when, got, want, data.Aggregates)
		}
	}
	assertDestructiveAutoCount(1, "antes de resolver")

	// A human resolve clears AutoApproved on the live record (the reply is
	// human now), but must not erase the historical safety event.
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, "", "req-resolve-destructive", "once", true); err != nil {
		t.Fatal(err)
	}
	assertDestructiveAutoCount(1, "tras resolver como humano")
	row, ok, err := store.LookupLearningDecision(ctx, "perm-resolve-destructive")
	if err != nil || !ok {
		t.Fatalf("learning = %+v %v", ok, err)
	}
	if !row.Destructive || !row.AutoApproved || row.HumanDecision != "once" {
		t.Fatalf("learning perdió el evento destructivo auto-aprobado: %+v", row)
	}

	// RecordRunLearning re-upserts from the updated run step (AutoApproved
	// false). A stale snapshot must not decrement the aggregate either.
	run, _ = store.GetRun(ctx, run.ID)
	if err := store.RecordRunLearning(ctx, project.ID, plan.ID, run); err != nil {
		t.Fatal(err)
	}
	assertDestructiveAutoCount(1, "tras snapshot con auto_approved=false")
}

func TestLateOriginalCannotRenewAfterTakeover(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	owner1 := NewPermissionClaimOwner("runner")
	ok, err := store.ClaimPermissionReply(ctx, "ses", "req", owner1)
	if err != nil || !ok {
		t.Fatalf("claim original = %v %v", ok, err)
	}
	// The original expires while its reply is still in flight.
	old := time.Now().UTC().Add(-2 * PermissionClaimTTL)
	if _, err := store.db.ExecContext(ctx, `UPDATE permission_reply_claims SET claimed_at=? WHERE claim_key=?`, stamp(old), permissionClaimKey("ses", "req")); err != nil {
		t.Fatal(err)
	}
	owner2 := NewPermissionClaimOwner("human")
	ok, err = store.ClaimPermissionReply(ctx, "ses", "req", owner2)
	if err != nil || !ok {
		t.Fatalf("takeover = %v %v", ok, err)
	}
	// The late original cannot renew, complete, or release the takeover.
	if ok, err := store.RenewPermissionReplyClaim(ctx, "ses", "req", owner1); err != nil || ok {
		t.Fatalf("owner vencido renovó tras takeover = %v %v", ok, err)
	}
	if ok, _ := store.MarkPermissionReplyCompletedOwned(ctx, "ses", "req", owner1); ok {
		t.Fatal("owner vencido completó el claim del takeover")
	}
	_ = store.ReleasePermissionReplyOwned(ctx, "ses", "req", owner1)
	if ok, err := store.RenewPermissionReplyClaim(ctx, "ses", "req", owner2); err != nil || !ok {
		t.Fatalf("takeover no pudo renovar = %v %v", ok, err)
	}
	if ok, _ := store.MarkPermissionReplyCompletedOwned(ctx, "ses", "req", owner2); !ok {
		t.Fatal("takeover no pudo completar su claim")
	}
	if ok, _ := store.ClaimPermissionReply(ctx, "ses", "req", NewPermissionClaimOwner("human")); ok {
		t.Fatal("claim completado no debe reclamarse")
	}
}

func TestRenewedClaimCoversReplyWindow(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if PermissionReplyTimeout >= PermissionClaimTTL {
		t.Fatalf("timeout de respuesta (%s) debe ser menor que el lease (%s)", PermissionReplyTimeout, PermissionClaimTTL)
	}
	owner1 := NewPermissionClaimOwner("runner")
	if ok, err := store.ClaimPermissionReply(ctx, "ses", "req", owner1); err != nil || !ok {
		t.Fatalf("claim = %v %v", ok, err)
	}
	// Almost expired: renewing immediately before the reply starts a fresh
	// lease, so a concurrent takeover cannot interleave with the reply.
	old := time.Now().UTC().Add(-PermissionClaimTTL + time.Second)
	if _, err := store.db.ExecContext(ctx, `UPDATE permission_reply_claims SET claimed_at=? WHERE claim_key=?`, stamp(old), permissionClaimKey("ses", "req")); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.RenewPermissionReplyClaim(ctx, "ses", "req", owner1); err != nil || !ok {
		t.Fatalf("renovación previa a responder = %v %v", ok, err)
	}
	if ok, _ := store.ClaimPermissionReply(ctx, "ses", "req", NewPermissionClaimOwner("human")); ok {
		t.Fatal("takeover durante la respuesta renovada")
	}
	if ok, _ := store.MarkPermissionReplyCompletedOwned(ctx, "ses", "req", owner1); !ok {
		t.Fatal("el dueño renovado debe completar")
	}
}

func TestLegacySanitizesRealJevDecisionArray(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	secret := "FOO_TOKEN=arraysecret1 cookie: sid=arraycookie1 perl -e 'print qq(arrayperl1)' /home/alice/private"
	raw, _ := json.Marshal([]JevDecision{
		{ID: "legacy-array", Mode: "on " + secret, Question: secret, Options: map[string]string{"low": secret}, Choice: "continue", Probability: 0.95, FallbackReason: secret, OutcomeNote: secret, CreatedAt: time.Now().UTC()},
	})
	if _, err := store.db.ExecContext(ctx, `UPDATE run_steps SET jev_decision=? WHERE id=?`, string(raw), run.Steps[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var got string
	if err := store.db.QueryRowContext(ctx, `SELECT jev_decision FROM run_steps WHERE id=?`, run.Steps[0].ID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "[") {
		t.Fatalf("formato de arreglo perdido: %s", got)
	}
	for _, forbidden := range []string{"arraysecret1", "arraycookie1", "arrayperl1", "/home/alice", "FOO_TOKEN"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("jev_decision legacy conservó %q: %s", forbidden, got)
		}
	}
}

func TestRedactionCoversJSONHeadersCommandsPathsAndIDs(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		forbidden []string
	}{
		{
			name:      "json headers",
			in:        `{"headers":{"Authorization":"Bearer jsonsupersecret1","Cookie":"sid=jsoncookie1; theme=dark","Proxy-Authorization":"Basic jsonproxy1"}}`,
			forbidden: []string{"jsonsupersecret1", "jsoncookie1", "jsonproxy1"},
		},
		{
			name:      "perl -e",
			in:        `perl -e 'print qq(FOO_TOKEN=perlsecret1)'`,
			forbidden: []string{"perlsecret1", "perl -e"},
		},
		{
			name:      "paths and sensitive filenames",
			in:        `cat ./secrets/id_rsa /home/alice/private && cat credentials.json server.pem`,
			forbidden: []string{"id_rsa", "/home/alice", "credentials.json", "server.pem"},
		},
		{
			name:      "windows and unc paths",
			in:        `"C:\\Users\\Alice\\My Documents\\secret.txt" \\server\share\private.txt`,
			forbidden: []string{"My Documents", "private.txt", "Alice"},
		},
		{
			name:      "sensitive ids",
			in:        `account_id=123456789012 client_id=clientsecret1 access_key_id=accesssecret1`,
			forbidden: []string{"123456789012", "clientsecret1", "accesssecret1"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactJevText(tc.in)
			for _, forbidden := range tc.forbidden {
				if strings.Contains(got, forbidden) {
					t.Fatalf("quedó %q en %q", forbidden, got)
				}
			}
		})
	}
}

func TestRedactionPreservesLegitOptionsAndUniqueCollisions(t *testing.T) {
	if got := RedactJevText("git"); got != "git" {
		t.Fatalf("option legítima git redactada: %q", got)
	}
	if got := RedactJevText("env"); got != "env" {
		t.Fatalf("option legítima env redactada: %q", got)
	}
	if got := RedactJevText("git status"); got != "[REDACTADO]" {
		t.Fatalf("comando git no redactado: %q", got)
	}
	opts := RedactJevOptions(map[string]string{
		"git":                        "git",
		"env":                        "env",
		"rm -rf /tmp/x":              "peligro",
		"curl https://example.com/a": "red",
	})
	if len(opts) != 4 || opts["git"] != "git" || opts["env"] != "env" {
		t.Fatalf("opciones legítimas perdidas o colisionadas: %+v", opts)
	}
	probs := RedactJevProbabilities(map[string]float64{
		"git": 0.4, "env": 0.6, "rm -rf /tmp/x": 0.2, "curl https://example.com/a": 0.3,
	})
	if len(probs) != 4 || probs["git"] != 0.4 || probs["env"] != 0.6 {
		t.Fatalf("probabilidades legítimas perdidas o sumadas: %+v", probs)
	}
	total := 0.0
	for _, v := range probs {
		total += v
	}
	if total < 1.49 || total > 1.51 {
		t.Fatalf("probabilidades colisionadas se sumaron/perdieron: %+v total=%v", probs, total)
	}
}

func TestSanitizersRedactIdentityAndLegacySidecars(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	secret := "/home/alice/private/secret.txt"
	nowRaw := stamp(time.Now().UTC())
	// Legacy rows with raw identity columns outside JSON payloads.
	if _, err := store.db.ExecContext(ctx, `INSERT INTO jev_learning_outcomes(decision_id,decision_type,project_id,source_run_id,source_step_id,source_plan_id,mode,question,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		"legacy-id-"+secret, "permission", secret, secret, secret, secret, "on", "q", nowRaw); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO telemetry_plan_reviews(id,plan_id,project_id,record,created_at) VALUES(?,?,?,?,?)`,
		"legacy-review-id", secret, secret, `{"id":"x","plan_id":"`+secret+`","project_id":"`+secret+`","question":"q","created_at":"`+nowRaw+`"}`, nowRaw); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO assistant_permission_audits(id,project_id,session_id,record,created_at) VALUES(?,?,?,?,?)`,
		"legacy-assist-id", secret, secret, `{"id":"x","request_id":"req","question":"q","created_at":"`+nowRaw+`"}`, nowRaw); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO security_permission_audits(id,project_id,run_id,step_id,session_id,request_id,record,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		"legacy-sec-id", secret, secret, run.Steps[0].ID, secret, "req-"+secret, `{"id":"x","request_id":"req","question":"q","created_at":"`+nowRaw+`"}`, nowRaw, nowRaw); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO telemetry_events(id,project_id,run_id,step_id,session_id,kind,actor,ref_id,decision,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		"legacy-event-id", secret, secret, run.Steps[0].ID, secret, "permission", "human", secret, "once", nowRaw); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO telemetry_step_attempts(id,run_id,step_id,project_id,plan_id,attempt,status,model_used,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		"legacy-attempt-id", secret, secret, secret, secret, 1, "ok", "model", nowRaw); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	queries := []string{
		`SELECT decision_id || project_id || source_run_id || source_step_id || source_plan_id FROM jev_learning_outcomes`,
		`SELECT id || plan_id || project_id || record FROM telemetry_plan_reviews`,
		`SELECT id || project_id || session_id || record FROM assistant_permission_audits`,
		`SELECT id || project_id || run_id || session_id || request_id || record FROM security_permission_audits`,
		`SELECT id || project_id || run_id || step_id || session_id || ref_id FROM telemetry_events`,
		`SELECT id || run_id || step_id || project_id || plan_id || model_used FROM telemetry_step_attempts`,
	}
	for _, q := range queries {
		var raw string
		if err := store.db.QueryRowContext(ctx, q).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, secret) || strings.Contains(raw, "alice") {
			t.Fatalf("sidecar/identity conservó ruta cruda con %s: %s", q, raw)
		}
	}
}

func TestResolvePermissionDecisionTelemetryOffKeepsDestructiveAutoTrace(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, false)
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	step := run.Steps[0]
	record := JevPermissionDecision{
		ID: "perm-off-destructive", RequestID: "req-off-destructive", SessionID: "ses-off", Mode: JevModeOn,
		Risk: "high", Probability: 0.95, Threshold: 0.9, ThresholdMet: true,
		Destructive: true, AutoApproved: true, CreatedAt: time.Now().UTC(),
	}
	if err := store.SaveSecurityPermissionAudit(ctx, record, run.ID, step.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	step.JevPermissions = []JevPermissionDecision{record}
	step.Status = StepRunning
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, "", record.RequestID, "once", false); err != nil {
		t.Fatal(err)
	}
	sec, err := store.SecurityPermissionAudits(ctx, project.ID)
	if err != nil || len(sec) != 1 {
		t.Fatalf("security = %+v %v", sec, err)
	}
	if !sec[0].Destructive || !sec[0].AutoApproved || sec[0].HumanDecision != "once" || sec[0].ResolvedAt == nil {
		t.Fatalf("security con telemetría apagada perdió la señal destructiva auto-aprobada: %+v", sec[0])
	}
	got, _ := store.GetRun(ctx, run.ID)
	if len(got.Steps[0].JevPermissions) != 1 {
		t.Fatalf("permissions = %+v", got.Steps[0].JevPermissions)
	}
	p := got.Steps[0].JevPermissions[0]
	if !p.Destructive || !p.AutoApproved || p.HumanDecision != "once" || p.ResolvedAt == nil {
		t.Fatalf("permiso embebido con telemetría apagada perdió la señal destructiva: %+v", p)
	}
}

func TestRollbackPermissionAutoApprovalDoesNotOverwriteTakeover(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	step := run.Steps[0]
	record := JevPermissionDecision{
		ID: "perm-takeover", RequestID: "req-takeover", SessionID: "ses-takeover", Mode: JevModeOn,
		Risk: "low", Probability: 0.95, Threshold: 0.9, ThresholdMet: true,
		Allowlisted: true, AutoApproved: true, CreatedAt: time.Now().UTC(),
	}
	if err := store.SaveSecurityPermissionAudit(ctx, record, run.ID, step.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	step.JevPermissions = []JevPermissionDecision{record}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	owner := NewPermissionClaimOwner("runner")
	if ok, err := store.ClaimPermissionReply(ctx, record.SessionID, record.RequestID, owner); err != nil || !ok {
		t.Fatalf("claim = %v %v", ok, err)
	}
	// Simulate a human takeover: the original lease expires, the human claims
	// and completes the reply, then resolves the permission.
	old := time.Now().UTC().Add(-2 * PermissionClaimTTL)
	if _, err := store.db.ExecContext(ctx, `UPDATE permission_reply_claims SET claimed_at=? WHERE claim_key=?`, stamp(old), permissionClaimKey(record.SessionID, record.RequestID)); err != nil {
		t.Fatal(err)
	}
	human := NewPermissionClaimOwner("human")
	if ok, err := store.ClaimPermissionReply(ctx, record.SessionID, record.RequestID, human); err != nil || !ok {
		t.Fatalf("takeover = %v %v", ok, err)
	}
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, record.SessionID, record.RequestID, human); err != nil || !ok {
		t.Fatalf("takeover complete = %v %v", ok, err)
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, record.SessionID, record.RequestID, "once", true); err != nil {
		t.Fatal(err)
	}
	rollback := record
	rollback.AutoApproved = false
	rollback.SkippedReason = "rollback original"
	secChanged, stepChanged, err := store.RollbackPermissionAutoApproval(ctx, rollback, run.ID, step.ID, record.SessionID, record.RequestID, owner)
	if err != nil {
		t.Fatal(err)
	}
	if secChanged || stepChanged {
		t.Fatalf("rollback pisó takeover humano: sec=%v step=%v", secChanged, stepChanged)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].HumanDecision != "once" || sec[0].SkippedReason == "rollback original" {
		t.Fatalf("auditoría de seguridad pisada: %+v", sec)
	}
	got, _ := store.GetRun(ctx, run.ID)
	p := got.Steps[0].JevPermissions[0]
	if p.HumanDecision != "once" || p.SkippedReason == "rollback original" {
		t.Fatalf("permiso embebido pisado: %+v", p)
	}
	// The takeover claim/completed state must remain intact; a stale original cannot free it.
	if _, active, _, err := store.PermissionClaimState(ctx, record.SessionID, record.RequestID); err != nil {
		t.Fatal(err)
	} else if active {
		t.Fatal("claim del takeover liberado por rollback tardío")
	}
	if ok, _ := store.ClaimPermissionReply(ctx, record.SessionID, record.RequestID, NewPermissionClaimOwner("human")); ok {
		t.Fatal("claim completado del takeover reabierto tras rollback")
	}
}

func TestRollbackPermissionAutoApprovalNeverResurrectsDeletedAudit(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	step := run.Steps[0]
	record := JevPermissionDecision{
		ID: "perm-barrier", RequestID: "req-barrier", SessionID: "ses-barrier", Mode: JevModeOn,
		Risk: "low", Probability: 0.95, Threshold: 0.9, ThresholdMet: true,
		Allowlisted: true, AutoApproved: true, CreatedAt: time.Now().UTC(),
	}
	if err := store.SaveSecurityPermissionAudit(ctx, record, run.ID, step.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	step.JevPermissions = []JevPermissionDecision{record}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	// Simulate the learning barrier removing only the security row while the
	// embedded step record is still present.
	if _, err := store.db.ExecContext(ctx, `DELETE FROM security_permission_audits WHERE id=?`, record.ID); err != nil {
		t.Fatal(err)
	}
	secChanged, stepChanged, err := store.RollbackPermissionAutoApproval(ctx, record, run.ID, step.ID, record.SessionID, record.RequestID, NewPermissionClaimOwner("runner"))
	if err != nil {
		t.Fatal(err)
	}
	if secChanged {
		t.Fatal("rollback resucitó auditoría borrada")
	}
	if !stepChanged {
		t.Fatal("rollback debió limpiar el permiso embebido aunque la auditoría ya no exista")
	}
	if sec, _ := store.SecurityPermissionAudits(ctx, project.ID); len(sec) != 0 {
		t.Fatalf("auditoría resucitada: %+v", sec)
	}
	got, _ := store.GetRun(ctx, run.ID)
	if len(got.Steps[0].JevPermissions) != 1 || got.Steps[0].JevPermissions[0].AutoApproved {
		t.Fatalf("permiso embebido no revertido: %+v", got.Steps[0].JevPermissions)
	}
}
