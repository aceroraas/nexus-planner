package planner

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// Item 1: secret/path-like session+request ids are stored redacted in every
// layer, so MarkPermissionReplyUncertain / ResolvePermissionDecision /
// GetAssistantPermissionAudit called with the raw ids must still hit the
// original trace (ambiguous reply, human lease takeover, Vaciar, reject),
// with telemetry on and off.
func TestSecretPathIDsAmbiguousHumanLeaseClearResolveRejectOnOff(t *testing.T) {
	for _, telemetryOn := range []bool{true, false} {
		t.Run(fmt.Sprintf("telemetry=%v", telemetryOn), func(t *testing.T) {
			ctx, store, project, run := claimsFixStore(t, telemetryOn)

			// Phase A: ambiguous human reply + reject without a wipe; step
			// and learning must reflect the reject.
			rec := claimsFixRecord("perm-secret-a", "req-/home/alice/resolve-secret", "/home/alice/resolve-session")
			claimsFixLayers(t, ctx, store, project, run, rec)
			if telemetryOn {
				if _, err := store.OpenTelemetryEventID(ctx, TelemetryEvent{
					ProjectID: project.ID, RunID: run.ID, SessionID: rec.SessionID,
					Kind: "permission", RefID: rec.RequestID, CreatedAt: time.Now().UTC(),
				}); err != nil {
					t.Fatal(err)
				}
			}
			owner := NewPermissionClaimOwner("runner")
			if ok, err := store.ClaimPermissionReply(ctx, rec.SessionID, rec.RequestID, owner); err != nil || !ok {
				t.Fatalf("claim = %v %v", ok, err)
			}
			if assist, ok, err := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID); err != nil || !ok || !assist.AutoApproved {
				t.Fatalf("GetAssistantPermissionAudit crudo = %+v ok=%v err=%v", assist, ok, err)
			}
			if err := store.MarkPermissionReplyUncertain(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID); err != nil {
				t.Fatal(err)
			}
			sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
			if len(sec) != 1 || sec[0].ID != rec.ID || !sec[0].AutoApproved || sec[0].ReplyState != PermissionReplyStateUncertain {
				t.Fatalf("uncertain crudo creó segunda fila o no marcó la original: %+v", sec)
			}
			assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
			if !ok || assist.ReplyState != PermissionReplyStateUncertain || !assist.AutoApproved {
				t.Fatalf("asistente no marcado incierto con id crudo: %+v ok=%v", assist, ok)
			}
			got, _ := store.GetRun(ctx, run.ID)
			if p := got.Steps[0].JevPermissions[0]; p.ReplyState != PermissionReplyStateUncertain || !p.AutoApproved {
				t.Fatalf("step no marcado incierto con id crudo: %+v", p)
			}
			if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID, "reject", telemetryOn); err != nil {
				t.Fatal(err)
			}
			sec, _ = store.SecurityPermissionAudits(ctx, project.ID)
			if len(sec) != 1 || sec[0].ID != rec.ID || !sec[0].AutoApproved || sec[0].HumanDecision != "reject" || sec[0].ResolvedAt == nil || sec[0].ReplyState != PermissionReplyStateUncertain {
				t.Fatalf("security no refleja reject crudo: %+v", sec)
			}
			assist, ok, _ = store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
			if !ok || !assist.AutoApproved || assist.HumanDecision != "reject" || assist.ResolvedAt == nil {
				t.Fatalf("asistente no refleja reject crudo: %+v ok=%v", assist, ok)
			}
			got, _ = store.GetRun(ctx, run.ID)
			if p := got.Steps[0].JevPermissions[0]; !p.AutoApproved || p.HumanDecision != "reject" || p.ResolvedAt == nil {
				t.Fatalf("step no refleja reject crudo: %+v", p)
			}
			row, ok, _ := store.LookupLearningDecision(ctx, rec.ID)
			if !ok || !row.AutoApproved || !row.Applied {
				t.Fatalf("learning perdió aplicado: %+v ok=%v", row, ok)
			}
			if telemetryOn && row.HumanDecision != "reject" {
				t.Fatalf("learning no refleja reject: %+v", row)
			}
			if telemetryOn {
				events, _ := store.TelemetryEvents(ctx, project.ID, run.ID)
				if len(events) != 1 || events[0].Actor != "human" || events[0].Decision != "reject" || events[0].ResolvedAt == nil {
					t.Fatalf("evento no resuelto con id crudo: %+v", events)
				}
			}

			// Phase B: ambiguous reply, lease expiry, Vaciar aprendizaje,
			// human takeover + reject. The original uncertain trace must
			// survive the wipe and be the one resolved; nothing resurrects.
			rec2 := claimsFixRecord("perm-secret-b", "req-/home/alice/resolve-secret-2", "/home/alice/resolve-session-2")
			claimsFixLayers(t, ctx, store, project, run, rec2)
			// Both secret ids redact to the same placeholder, so they share
			// one claim identity; expire phase A's claim before re-claiming.
			claimsFixExpireClaim(t, ctx, store, rec.SessionID, rec.RequestID)
			owner2 := NewPermissionClaimOwner("runner")
			if ok, err := store.ClaimPermissionReply(ctx, rec2.SessionID, rec2.RequestID, owner2); err != nil || !ok {
				t.Fatalf("claim B = %v %v", ok, err)
			}
			if err := store.MarkPermissionReplyUncertain(ctx, project.ID, run.ID, rec2.SessionID, rec2.RequestID); err != nil {
				t.Fatal(err)
			}
			claimsFixExpireClaim(t, ctx, store, rec2.SessionID, rec2.RequestID)
			if err := store.ClearLearning(ctx); err != nil {
				t.Fatal(err)
			}
			sec, _ = store.SecurityPermissionAudits(ctx, project.ID)
			if len(sec) != 1 || sec[0].ID != rec2.ID || !sec[0].AutoApproved || sec[0].ReplyState != PermissionReplyStateUncertain {
				t.Fatalf("vaciado borró la traza incierta original: %+v", sec)
			}
			assist, ok, _ = store.GetAssistantPermissionAudit(ctx, project.ID, rec2.RequestID)
			if !ok || !assist.AutoApproved || assist.ReplyState != PermissionReplyStateUncertain {
				t.Fatalf("vaciado borró asistente incierto: %+v ok=%v", assist, ok)
			}
			human := NewPermissionClaimOwner("human")
			if ok, err := store.ClaimPermissionReply(ctx, rec2.SessionID, rec2.RequestID, human); err != nil || !ok {
				t.Fatalf("takeover humano tras lease = %v %v", ok, err)
			}
			if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, rec2.SessionID, rec2.RequestID, human); err != nil || !ok {
				t.Fatalf("complete humano = %v %v", ok, err)
			}
			if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, rec2.SessionID, rec2.RequestID, "reject", telemetryOn); err != nil {
				t.Fatal(err)
			}
			sec, _ = store.SecurityPermissionAudits(ctx, project.ID)
			if len(sec) != 1 || sec[0].ID != rec2.ID || !sec[0].AutoApproved || sec[0].HumanDecision != "reject" || sec[0].ResolvedAt == nil {
				t.Fatalf("resolve crudo tras vaciado no cerró la traza original: %+v", sec)
			}
			assist, ok, _ = store.GetAssistantPermissionAudit(ctx, project.ID, rec2.RequestID)
			if !ok || !assist.AutoApproved || assist.HumanDecision != "reject" || assist.ResolvedAt == nil {
				t.Fatalf("asistente tras vaciado no refleja reject: %+v ok=%v", assist, ok)
			}
			if events, _ := store.TelemetryEvents(ctx, project.ID, run.ID); len(events) != 0 {
				t.Fatalf("resolve tras vaciado resucitó evento: %+v", events)
			}
			if _, ok, _ := store.LookupLearningDecision(ctx, rec2.ID); ok {
				t.Fatal("resolve tras vaciado resucitó learning")
			}
		})
	}
}

// Item 3: a late uncertain mark after a definitive 400 rollback must not
// overwrite not_applied, degrade completed, or re-apply learning.
func TestLateUncertainAfterDefinitive400DoesNotResurrectLearning(t *testing.T) {
	for _, route := range []string{"runner", "assistant"} {
		t.Run(route, func(t *testing.T) {
			ctx, store, project, run := claimsFixStore(t, true)
			rec := claimsFixRecord("perm-late-uncertain", "req-late-uncertain", "ses-late-uncertain")
			claimsFixLayers(t, ctx, store, project, run, rec)
			owner := NewPermissionClaimOwner(route)
			if ok, err := store.ClaimPermissionReply(ctx, rec.SessionID, rec.RequestID, owner); err != nil || !ok {
				t.Fatalf("claim = %v %v", ok, err)
			}
			rollback := rec
			rollback.AutoApproved = false
			rollback.Fallback = true
			rollback.FallbackReason = "400"
			if route == "runner" {
				if _, _, err := store.RollbackPermissionAutoApproval(ctx, rollback, run.ID, run.Steps[0].ID, rec.SessionID, rec.RequestID, owner); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := store.RollbackAssistantPermissionAutoApproval(ctx, rollback, rec.SessionID, rec.RequestID, owner); err != nil {
					t.Fatal(err)
				}
			}
			row, ok, _ := store.LookupLearningDecision(ctx, rec.ID)
			if !ok || row.AutoApproved || row.Applied {
				t.Fatalf("learning tras 400 = %+v ok=%v", row, ok)
			}
			// Late ambiguous mark from the original attempt.
			uncertain := rec
			uncertain.SkippedReason = "respuesta incierta tardía"
			if err := store.MarkPermissionAutoApprovalUncertain(ctx, uncertain, run.ID, run.Steps[0].ID); err != nil {
				t.Fatal(err)
			}
			if err := store.MarkPermissionReplyUncertain(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID); err != nil {
				t.Fatal(err)
			}
			sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
			if len(sec) != 1 || sec[0].AutoApproved || sec[0].ReplyState != PermissionReplyStateNotApplied {
				t.Fatalf("uncertain tardío pisó not_applied en security: %+v", sec)
			}
			assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
			if !ok || assist.AutoApproved || assist.ReplyState != PermissionReplyStateNotApplied {
				t.Fatalf("uncertain tardío pisó not_applied en asistente: %+v ok=%v", assist, ok)
			}
			got, _ := store.GetRun(ctx, run.ID)
			if p := got.Steps[0].JevPermissions[0]; p.AutoApproved || p.ReplyState != PermissionReplyStateNotApplied {
				t.Fatalf("uncertain tardío pisó not_applied en step: %+v", p)
			}
			row, ok, _ = store.LookupLearningDecision(ctx, rec.ID)
			if !ok || row.AutoApproved || row.Applied {
				t.Fatalf("uncertain tardío resucitó learning aplicado: %+v ok=%v", row, ok)
			}
		})
	}

	// Completed must not degrade to uncertain either.
	ctx, store, project, run := claimsFixStore(t, true)
	rec := claimsFixRecord("perm-completed", "req-completed", "ses-completed")
	claimsFixLayers(t, ctx, store, project, run, rec)
	if err := store.MarkPermissionAutoApprovalCompleted(ctx, rec, run.ID, run.Steps[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkPermissionAutoApprovalUncertain(ctx, rec, run.ID, run.Steps[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkPermissionReplyUncertain(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID); err != nil {
		t.Fatal(err)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || !sec[0].AutoApproved || sec[0].ReplyState != PermissionReplyStateCompleted {
		t.Fatalf("uncertain tardío degradó completed en security: %+v", sec)
	}
	assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
	if !ok || assist.ReplyState != PermissionReplyStateCompleted {
		t.Fatalf("uncertain tardío degradó completed en asistente: %+v ok=%v", assist, ok)
	}
	got, _ := store.GetRun(ctx, run.ID)
	if p := got.Steps[0].JevPermissions[0]; p.ReplyState != PermissionReplyStateCompleted {
		t.Fatalf("uncertain tardío degradó completed en step: %+v", p)
	}
	row, ok, _ := store.LookupLearningDecision(ctx, rec.ID)
	if !ok || !row.AutoApproved || !row.Applied {
		t.Fatalf("learning completed perdió aplicado: %+v ok=%v", row, ok)
	}
}

// Item 4: human/resolved present only in the security or assistant JSON
// (columns empty) blocks both rollbacks without touching step or learning.
func TestRollbackHumanOnlyInJSONLeavesStepAndLearning(t *testing.T) {
	for _, humanLayer := range []string{"security", "assistant"} {
		for _, route := range []string{"runner", "assistant"} {
			t.Run(humanLayer+"/"+route, func(t *testing.T) {
				ctx, store, project, run := claimsFixStore(t, true)
				rec := claimsFixRecord("perm-json-human", "req-json-human", "ses-json-human")
				claimsFixLayers(t, ctx, store, project, run, rec)
				resolved := time.Now().UTC()
				humanRec := rec
				humanRec.HumanDecision = "reject"
				humanRec.ResolvedAt = &resolved
				if humanLayer == "security" {
					raw, err := encodeSecurityPermission(humanRec)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := store.db.ExecContext(ctx, `UPDATE security_permission_audits SET record=?, human_decision='', resolved_at=NULL WHERE id=?`,
						string(raw), rec.ID); err != nil {
						t.Fatal(err)
					}
				} else {
					raw, err := json.Marshal(sanitizePermissionDecision(humanRec))
					if err != nil {
						t.Fatal(err)
					}
					if _, err := store.db.ExecContext(ctx, `UPDATE assistant_permission_audits SET record=? WHERE id=?`,
						string(raw), rec.ID); err != nil {
						t.Fatal(err)
					}
				}
				rollback := rec
				rollback.AutoApproved = false
				rollback.Fallback = true
				rollback.FallbackReason = "400"
				if route == "runner" {
					secChanged, stepChanged, err := store.RollbackPermissionAutoApproval(ctx, rollback, run.ID, run.Steps[0].ID, rec.SessionID, rec.RequestID, "")
					if err != nil || secChanged || stepChanged {
						t.Fatalf("rollback runner con humano en JSON %s = %v %v %v", humanLayer, secChanged, stepChanged, err)
					}
				} else {
					changed, err := store.RollbackAssistantPermissionAutoApproval(ctx, rollback, rec.SessionID, rec.RequestID, "")
					if err != nil || changed {
						t.Fatalf("rollback asistente con humano en JSON %s = %v %v", humanLayer, changed, err)
					}
				}
				got, _ := store.GetRun(ctx, run.ID)
				if p := got.Steps[0].JevPermissions[0]; !p.AutoApproved || p.ReplyState == PermissionReplyStateNotApplied {
					t.Fatalf("rollback limpió step pese a humano en JSON %s: %+v", humanLayer, p)
				}
				row, ok, _ := store.LookupLearningDecision(ctx, rec.ID)
				if !ok || !row.AutoApproved || !row.Applied {
					t.Fatalf("rollback limpió learning pese a humano en JSON %s: %+v ok=%v", humanLayer, row, ok)
				}
				sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
				if len(sec) != 1 || !sec[0].AutoApproved || sec[0].ReplyState == PermissionReplyStateNotApplied {
					t.Fatalf("rollback tocó security pese a humano en JSON %s: %+v", humanLayer, sec)
				}
				assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
				if !ok || !assist.AutoApproved || assist.ReplyState == PermissionReplyStateNotApplied {
					t.Fatalf("rollback tocó asistente pese a humano en JSON %s: %+v ok=%v", humanLayer, assist, ok)
				}
			})
		}
	}
}

// Item 5: after Vaciar, an expired claim that was deleted and re-claimed by
// a human must not resurrect event/learning for the pre-wipe permission,
// while a genuinely new permission (new request, or same ids with a
// post-wipe audit/step) still records.
func TestLateResolveAfterClearWithReclaimedExpiredClaimDoesNotResurrect(t *testing.T) {
	ctx, store, project, run := claimsFixStore(t, true)
	rec := claimsFixRecord("perm-reclaim", "req-reclaim", "ses-reclaim")
	claimsFixLayers(t, ctx, store, project, run, rec)
	if _, err := store.OpenTelemetryEventID(ctx, TelemetryEvent{
		ProjectID: project.ID, RunID: run.ID, SessionID: rec.SessionID,
		Kind: "permission", RefID: rec.RequestID, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	owner := NewPermissionClaimOwner("runner")
	if ok, err := store.ClaimPermissionReply(ctx, rec.SessionID, rec.RequestID, owner); err != nil || !ok {
		t.Fatalf("claim = %v %v", ok, err)
	}
	claimsFixExpireClaim(t, ctx, store, rec.SessionID, rec.RequestID)
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	// Human re-claims the same (pre-wipe) permission after the wipe.
	human := NewPermissionClaimOwner("human")
	if ok, err := store.ClaimPermissionReply(ctx, rec.SessionID, rec.RequestID, human); err != nil || !ok {
		t.Fatalf("re-claim humano = %v %v", ok, err)
	}
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, rec.SessionID, rec.RequestID, human); err != nil || !ok {
		t.Fatalf("complete humano = %v %v", ok, err)
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID, "reject", true); err != nil {
		t.Fatal(err)
	}
	if events, _ := store.TelemetryEvents(ctx, project.ID, run.ID); len(events) != 0 {
		t.Fatalf("resolve tardío con re-claim resucitó evento: %+v", events)
	}
	if _, ok, _ := store.LookupLearningDecision(ctx, rec.ID); ok {
		t.Fatal("resolve tardío con re-claim resucitó learning")
	}
	if sec, _ := store.SecurityPermissionAudits(ctx, project.ID); len(sec) != 0 {
		t.Fatalf("resolve tardío con re-claim resucitó security: %+v", sec)
	}

	// Genuinely new human permission after the wipe still records its event.
	human2 := NewPermissionClaimOwner("human")
	if ok, err := store.ClaimPermissionReply(ctx, "ses-new2", "req-new2-after-clear", human2); err != nil || !ok {
		t.Fatalf("claim nuevo = %v %v", ok, err)
	}
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, "ses-new2", "req-new2-after-clear", human2); err != nil || !ok {
		t.Fatalf("complete nuevo = %v %v", ok, err)
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, "ses-new2", "req-new2-after-clear", "once", true); err != nil {
		t.Fatal(err)
	}
	events, _ := store.TelemetryEvents(ctx, project.ID, run.ID)
	if len(events) != 1 || events[0].Kind != "permission" || events[0].Actor != "human" || events[0].Decision != "once" {
		t.Fatalf("permiso nuevo post-vaciado sin evento: %+v", events)
	}

	// Same session/request ids but a genuinely new post-wipe audit/step
	// still records event + learning.
	recNew := claimsFixRecord("perm-reclaim-new", rec.RequestID, rec.SessionID)
	recNew.CreatedAt = time.Now().UTC()
	claimsFixLayers(t, ctx, store, project, run, recNew)
	if _, err := store.OpenTelemetryEventID(ctx, TelemetryEvent{
		ProjectID: project.ID, RunID: run.ID, SessionID: recNew.SessionID,
		Kind: "permission", RefID: recNew.RequestID, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ResolvePermissionDecision(ctx, project.ID, run.ID, recNew.SessionID, recNew.RequestID, "reject", true); err != nil {
		t.Fatal(err)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].ID != recNew.ID || sec[0].HumanDecision != "reject" {
		t.Fatalf("permiso nuevo con mismos ids no registró security: %+v", sec)
	}
	row, ok, _ := store.LookupLearningDecision(ctx, recNew.ID)
	if !ok || row.HumanDecision != "reject" {
		t.Fatalf("permiso nuevo con mismos ids no registró learning: %+v ok=%v", row, ok)
	}
	events, _ = store.TelemetryEvents(ctx, project.ID, run.ID)
	found := false
	for _, e := range events {
		if e.RefID == recNew.RequestID && e.Decision == "reject" && e.ResolvedAt != nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("permiso nuevo con mismos ids no registró evento: %+v", events)
	}
}

// Item 6: human decision present only in the security columns must be
// fused into the record on ghost reconciliation (assistant/step not marked
// uncertain) and overlaid when reading the security layer.
func TestGhostHumanOnlyInSecurityColumnsReconciledOnOpen(t *testing.T) {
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
	rec := claimsFixRecord("perm-col-human", "req-col-human", "ses-col-human")
	claimsFixLayers(t, ctx, store, project, run, rec)
	resolved := time.Now().UTC()
	if _, err := store.db.ExecContext(ctx, `UPDATE security_permission_audits SET human_decision='reject', resolved_at=? WHERE id=?`,
		stamp(resolved), rec.ID); err != nil {
		t.Fatal(err)
	}
	// Reading security overlays the columns even before reconciliation.
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].HumanDecision != "reject" || sec[0].ResolvedAt == nil {
		t.Fatalf("lectura security perdió human_decision de columnas: %+v", sec)
	}
	// A late uncertain mark must not stamp the resolved permission.
	if err := store.MarkPermissionReplyUncertain(ctx, project.ID, run.ID, rec.SessionID, rec.RequestID); err != nil {
		t.Fatal(err)
	}
	assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
	if !ok || assist.ReplyState == PermissionReplyStateUncertain {
		t.Fatalf("uncertain marcó asistente resuelto por columnas: %+v ok=%v", assist, ok)
	}
	got, _ := store.GetRun(ctx, run.ID)
	if p := got.Steps[0].JevPermissions[0]; p.ReplyState == PermissionReplyStateUncertain {
		t.Fatalf("uncertain marcó step resuelto por columnas: %+v", p)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sec, _ = store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || !sec[0].AutoApproved || sec[0].HumanDecision != "reject" || sec[0].ResolvedAt == nil || sec[0].ReplyState == PermissionReplyStateUncertain {
		t.Fatalf("ghost con humano en columnas no reconciliado en security: %+v", sec)
	}
	assist, ok, _ = store.GetAssistantPermissionAudit(ctx, project.ID, rec.RequestID)
	if !ok || assist.ReplyState == PermissionReplyStateUncertain || assist.HumanDecision != "reject" || assist.ResolvedAt == nil {
		t.Fatalf("ghost con humano en columnas: asistente = %+v ok=%v", assist, ok)
	}
	got, _ = store.GetRun(ctx, run.ID)
	if p := got.Steps[0].JevPermissions[0]; p.ReplyState == PermissionReplyStateUncertain || p.HumanDecision != "reject" || p.ResolvedAt == nil {
		t.Fatalf("ghost con humano en columnas: step = %+v", p)
	}
}

// Item 7: ClearTelemetryRecords and PurgeOldTelemetry (age + row cap) must
// exempt unresolved uncertain assistant/security audits.
func TestClearAndPurgeExemptUncertainUnresolved(t *testing.T) {
	ctx, store, project, run := claimsFixStore(t, true)
	uncertain := claimsFixRecord("perm-keep-uncertain", "req-keep-uncertain", "ses-keep")
	uncertain.ReplyState = PermissionReplyStateUncertain
	claimsFixLayers(t, ctx, store, project, run, uncertain)
	normal := claimsFixRecord("perm-drop-normal", "req-drop-normal", "ses-drop")
	if err := store.SaveAssistantPermissionAudit(ctx, project.ID, normal); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSecurityPermissionAudit(ctx, normal, run.ID, run.Steps[0].ID, project.ID); err != nil {
		t.Fatal(err)
	}
	resolvedUncertain := claimsFixRecord("perm-drop-resolved", "req-drop-resolved", "ses-drop-resolved")
	resolvedUncertain.ReplyState = PermissionReplyStateUncertain
	resolvedAt := time.Now().UTC()
	resolvedUncertain.HumanDecision = "reject"
	resolvedUncertain.ResolvedAt = &resolvedAt
	if err := store.SaveAssistantPermissionAudit(ctx, project.ID, resolvedUncertain); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSecurityPermissionAudit(ctx, resolvedUncertain, run.ID, run.Steps[0].ID, project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE security_permission_audits SET human_decision='reject', resolved_at=? WHERE id=?`,
		stamp(resolvedAt), resolvedUncertain.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := store.ClearTelemetryRecords(ctx); err != nil {
		t.Fatal(err)
	}
	assist, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, uncertain.RequestID)
	if !ok || assist.ReplyState != PermissionReplyStateUncertain {
		t.Fatalf("ClearTelemetryRecords borró asistente uncertain sin resolver: %+v ok=%v", assist, ok)
	}
	if _, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, normal.RequestID); ok {
		t.Fatal("ClearTelemetryRecords no borró asistente normal")
	}
	if _, ok, _ := store.GetAssistantPermissionAudit(ctx, project.ID, resolvedUncertain.RequestID); ok {
		t.Fatal("ClearTelemetryRecords no borró asistente uncertain resuelto")
	}

	// Age purge: make every audit old; only the unresolved uncertain
	// security+assistant rows survive.
	old := time.Now().UTC().Add(-400 * 24 * time.Hour)
	if _, err := store.db.ExecContext(ctx, `UPDATE security_permission_audits SET created_at=?`, stamp(old)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE assistant_permission_audits SET created_at=?`, stamp(old)); err != nil {
		t.Fatal(err)
	}
	purged, err := store.PurgeOldTelemetry(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := store.SecurityPermissionAudits(ctx, project.ID)
	if len(sec) != 1 || sec[0].ID != uncertain.ID || sec[0].ReplyState != PermissionReplyStateUncertain {
		t.Fatalf("purga por edad borró security uncertain o dejó otros: %+v purged=%+v", sec, purged)
	}
	assist, ok, _ = store.GetAssistantPermissionAudit(ctx, project.ID, uncertain.RequestID)
	if !ok || assist.ReplyState != PermissionReplyStateUncertain {
		t.Fatalf("purga por edad borró asistente uncertain: %+v ok=%v purged=%+v", assist, ok, purged)
	}
}

// Item 7 (cap): the row cap deletes the oldest deletable rows and skips
// unresolved uncertain rows even when they are the oldest.
func TestPurgeCapExemptsUncertainUnresolved(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	nowTime := time.Now().UTC()
	uncertainRaw, err := json.Marshal(JevPermissionDecision{
		ID: "cap-uncertain", RequestID: "req-cap-uncertain", SessionID: "ses-cap",
		AutoApproved: true, ReplyState: PermissionReplyStateUncertain, CreatedAt: nowTime.Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	normalRaw, err := json.Marshal(JevPermissionDecision{
		ID: "cap-normal", RequestID: "req-cap-normal", SessionID: "ses-cap", CreatedAt: nowTime,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Oldest row in each table is the unresolved uncertain one; fill the
	// rest up to cap+1 with normal rows via a recursive CTE.
	if _, err := store.db.ExecContext(ctx, `INSERT INTO security_permission_audits(id,project_id,run_id,step_id,session_id,request_id,record,created_at,updated_at)
		VALUES('cap-uncertain','p1','','','ses-cap','req-cap-uncertain',?,?,?)`,
		string(uncertainRaw), stamp(nowTime.Add(-time.Hour)), stamp(nowTime)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO assistant_permission_audits(id,project_id,session_id,record,created_at)
		VALUES('cap-uncertain','p1','ses-cap',?,?)`,
		string(uncertainRaw), stamp(nowTime.Add(-time.Hour))); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"security_permission_audits", "assistant_permission_audits"} {
		var query string
		if table == "security_permission_audits" {
			query = `WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < ?)
				INSERT INTO security_permission_audits(id,project_id,run_id,step_id,session_id,request_id,record,created_at,updated_at)
				SELECT 'cap-sec-' || n, 'p1', '', '', 'ses-cap', 'req-cap-' || n, ?, ?, ? FROM seq`
			if _, err := store.db.ExecContext(ctx, query, TelemetryMaxSecurityRows, string(normalRaw), stamp(nowTime), stamp(nowTime)); err != nil {
				t.Fatal(err)
			}
		} else {
			query = `WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < ?)
				INSERT INTO assistant_permission_audits(id,project_id,session_id,record,created_at)
				SELECT 'cap-assist-' || n, 'p1', 'ses-cap', ?, ? FROM seq`
			if _, err := store.db.ExecContext(ctx, query, TelemetryMaxSecurityRows, string(normalRaw), stamp(nowTime)); err != nil {
				t.Fatal(err)
			}
		}
	}
	purged, err := store.PurgeOldTelemetry(ctx, nowTime)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"security_permission_audits", "assistant_permission_audits"} {
		var count, kept int
		if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE id='cap-uncertain'`).Scan(&kept); err != nil {
			t.Fatal(err)
		}
		if kept != 1 {
			t.Fatalf("cap borró uncertain sin resolver en %s (purged=%+v)", table, purged)
		}
		if count != TelemetryMaxSecurityRows {
			t.Fatalf("cap dejó %d filas en %s, quería %d (purged=%+v)", count, table, TelemetryMaxSecurityRows, purged)
		}
	}
}

// Item 1 (LIKE): wildcard characters in a request id must not match a
// different assistant audit.
func TestGetAssistantPermissionAuditEscapesLikeWildcards(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	other := claimsFixRecord("perm-like-other", "reqAxBx", "ses-like")
	other.CreatedAt = time.Now().UTC().Add(time.Hour) // latest: unescaped LIKE would hit this first
	if err := store.SaveAssistantPermissionAudit(ctx, "p1", other); err != nil {
		t.Fatal(err)
	}
	want := claimsFixRecord("perm-like-want", "req_%_x", "ses-like")
	if err := store.SaveAssistantPermissionAudit(ctx, "p1", want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.GetAssistantPermissionAudit(ctx, "p1", "req_%_x")
	if err != nil || !ok || got.ID != want.ID || got.RequestID != want.RequestID {
		t.Fatalf("LIKE sin escapar matcheó otro request: %+v ok=%v err=%v", got, ok, err)
	}
	if _, ok, err := store.GetAssistantPermissionAudit(ctx, "p1", "req_%_y"); err != nil || ok {
		t.Fatalf("LIKE matcheó request inexistente: ok=%v err=%v", ok, err)
	}
}
