package planner

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestReplyStateSurvivesSecurityAndAssistantAudits(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rec := JevPermissionDecision{
		ID: "perm-state", RequestID: "req-state", SessionID: "ses-state", Mode: JevModeOn,
		Risk: "low", Probability: 0.96, Threshold: 0.9, ThresholdMet: true,
		Allowlisted: true, AutoApproved: true, ReplyState: PermissionReplyStateUncertain,
		CreatedAt: time.Now().UTC(),
	}
	if err := store.SaveSecurityPermissionAudit(ctx, rec, "", "", "p1"); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAssistantPermissionAudit(ctx, "p1", rec); err != nil {
		t.Fatal(err)
	}
	sec, err := store.SecurityPermissionAudits(ctx, "p1")
	if err != nil || len(sec) != 1 || sec[0].ReplyState != PermissionReplyStateUncertain {
		t.Fatalf("security reply_state = %+v err=%v", sec, err)
	}
	assist, ok, err := store.GetAssistantPermissionAudit(ctx, "p1", "req-state")
	if err != nil || !ok || assist.ReplyState != PermissionReplyStateUncertain {
		t.Fatalf("assistant reply_state = %+v ok=%v err=%v", assist, ok, err)
	}
}

func claimsFixStore(t *testing.T, telemetry bool) (context.Context, *Store, Project, Run) {
	t.Helper()
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.SetTelemetryPreference(ctx, telemetry); err != nil {
		t.Fatal(err)
	}
	project, err := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateRun(ctx, plan.ID, "", "manual")
	if err != nil {
		t.Fatal(err)
	}
	return ctx, store, project, run
}

func claimsFixRecord(id, requestID, sessionID string) JevPermissionDecision {
	return JevPermissionDecision{
		ID: id, RequestID: requestID, SessionID: sessionID, Mode: JevModeOn,
		Question: "q", Options: map[string]string{"low": "low"}, Action: "bash",
		Risk: "low", Probability: 0.96, Threshold: 0.9, ThresholdMet: true,
		Allowlisted: true, AutoApproved: true, CreatedAt: time.Now().UTC(),
	}
}

// claimsFixLayers persists security + assistant + embedded step + learning
// layers for one auto-approved permission.
func claimsFixLayers(t *testing.T, ctx context.Context, store *Store, project Project, run Run, rec JevPermissionDecision) {
	t.Helper()
	step := run.Steps[0]
	if err := store.SaveSecurityPermissionAudit(ctx, rec, run.ID, step.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAssistantPermissionAudit(ctx, project.ID, rec); err != nil {
		t.Fatal(err)
	}
	step.JevPermissions = []JevPermissionDecision{rec}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	row := learningFromPermission(project.ID, run.PlanID, run.ID, step.ID, rec)
	if err := store.UpsertLearningDecision(ctx, row); err != nil {
		t.Fatal(err)
	}
}

func claimsFixExpireClaim(t *testing.T, ctx context.Context, store *Store, sessionID, requestID string) {
	t.Helper()
	old := time.Now().UTC().Add(-2 * PermissionClaimTTL)
	if _, err := store.db.ExecContext(ctx, `UPDATE permission_reply_claims SET claimed_at=? WHERE claim_key=?`,
		stamp(old), permissionClaimKey(sessionID, requestID)); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyOwnerRollbackBlockedByActiveTakeoverAndOwnOwnerClearsLearning(t *testing.T) {
	ctx, store, project, run := claimsFixStore(t, true)
	rec := claimsFixRecord("perm-empty-owner", "req-empty-owner", "ses-empty")
	claimsFixLayers(t, ctx, store, project, run, rec)
	human := NewPermissionClaimOwner("human")
	if ok, err := store.ClaimPermissionReply(ctx, rec.SessionID, rec.RequestID, human); err != nil || !ok {
		t.Fatalf("takeover claim = %v %v", ok, err)
	}
	rollback := rec
	rollback.AutoApproved = false
	rollback.SkippedReason = "rollback sin owner"
	// Empty owner cannot prove the active claim is its own: blocked in
	// every layer (the assistant audit-persistence failure route).
	changed, err := store.RollbackAssistantPermissionAutoApproval(ctx, rollback, rec.SessionID, rec.RequestID, "")
	if err != nil || changed {
		t.Fatalf("rollback asistente sin owner = %v %v", changed, err)
	}
	secChanged, stepChanged, err := store.RollbackPermissionAutoApproval(ctx, rollback, run.ID, run.Steps[0].ID, rec.SessionID, rec.RequestID, "")
	if err != nil || secChanged || stepChanged {
		t.Fatalf("rollback runner sin owner = %v %v %v", secChanged, stepChanged, err)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || !sec[0].AutoApproved {
		t.Fatalf("security borrada por rollback sin owner: %+v", sec)
	}
	assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
	if !ok || !assist.AutoApproved {
		t.Fatalf("asistente borrado por rollback sin owner: %+v", assist)
	}
	row, ok, _ := store.LookupLearningDecision(ctx, rec.ID)
	if !ok || !row.AutoApproved || !row.Applied {
		t.Fatalf("learning borrado por rollback sin owner: %+v", row)
	}
	got, _ := store.GetRun(ctx, run.ID)
	if !got.Steps[0].JevPermissions[0].AutoApproved {
		t.Fatalf("step borrado por rollback sin owner: %+v", got.Steps[0].JevPermissions)
	}
	// Completed claim also blocks an empty-owner rollback.
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, rec.SessionID, rec.RequestID, human); err != nil || !ok {
		t.Fatalf("complete takeover = %v %v", ok, err)
	}
	if changed, err := store.RollbackAssistantPermissionAutoApproval(ctx, rollback, rec.SessionID, rec.RequestID, ""); err != nil || changed {
		t.Fatalf("rollback sin owner tras completado = %v %v", changed, err)
	}

	// The legitimate owner rolling back its own definitive failure clears
	// security, assistant, step and learning.
	rec2 := claimsFixRecord("perm-own-owner", "req-own-owner", "ses-own")
	claimsFixLayers(t, ctx, store, project, run, rec2)
	owner := NewPermissionClaimOwner("assistant")
	if ok, err := store.ClaimPermissionReply(ctx, rec2.SessionID, rec2.RequestID, owner); err != nil || !ok {
		t.Fatalf("own claim = %v %v", ok, err)
	}
	rollback2 := rec2
	rollback2.AutoApproved = false
	rollback2.Fallback = true
	rollback2.FallbackReason = "400"
	rollback2.SkippedReason = "no se pudo responder a opencode: 400"
	if changed, err := store.RollbackAssistantPermissionAutoApproval(ctx, rollback2, rec2.SessionID, rec2.RequestID, owner); err != nil || !changed {
		t.Fatalf("rollback propio = %v %v", changed, err)
	}
	row, ok, _ = store.LookupLearningDecision(ctx, rec2.ID)
	if !ok || row.AutoApproved || row.Applied {
		t.Fatalf("learning tras 400 sigue aplicado: %+v", row)
	}
	assist, ok, _ = store.GetAssistantPermissionAudit(ctx, project.ID, rec2.RequestID)
	if !ok || assist.AutoApproved || assist.ReplyState != PermissionReplyStateNotApplied {
		t.Fatalf("asistente tras 400 = %+v", assist)
	}
	sec, _ = store.SecurityPermissionAudits(ctx, project.ID)
	found := false
	for _, s := range sec {
		if s.ID == rec2.ID {
			found = true
			if s.AutoApproved || s.ReplyState != PermissionReplyStateNotApplied {
				t.Fatalf("security tras 400 = %+v", s)
			}
		}
	}
	if !found {
		t.Fatalf("security perdida: %+v", sec)
	}
}

func TestAmbiguousUncertainSurvivesLeaseWipeAndHumanReject(t *testing.T) {
	ctx, store, project, run := claimsFixStore(t, true)
	rec := claimsFixRecord("perm-uncertain", "req-uncertain", "ses-uncertain")
	claimsFixLayers(t, ctx, store, project, run, rec)
	owner := NewPermissionClaimOwner("runner")
	if ok, err := store.ClaimPermissionReply(ctx, rec.SessionID, rec.RequestID, owner); err != nil || !ok {
		t.Fatalf("claim = %v %v", ok, err)
	}
	uncertain := rec
	uncertain.SkippedReason = "respuesta incierta: puede haberse aplicado"
	uncertain.Fallback = true
	if err := store.MarkPermissionAutoApprovalUncertain(ctx, uncertain, run.ID, run.Steps[0].ID); err != nil {
		t.Fatal(err)
	}
	// Lease expires; Vaciar aprendizaje must not erase the uncertain trace.
	claimsFixExpireClaim(t, ctx, store, rec.SessionID, rec.RequestID)
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || !sec[0].AutoApproved || sec[0].ReplyState != PermissionReplyStateUncertain {
		t.Fatalf("vaciado borró traza incierta: %+v", sec)
	}
	assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
	if !ok || !assist.AutoApproved || assist.ReplyState != PermissionReplyStateUncertain {
		t.Fatalf("vaciado borró asistente incierto: %+v ok=%v", assist, ok)
	}
	if _, ok, _ := store.LookupLearningDecision(ctx, rec.ID); ok {
		t.Fatal("learning debía vaciarse")
	}
	// Human takeover after the lease rejects; resolve preserves the prior
	// AutoApproved and does not resurrect event/learning wiped earlier.
	human := NewPermissionClaimOwner("human")
	if ok, err := store.ClaimPermissionReply(ctx, rec.SessionID, rec.RequestID, human); err != nil || !ok {
		t.Fatalf("takeover tras lease = %v %v", ok, err)
	}
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, rec.SessionID, rec.RequestID, human); err != nil || !ok {
		t.Fatalf("complete takeover = %v %v", ok, err)
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID, "reject", true); err != nil {
		t.Fatal(err)
	}
	sec, _ = store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || !sec[0].AutoApproved || sec[0].HumanDecision != "reject" || sec[0].ResolvedAt == nil || sec[0].ReplyState != PermissionReplyStateUncertain {
		t.Fatalf("resolve borró AutoApproved incierto: %+v", sec)
	}
	assist, ok, _ = store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
	if !ok || !assist.AutoApproved || assist.HumanDecision != "reject" || assist.ResolvedAt == nil {
		t.Fatalf("asistente no refleja rechazo humano: %+v", assist)
	}
	if events, _ := store.TelemetryEvents(ctx, project.ID, run.ID); len(events) != 0 {
		t.Fatalf("resolve tardío resucitó evento: %+v", events)
	}
	if _, ok, _ := store.LookupLearningDecision(ctx, rec.ID); ok {
		t.Fatal("resolve tardío resucitó learning")
	}
	// Once resolved, a later wipe can delete the audit.
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	if sec, _ := store.SecurityPermissionAudits(ctx, project.ID); len(sec) != 0 {
		t.Fatalf("auditoría resuelta no se vació: %+v", sec)
	}
}

func TestResolvePreservesAutoApprovedAndUpdatesAssistantTelemetryOnOff(t *testing.T) {
	for _, telemetryOn := range []bool{true, false} {
		ctx, store, project, run := claimsFixStore(t, telemetryOn)
		rec := claimsFixRecord("perm-resolve-preserve", "req-resolve-preserve", "ses-preserve")
		claimsFixLayers(t, ctx, store, project, run, rec)
		if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID, "reject", telemetryOn); err != nil {
			t.Fatal(err)
		}
		sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
		if len(sec) != 1 || !sec[0].AutoApproved || sec[0].HumanDecision != "reject" || sec[0].ResolvedAt == nil {
			t.Fatalf("telemetry=%v security = %+v", telemetryOn, sec)
		}
		assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
		if !ok || !assist.AutoApproved || assist.HumanDecision != "reject" || assist.ResolvedAt == nil {
			t.Fatalf("telemetry=%v asistente no refleja humano: %+v", telemetryOn, assist)
		}
		if !telemetryOn && (assist.Outcome != "" || assist.WaitMS != 0) {
			t.Fatalf("telemetry off asistente ganó métricas: %+v", assist)
		}
		got, _ := store.GetRun(ctx, run.ID)
		p := got.Steps[0].JevPermissions[0]
		if !p.AutoApproved || p.HumanDecision != "reject" || p.ResolvedAt == nil {
			t.Fatalf("telemetry=%v step = %+v", telemetryOn, p)
		}
		row, ok, _ := store.LookupLearningDecision(ctx, rec.ID)
		if !ok || !row.AutoApproved || !row.Applied {
			t.Fatalf("telemetry=%v learning perdió aplicado: %+v", telemetryOn, row)
		}
		if telemetryOn && row.HumanDecision != "reject" {
			t.Fatalf("learning humano = %+v", row)
		}
	}
}

func TestLateResolveAfterClearLearningDoesNotResurrectEvent(t *testing.T) {
	ctx, store, project, run := claimsFixStore(t, true)
	rec := claimsFixRecord("perm-late", "req-late", "ses-late")
	claimsFixLayers(t, ctx, store, project, run, rec)
	if _, err := store.OpenTelemetryEventID(ctx, TelemetryEvent{
		ProjectID: project.ID, RunID: run.ID, SessionID: rec.SessionID,
		Kind: "permission", RefID: rec.RequestID, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	owner := NewPermissionClaimOwner("human")
	if ok, err := store.ClaimPermissionReply(ctx, rec.SessionID, rec.RequestID, owner); err != nil || !ok {
		t.Fatalf("claim = %v %v", ok, err)
	}
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, rec.SessionID, rec.RequestID, owner); err != nil || !ok {
		t.Fatalf("complete = %v %v", ok, err)
	}
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID, "reject", true); err != nil {
		t.Fatal(err)
	}
	if events, _ := store.TelemetryEvents(ctx, project.ID, run.ID); len(events) != 0 {
		t.Fatalf("evento permission/human/reject resucitado: %+v", events)
	}
	if _, ok, _ := store.LookupLearningDecision(ctx, rec.ID); ok {
		t.Fatal("learning resucitado tras vaciado")
	}
	if sec, _ := store.SecurityPermissionAudits(ctx, project.ID); len(sec) != 0 {
		t.Fatalf("security resucitada tras vaciado: %+v", sec)
	}
	// A genuinely new human permission after the wipe still records its event.
	human := NewPermissionClaimOwner("human")
	if ok, err := store.ClaimPermissionReply(ctx, "ses-new", "req-new-after-clear", human); err != nil || !ok {
		t.Fatalf("claim nuevo = %v %v", ok, err)
	}
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, "ses-new", "req-new-after-clear", human); err != nil || !ok {
		t.Fatalf("complete nuevo = %v %v", ok, err)
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, "ses-new", "req-new-after-clear", "once", true); err != nil {
		t.Fatal(err)
	}
	events, _ := store.TelemetryEvents(ctx, project.ID, run.ID)
	if len(events) != 1 || events[0].Kind != "permission" || events[0].Actor != "human" || events[0].Decision != "once" {
		t.Fatalf("permiso nuevo post-vaciado sin evento: %+v", events)
	}
}

func TestHumanUncertainWithoutAuditSurvivesWipeAndResolveBarrier(t *testing.T) {
	ctx, store, project, run := claimsFixStore(t, true)
	owner := NewPermissionClaimOwner("human-run")
	if ok, err := store.ClaimPermissionReply(ctx, "ses-human", "req-human-uncertain", owner); err != nil || !ok {
		t.Fatalf("claim = %v %v", ok, err)
	}
	if err := store.MarkPermissionReplyUncertain(ctx, project.ID, run.ID, "ses-human", "req-human-uncertain"); err != nil {
		t.Fatal(err)
	}
	claimsFixExpireClaim(t, ctx, store, "ses-human", "req-human-uncertain")
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].ReplyState != PermissionReplyStateUncertain || sec[0].AutoApproved {
		t.Fatalf("traza humana incierta borrada: %+v", sec)
	}
	human := NewPermissionClaimOwner("human")
	if ok, err := store.ClaimPermissionReply(ctx, "ses-human", "req-human-uncertain", human); err != nil || !ok {
		t.Fatalf("takeover = %v %v", ok, err)
	}
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, "ses-human", "req-human-uncertain", human); err != nil || !ok {
		t.Fatalf("complete = %v %v", ok, err)
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, "ses-human", "req-human-uncertain", "reject", true); err != nil {
		t.Fatal(err)
	}
	sec, _ = store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].HumanDecision != "reject" || sec[0].ResolvedAt == nil {
		t.Fatalf("resolve humano incierto = %+v", sec)
	}
	if events, _ := store.TelemetryEvents(ctx, project.ID, run.ID); len(events) != 0 {
		t.Fatalf("evento resucitado: %+v", events)
	}
}

func TestGhostAutoApprovalReconciledOnOpen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetTelemetryPreference(ctx, true); err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	// Crash between audit and reply: expired claim, unresolved AutoApproved.
	ghost := claimsFixRecord("perm-ghost", "req-ghost", "ses-ghost")
	claimsFixLayers(t, ctx, store, project, run, ghost)
	owner := NewPermissionClaimOwner("runner")
	if ok, err := store.ClaimPermissionReply(ctx, ghost.SessionID, ghost.RequestID, owner); err != nil || !ok {
		t.Fatalf("claim ghost = %v %v", ok, err)
	}
	claimsFixExpireClaim(t, ctx, store, ghost.SessionID, ghost.RequestID)
	// Reply known applied: completed claim.
	done := claimsFixRecord("perm-done", "req-done", "ses-done")
	if err := store.SaveSecurityPermissionAudit(ctx, done, run.ID, run.Steps[0].ID, project.ID); err != nil {
		t.Fatal(err)
	}
	doneOwner := NewPermissionClaimOwner("runner")
	if ok, err := store.ClaimPermissionReply(ctx, done.SessionID, done.RequestID, doneOwner); err != nil || !ok {
		t.Fatalf("claim done = %v %v", ok, err)
	}
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, done.SessionID, done.RequestID, doneOwner); err != nil || !ok {
		t.Fatalf("complete done = %v %v", ok, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	byID := map[string]JevPermissionDecision{}
	for _, s := range sec {
		byID[s.ID] = s
	}
	if g := byID[ghost.ID]; !g.AutoApproved || g.ReplyState != PermissionReplyStateUncertain {
		t.Fatalf("ghost no reconciliado incierto: %+v", g)
	}
	if d := byID[done.ID]; !d.AutoApproved || d.ReplyState != PermissionReplyStateCompleted {
		t.Fatalf("aplicado real no reconciliado completado: %+v", d)
	}
	assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, ghost.RequestID)
	if !ok || !assist.AutoApproved || assist.ReplyState != PermissionReplyStateUncertain {
		t.Fatalf("asistente ghost = %+v ok=%v", assist, ok)
	}
	got, _ := store.GetRun(ctx, run.ID)
	if p := got.Steps[0].JevPermissions[0]; !p.AutoApproved || p.ReplyState != PermissionReplyStateUncertain {
		t.Fatalf("step ghost = %+v", p)
	}
	row, ok, _ := store.LookupLearningDecision(ctx, ghost.ID)
	if !ok || !row.AutoApproved || !row.Applied {
		t.Fatalf("learning ghost = %+v ok=%v", row, ok)
	}
	// Expired ghost claim was reaped: a human can now answer.
	if ok, err := store.ClaimPermissionReply(ctx, ghost.SessionID, ghost.RequestID, NewPermissionClaimOwner("human")); err != nil || !ok {
		t.Fatalf("humano no puede reclamar ghost: %v %v", ok, err)
	}
}

func TestGhostReconciliationLeavesFreshClaimAloneOnSecondOpen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	rec := claimsFixRecord("perm-live", "req-live", "ses-live")
	if err := store.SaveSecurityPermissionAudit(ctx, rec, "", "", project.ID); err != nil {
		t.Fatal(err)
	}
	owner := NewPermissionClaimOwner("runner")
	if ok, err := store.ClaimPermissionReply(ctx, rec.SessionID, rec.RequestID, owner); err != nil || !ok {
		t.Fatalf("claim vivo = %v %v", ok, err)
	}
	second, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	sec, _ := second.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || !sec[0].AutoApproved || sec[0].ReplyState != "" {
		t.Fatalf("segundo Open tocó reply en vuelo: %+v", sec)
	}
	if owned, err := store.PermissionClaimOwned(ctx, rec.SessionID, rec.RequestID, owner); err != nil || !owned {
		t.Fatalf("claim vivo robado: %v %v", owned, err)
	}
}

func TestLateAuditSaveDoesNotOverwriteHumanResolvedRecord(t *testing.T) {
	ctx, store, project, run := claimsFixStore(t, true)
	rec := claimsFixRecord("perm-late-save", "req-late-save", "ses-late-save")
	claimsFixLayers(t, ctx, store, project, run, rec)
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID, "reject", true); err != nil {
		t.Fatal(err)
	}
	// The original auto-approval attempt finally persists its stale audit.
	if err := store.SaveSecurityPermissionAudit(ctx, rec, run.ID, run.Steps[0].ID, project.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAssistantPermissionAudit(ctx, project.ID, rec); err != nil {
		t.Fatal(err)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].HumanDecision != "reject" || sec[0].ResolvedAt == nil || !sec[0].AutoApproved {
		t.Fatalf("save tardío pisó security resuelta: %+v", sec)
	}
	assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
	if !ok || assist.HumanDecision != "reject" || assist.ResolvedAt == nil || !assist.AutoApproved {
		t.Fatalf("save tardío pisó asistente resuelto: %+v", assist)
	}
}
