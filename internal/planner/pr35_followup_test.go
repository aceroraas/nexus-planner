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
