package planner

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

// Two permissions whose secret/path-like ids redact to the same placeholder
// coexist in every layer; resolve/uncertain/get/claim for one must never
// touch the other.
func TestCollidingPlaceholderIDsCoexistResolveUncertainGet(t *testing.T) {
	ctx, store, project, run := claimsFixStore(t, true)
	alice := claimsFixRecord("perm-alice", "req-/home/alice/aaa", "/home/alice/ses1")
	bob := claimsFixRecord("perm-bob", "req-/home/bob/bbb", "/home/bob/ses2")
	if RedactJevText(alice.RequestID) != RedactJevText(bob.RequestID) ||
		RedactJevText(alice.SessionID) != RedactJevText(bob.SessionID) {
		t.Fatalf("precondición: los ids deben colisionar al redactar: %q vs %q",
			RedactJevText(alice.RequestID), RedactJevText(bob.RequestID))
	}
	for _, rec := range []JevPermissionDecision{alice, bob} {
		if err := store.SaveSecurityPermissionAudit(ctx, rec, run.ID, run.Steps[0].ID, project.ID); err != nil {
			t.Fatal(err)
		}
		if err := store.SaveAssistantPermissionAudit(ctx, project.ID, rec); err != nil {
			t.Fatal(err)
		}
		if err := store.UpsertLearningDecision(ctx, learningFromPermission(project.ID, run.PlanID, run.ID, run.Steps[0].ID, rec)); err != nil {
			t.Fatal(err)
		}
		if _, err := store.OpenTelemetryEventID(ctx, TelemetryEvent{
			ProjectID: project.ID, RunID: run.ID, SessionID: rec.SessionID,
			Kind: "permission", RefID: rec.RequestID, CreatedAt: time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	step := run.Steps[0]
	step.JevPermissions = []JevPermissionDecision{alice, bob}
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	// Claims coexist: neither blocks the other.
	aliceOwner, bobOwner := NewPermissionClaimOwner("human"), NewPermissionClaimOwner("human")
	if ok, err := store.ClaimPermissionReply(ctx, alice.SessionID, alice.RequestID, aliceOwner); err != nil || !ok {
		t.Fatalf("claim alice = %v %v", ok, err)
	}
	if ok, err := store.ClaimPermissionReply(ctx, bob.SessionID, bob.RequestID, bobOwner); err != nil || !ok {
		t.Fatalf("claim bob bloqueado por alice colisionante = %v %v", ok, err)
	}
	// Get returns each one's own audit.
	for _, rec := range []JevPermissionDecision{alice, bob} {
		got, ok, err := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
		if err != nil || !ok || got.ID != rec.ID {
			t.Fatalf("GetAssistantPermissionAudit(%s) = %+v ok=%v err=%v", rec.ID, got, ok, err)
		}
	}
	// Resolve the older (alice) reject: bob must stay untouched everywhere.
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, alice.SessionID, alice.RequestID, "reject", true); err != nil {
		t.Fatal(err)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 2 {
		t.Fatalf("security rows = %d", len(sec))
	}
	for _, s := range sec {
		switch s.ID {
		case alice.ID:
			if s.HumanDecision != "reject" || s.ResolvedAt == nil {
				t.Fatalf("security alice no rechazada: %+v", s)
			}
		case bob.ID:
			if s.HumanDecision != "" || s.ResolvedAt != nil {
				t.Fatalf("security bob marcada por resolve de alice: %+v", s)
			}
		}
	}
	if got, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, bob.RequestID); !ok || got.HumanDecision != "" {
		t.Fatalf("asistente bob marcado por alice: %+v ok=%v", got, ok)
	}
	gotRun, _ := store.GetRun(ctx, run.ID)
	for _, p := range gotRun.Steps[0].JevPermissions {
		if p.ID == bob.ID && p.HumanDecision != "" {
			t.Fatalf("step bob marcado por alice: %+v", p)
		}
		if p.ID == alice.ID && p.HumanDecision != "reject" {
			t.Fatalf("step alice sin reject: %+v", p)
		}
	}
	if row, ok, _ := store.LookupLearningDecision(ctx, bob.ID); !ok || row.HumanDecision != "" {
		t.Fatalf("learning bob marcado por alice: %+v ok=%v", row, ok)
	}
	if row, ok, _ := store.LookupLearningDecision(ctx, alice.ID); !ok || row.HumanDecision != "reject" {
		t.Fatalf("learning alice sin reject: %+v ok=%v", row, ok)
	}
	events, _ := store.TelemetryEvents(ctx, project.ID, run.ID)
	resolvedEvents := 0
	for _, e := range events {
		if e.ResolvedAt != nil {
			resolvedEvents++
			if e.Decision != "reject" || e.RefHash != permissionRawIDHash(alice.RequestID) {
				t.Fatalf("evento resuelto no es el de alice: %+v", e)
			}
		}
	}
	if resolvedEvents != 1 {
		t.Fatalf("eventos resueltos = %d, esperaba 1 (solo alice)", resolvedEvents)
	}
	// Uncertain for bob stamps only bob; completing alice's claim does not
	// complete or block bob's.
	if err := store.MarkPermissionReplyUncertain(ctx, project.ID, run.ID, bob.SessionID, bob.RequestID); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, bob.RequestID); !ok || got.ReplyState != PermissionReplyStateUncertain {
		t.Fatalf("asistente bob no incierto: %+v ok=%v", got, ok)
	}
	if got, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, alice.RequestID); !ok || got.HumanDecision != "reject" || got.ReplyState == PermissionReplyStateUncertain {
		t.Fatalf("asistente alice tocado por uncertain de bob: %+v ok=%v", got, ok)
	}
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, alice.SessionID, alice.RequestID, aliceOwner); err != nil || !ok {
		t.Fatalf("complete alice = %v %v", ok, err)
	}
	if owned, err := store.PermissionClaimOwned(ctx, bob.SessionID, bob.RequestID, bobOwner); err != nil || !owned {
		t.Fatalf("claim bob afectado por complete de alice = %v %v", owned, err)
	}
	// Bob resolves once; alice keeps her reject.
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, bob.SessionID, bob.RequestID, "once", true); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, alice.RequestID); !ok || got.HumanDecision != "reject" {
		t.Fatalf("alice pisada por resolve de bob: %+v ok=%v", got, ok)
	}
	if got, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, bob.RequestID); !ok || got.HumanDecision != "once" {
		t.Fatalf("bob sin once: %+v ok=%v", got, ok)
	}
}

// A late second resolve with a different decision changes nothing in any
// layer; repeating the same decision is idempotent.
func TestDoubleResolveFirstHumanDecisionFinal(t *testing.T) {
	ctx, store, project, run := claimsFixStore(t, true)
	rec := claimsFixRecord("perm-double", "req-double", "ses-double")
	claimsFixLayers(t, ctx, store, project, run, rec)
	if _, err := store.OpenTelemetryEventID(ctx, TelemetryEvent{
		ProjectID: project.ID, RunID: run.ID, SessionID: rec.SessionID,
		Kind: "permission", RefID: rec.RequestID, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID, "reject", true); err != nil {
		t.Fatal(err)
	}
	secBefore, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(secBefore) != 1 || secBefore[0].ResolvedAt == nil {
		t.Fatalf("security tras reject: %+v", secBefore)
	}
	resolvedAt := *secBefore[0].ResolvedAt

	// Late once: nothing flips.
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID, "once", true); err != nil {
		t.Fatal(err)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].HumanDecision != "reject" || sec[0].ResolvedAt == nil || !sec[0].ResolvedAt.Equal(resolvedAt) {
		t.Fatalf("security pisada por doble resolve: %+v", sec)
	}
	if got, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID); !ok || got.HumanDecision != "reject" || got.ResolvedAt == nil || !got.ResolvedAt.Equal(resolvedAt) {
		t.Fatalf("asistente pisado por doble resolve: %+v ok=%v", got, ok)
	}
	gotRun, _ := store.GetRun(ctx, run.ID)
	if p := gotRun.Steps[0].JevPermissions[0]; p.HumanDecision != "reject" || p.ResolvedAt == nil || !p.ResolvedAt.Equal(resolvedAt) {
		t.Fatalf("step pisado por doble resolve: %+v", p)
	}
	if row, ok, _ := store.LookupLearningDecision(ctx, rec.ID); !ok || row.HumanDecision != "reject" || row.Outcome == JevOutcomeCorrect {
		t.Fatalf("learning pisado por doble resolve: %+v ok=%v", row, ok)
	}
	events, _ := store.TelemetryEvents(ctx, project.ID, run.ID)
	if len(events) != 1 || events[0].Decision != "reject" || events[0].ResolvedAt == nil {
		t.Fatalf("evento pisado por doble resolve: %+v", events)
	}
	// Same decision again: idempotent, original time kept, no new event.
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID, "reject", true); err != nil {
		t.Fatal(err)
	}
	sec, _ = store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || !sec[0].ResolvedAt.Equal(resolvedAt) {
		t.Fatalf("resolve idempotente movió resolved_at: %+v", sec)
	}
	events, _ = store.TelemetryEvents(ctx, project.ID, run.ID)
	if len(events) != 1 {
		t.Fatalf("resolve idempotente creó evento: %+v", events)
	}
	// Direct late saves with a different decision also cannot overwrite.
	late := rec
	late.HumanDecision = "once"
	lateAt := time.Now().UTC()
	late.ResolvedAt = &lateAt
	if err := store.SaveSecurityPermissionAudit(ctx, late, run.ID, run.Steps[0].ID, project.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAssistantPermissionAudit(ctx, project.ID, late); err != nil {
		t.Fatal(err)
	}
	step := gotRun.Steps[0]
	step.JevPermissions[0].HumanDecision = "once"
	step.JevPermissions[0].ResolvedAt = &lateAt
	if err := store.UpdateRunStep(ctx, step); err != nil {
		t.Fatal(err)
	}
	sec, _ = store.SecurityPermissionAudits(ctx, project.ID)
	if sec[0].HumanDecision != "reject" {
		t.Fatalf("SaveSecurity pisó la primera decisión: %+v", sec[0])
	}
	if got, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID); !ok || got.HumanDecision != "reject" {
		t.Fatalf("SaveAssistant pisó la primera decisión: %+v", got)
	}
	gotRun, _ = store.GetRun(ctx, run.ID)
	if p := gotRun.Steps[0].JevPermissions[0]; p.HumanDecision != "reject" {
		t.Fatalf("UpdateRunStep pisó la primera decisión: %+v", p)
	}
	// Learning upsert with a different human decision keeps the first.
	row := learningFromPermission(project.ID, run.PlanID, run.ID, run.Steps[0].ID, late)
	row.Outcome, row.OutcomeSource = JevOutcomeCorrect, JevOutcomeSourceHuman
	row.LabeledAt = &lateAt
	if err := store.UpsertLearningDecision(ctx, row); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := store.LookupLearningDecision(ctx, rec.ID); !ok || got.HumanDecision != "reject" {
		t.Fatalf("UpsertLearning pisó la primera decisión: %+v ok=%v", got, ok)
	}
}

// Legacy claims still carrying raw ids must not merge on Open: three
// colliding completed claims stay distinct and a fourth distinct id that
// redacts to the same placeholder can still claim.
func TestLegacyRawCollidingClaimsDoNotMergeOrBlockDistinct(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	nowRaw := stamp(time.Now().UTC())
	people := []struct{ session, request string }{
		{"/home/alice/ses1", "req-/home/alice/aaa"},
		{"/home/bob/ses2", "req-/home/bob/bbb"},
		{"/home/carol/ses3", "req-/home/carol/ccc"},
	}
	for _, person := range people {
		if _, err := store.db.ExecContext(ctx,
			`INSERT INTO permission_reply_claims(claim_key,owner,session_id,request_id,active,claimed_at,created_at) VALUES(?,?,?,?,0,?,?)`,
			person.session+"/"+person.request, NewPermissionClaimOwner("human"), person.session, person.request, nowRaw, nowRaw); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var count int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM permission_reply_claims`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("claims legacy crudos fusionados: %d filas, esperaba 3", count)
	}
	for _, person := range people {
		if ok, err := store.ClaimPermissionReply(ctx, person.session, person.request, NewPermissionClaimOwner("human")); err != nil || ok {
			t.Fatalf("claim completado %s no bloqueó duplicado = %v %v", person.request, ok, err)
		}
	}
	if ok, err := store.ClaimPermissionReply(ctx, "/home/dave/ses4", "req-/home/dave/ddd", NewPermissionClaimOwner("human")); err != nil || !ok {
		t.Fatalf("claim distinto colisionante bloqueado para siempre = %v %v", ok, err)
	}
}

// Legacy alias-only records (raw id irrecoverable) that collide are
// ambiguous: get/resolve fail closed without misattribution, uncertain
// creates its own strong trace, and an owned completion migrates the
// alias claim so distinct ids stop being blocked.
func TestLegacyAliasAmbiguousFailsClosedAndOwnedCompleteMigrates(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	aliceReq, aliceSes := "req-/home/alice/aaa", "/home/alice/ses1"
	bobReq, bobSes := "req-/home/bob/bbb", "/home/bob/ses2"
	redReq, redSes := RedactJevText(aliceReq), RedactJevText(aliceSes)
	if redReq != RedactJevText(bobReq) || redSes != RedactJevText(bobSes) {
		t.Fatal("precondición de colisión")
	}
	created := time.Now().UTC()
	for _, id := range []string{"perm-legacy-1", "perm-legacy-2"} {
		rec := JevPermissionDecision{
			ID: id, RequestID: redReq, SessionID: redSes, Risk: "low",
			Probability: 0.96, Threshold: 0.9, CreatedAt: created,
		}
		raw, _ := json.Marshal(rec)
		if _, err := store.db.ExecContext(ctx,
			`INSERT INTO assistant_permission_audits(id,project_id,session_id,record,created_at) VALUES(?,?,?,?,?)`,
			id, "p1", redSes, string(raw), stamp(created)); err != nil {
			t.Fatal(err)
		}
		secRaw, _ := encodeSecurityPermission(rec)
		if _, err := store.db.ExecContext(ctx,
			`INSERT INTO security_permission_audits(id,project_id,run_id,step_id,session_id,request_id,record,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			id, "p1", "", "", redSes, redReq, string(secRaw), stamp(created), stamp(created)); err != nil {
			t.Fatal(err)
		}
	}
	// Active legacy alias claim owned by a known token.
	owner := NewPermissionClaimOwner("human")
	aliasKey := permissionLegacyIDHash(aliceSes) + "/" + permissionLegacyIDHash(aliceReq)
	if _, err := store.db.ExecContext(ctx,
		`INSERT INTO permission_reply_claims(claim_key,owner,session_id,request_id,active,claimed_at,created_at) VALUES(?,?,?,?,1,?,?)`,
		aliasKey, permissionClaimOwnerHash(owner), permissionLegacyIDHash(aliceSes), permissionLegacyIDHash(aliceReq),
		stamp(created), stamp(created)); err != nil {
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

	// Ambiguous alias: get returns nothing, resolve mutates neither.
	if got, ok, err := store.GetAssistantPermissionAudit(ctx, "p1", aliceReq); err != nil || ok {
		t.Fatalf("get alias ambiguo devolvió %+v ok=%v err=%v", got, ok, err)
	}
	if err := store.ResolvePermissionDecision(ctx, "p1", "", aliceSes, aliceReq, "reject", true); err != nil {
		t.Fatal(err)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, "p1")
	if len(sec) != 2 {
		t.Fatalf("security legacy = %d filas", len(sec))
	}
	for _, s := range sec {
		if s.HumanDecision != "" || s.ResolvedAt != nil {
			t.Fatalf("resolve alias ambiguo marcó un registro: %+v", s)
		}
	}
	// The alias claim blocks a distinct colliding claim fail-closed while
	// it is active and unmigrated...
	if ok, err := store.ClaimPermissionReply(ctx, bobSes, bobReq, NewPermissionClaimOwner("human")); err != nil || ok {
		t.Fatalf("claim bob con alias activo = %v %v", ok, err)
	}
	// ...but the owner's completion with the raw ids migrates it to the
	// raw identity, after which bob can claim.
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, aliceSes, aliceReq, owner); err != nil || !ok {
		t.Fatalf("complete owned alias = %v %v", ok, err)
	}
	if ok, err := store.ClaimPermissionReply(ctx, bobSes, bobReq, NewPermissionClaimOwner("human")); err != nil || !ok {
		t.Fatalf("claim bob tras migración del alias = %v %v", ok, err)
	}
	if ok, err := store.ClaimPermissionReply(ctx, aliceSes, aliceReq, NewPermissionClaimOwner("human")); err != nil || ok {
		t.Fatalf("claim alice tras completado migrado = %v %v", ok, err)
	}
	// Uncertain creates a strong minimal trace instead of stamping an
	// ambiguous legacy row.
	if err := store.MarkPermissionReplyUncertain(ctx, "p1", "", aliceSes, aliceReq); err != nil {
		t.Fatal(err)
	}
	sec, _ = store.SecurityPermissionAudits(ctx, "p1")
	uncertainStrong := 0
	for _, s := range sec {
		if s.ID == "perm-legacy-1" || s.ID == "perm-legacy-2" {
			if s.ReplyState == PermissionReplyStateUncertain {
				t.Fatalf("uncertain marcó fila legacy ambigua: %+v", s)
			}
			continue
		}
		if s.ReplyState == PermissionReplyStateUncertain && s.RequestHash == permissionRawIDHash(aliceReq) {
			uncertainStrong++
		}
	}
	if uncertainStrong != 1 {
		t.Fatalf("traza uncertain fuerte = %d, esperaba 1 (sec=%+v)", uncertainStrong, sec)
	}
}

// Legacy audits still carrying raw colliding ids get distinct raw hashes
// on Open and resolve independently.
func TestLegacyRawCollidingAuditsResolveIndependently(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Now().UTC()
	alice := claimsFixRecord("perm-raw-alice", "req-/home/alice/aaa", "/home/alice/ses1")
	bob := claimsFixRecord("perm-raw-bob", "req-/home/bob/bbb", "/home/bob/ses2")
	for _, rec := range []JevPermissionDecision{alice, bob} {
		rec.CreatedAt = created
		rec.AutoApproved = false
		raw, _ := json.Marshal(rec)
		if _, err := store.db.ExecContext(ctx,
			`INSERT INTO assistant_permission_audits(id,project_id,session_id,record,created_at) VALUES(?,?,?,?,?)`,
			rec.ID, "p1", rec.SessionID, string(raw), stamp(created)); err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.ExecContext(ctx,
			`INSERT INTO security_permission_audits(id,project_id,run_id,step_id,session_id,request_id,record,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			rec.ID, "p1", "", "", rec.SessionID, rec.RequestID, string(raw), stamp(created), stamp(created)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, rec := range []JevPermissionDecision{alice, bob} {
		got, ok, err := store.GetAssistantPermissionAudit(ctx, "p1", rec.RequestID)
		if err != nil || !ok || got.ID != rec.ID {
			t.Fatalf("get legacy crudo %s = %+v ok=%v err=%v", rec.ID, got, ok, err)
		}
	}
	if err := store.ResolvePermissionDecision(ctx, "p1", "", alice.SessionID, alice.RequestID, "reject", true); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := store.GetAssistantPermissionAudit(ctx, "p1", bob.RequestID); !ok || got.HumanDecision != "" {
		t.Fatalf("bob legacy marcado por alice: %+v ok=%v", got, ok)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, "p1")
	for _, s := range sec {
		if s.ID == bob.ID && s.HumanDecision != "" {
			t.Fatalf("security bob legacy marcada por alice: %+v", s)
		}
		if s.ID == alice.ID && s.HumanDecision != "reject" {
			t.Fatalf("security alice legacy sin reject: %+v", s)
		}
	}
}
