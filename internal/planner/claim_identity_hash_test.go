package planner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Secret/path-like session and request ids and the random owner token must
// never be stored raw in permission_reply_claims, while renew, takeover,
// rollback blocking, origin lookup and owned completion keep working with
// the original values.
func TestClaimSecretIDsAndOwnerHashedInDB(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sessionID := "/home/alice/private/session-secret"
	requestID := "req-/home/alice/private/request-secret"
	owner := NewPermissionClaimOwner("runner")
	if ok, err := store.ClaimPermissionReply(ctx, sessionID, requestID, owner); err != nil || !ok {
		t.Fatalf("claim = %v %v", ok, err)
	}
	var dump string
	if err := store.db.QueryRowContext(ctx,
		`SELECT claim_key || '|' || owner || '|' || session_id || '|' || request_id FROM permission_reply_claims`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"alice", "session-secret", "request-secret", owner} {
		if strings.Contains(dump, raw) {
			t.Fatalf("claim guardó crudo %q: %s", raw, dump)
		}
	}
	// Owner comparison still works through the hash; the raw token is not
	// handed back by PermissionClaimState.
	stateOwner, active, expired, err := store.PermissionClaimState(ctx, sessionID, requestID)
	if err != nil || !active || expired || stateOwner == "" || stateOwner == owner {
		t.Fatalf("state = owner=%q active=%v expired=%v err=%v", stateOwner, active, expired, err)
	}
	if owned, err := store.PermissionClaimOwned(ctx, sessionID, requestID, owner); err != nil || !owned {
		t.Fatalf("owned propio = %v %v", owned, err)
	}
	if ok, err := store.RenewPermissionReplyClaim(ctx, sessionID, requestID, owner); err != nil || !ok {
		t.Fatalf("renew propio = %v %v", ok, err)
	}
	if ok, err := store.RenewPermissionReplyClaim(ctx, sessionID, requestID, NewPermissionClaimOwner("human")); err != nil || ok {
		t.Fatalf("renew ajeno = %v %v", ok, err)
	}
	// Origin lookup (resolve path) finds the claim by original ids, also
	// with an empty session.
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := permissionClaimOriginTx(ctx, tx, sessionID, requestID); !ok {
		t.Fatal("origin con sesión no encontró el claim")
	}
	if _, ok := permissionClaimOriginTx(ctx, tx, "", requestID); !ok {
		t.Fatal("origin sin sesión no encontró el claim")
	}
	// Rollback blocking compares owners through the hash.
	if blocked, err := permissionRollbackBlockedTx(ctx, tx, sessionID, requestID, owner); err != nil || blocked {
		t.Fatalf("rollback propio bloqueado = %v %v", blocked, err)
	}
	if blocked, err := permissionRollbackBlockedTx(ctx, tx, sessionID, requestID, ""); err != nil || !blocked {
		t.Fatalf("rollback sin owner no bloqueado = %v %v", blocked, err)
	}
	_ = tx.Rollback()

	// Takeover after expiry: the stale owner can no longer renew or
	// complete, the new owner can.
	claimsFixExpireClaim(t, ctx, store, sessionID, requestID)
	human := NewPermissionClaimOwner("human")
	if ok, err := store.ClaimPermissionReply(ctx, sessionID, requestID, human); err != nil || !ok {
		t.Fatalf("takeover = %v %v", ok, err)
	}
	if ok, err := store.RenewPermissionReplyClaim(ctx, sessionID, requestID, owner); err != nil || ok {
		t.Fatalf("renew del dueño anterior tras takeover = %v %v", ok, err)
	}
	tx, err = store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if blocked, err := permissionRollbackBlockedTx(ctx, tx, sessionID, requestID, owner); err != nil || !blocked {
		t.Fatalf("rollback del dueño anterior no bloqueado = %v %v", blocked, err)
	}
	if blocked, err := permissionRollbackBlockedTx(ctx, tx, sessionID, requestID, human); err != nil || blocked {
		t.Fatalf("rollback del takeover bloqueado = %v %v", blocked, err)
	}
	_ = tx.Rollback()
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, sessionID, requestID, owner); err != nil || ok {
		t.Fatalf("complete del dueño anterior = %v %v", ok, err)
	}
	if ok, err := store.MarkPermissionReplyCompletedOwned(ctx, sessionID, requestID, human); err != nil || !ok {
		t.Fatalf("complete del takeover = %v %v", ok, err)
	}
	if ok, err := store.ClaimPermissionReply(ctx, sessionID, requestID, NewPermissionClaimOwner("human")); err != nil || ok {
		t.Fatalf("claim tras completado = %v %v", ok, err)
	}
}

// A legacy claim stored raw, and one already redacted by an earlier
// sanitize, must both match future lookups with the original ids after
// Open rewrites them to the hashed canonical form.
func TestLegacyClaimRawAndRedactedMatchAfterOpen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	nowRaw := stamp(time.Now().UTC())
	rawSession := "/home/alice/legacy-session"
	rawRequest := "req-legacy-/home/alice/legacy-request"
	rawOwner := NewPermissionClaimOwner("runner")
	// Raw legacy row, completed: must keep blocking duplicates.
	if _, err := store.db.ExecContext(ctx,
		`INSERT INTO permission_reply_claims(claim_key,owner,session_id,request_id,active,claimed_at,created_at) VALUES(?,?,?,?,0,?,?)`,
		rawSession+"/"+rawRequest, rawOwner, rawSession, rawRequest, nowRaw, nowRaw); err != nil {
		t.Fatal(err)
	}
	// Already-redacted legacy row, active: the original owner must still
	// be able to renew it after Open.
	redSession := "/home/alice/redacted-session"
	redRequest := "req-redacted-/home/alice/redacted-request"
	redOwner := "human-/home/alice/owner-secret"
	if _, err := store.db.ExecContext(ctx,
		`INSERT INTO permission_reply_claims(claim_key,owner,session_id,request_id,active,claimed_at,created_at) VALUES(?,?,?,?,1,?,?)`,
		RedactJevText(redSession)+"/"+RedactJevText(redRequest), RedactJevText(redOwner),
		RedactJevText(redSession), RedactJevText(redRequest), nowRaw, nowRaw); err != nil {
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
	rows, err := store.db.QueryContext(ctx,
		`SELECT claim_key || '|' || owner || '|' || session_id || '|' || request_id FROM permission_reply_claims`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var dump string
		if err := rows.Scan(&dump); err != nil {
			t.Fatal(err)
		}
		for _, raw := range []string{"alice", "legacy-session", "legacy-request", "owner-secret", rawOwner} {
			if strings.Contains(dump, raw) {
				t.Fatalf("claim legacy conservó crudo %q: %s", raw, dump)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.ClaimPermissionReply(ctx, rawSession, rawRequest, NewPermissionClaimOwner("human")); err != nil || ok {
		t.Fatalf("claim legacy completado no bloqueó duplicado = %v %v", ok, err)
	}
	if ok, err := store.RenewPermissionReplyClaim(ctx, redSession, redRequest, redOwner); err != nil || !ok {
		t.Fatalf("renew legacy redactado con owner original = %v %v", ok, err)
	}
	if ok, err := store.ClaimPermissionReply(ctx, redSession, redRequest, NewPermissionClaimOwner("human")); err != nil || ok {
		t.Fatalf("claim legacy activo redactado no bloqueó = %v %v", ok, err)
	}
	// Reopening again is idempotent: canonical rows stay canonical and
	// keep matching.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if ok, err := store.RenewPermissionReplyClaim(ctx, redSession, redRequest, redOwner); err != nil || !ok {
		t.Fatalf("renew tras segundo Open = %v %v", ok, err)
	}
	if ok, err := store.ClaimPermissionReply(ctx, rawSession, rawRequest, NewPermissionClaimOwner("human")); err != nil || ok {
		t.Fatalf("completado tras segundo Open no bloqueó = %v %v", ok, err)
	}
}

// Clear (Vaciar aprendizaje) must preserve the audit of a secret-id
// permission whose claim is still active, matching the hashed claim
// against the redacted audit ids.
func TestClearPreservesSecretIDActiveClaimAudit(t *testing.T) {
	ctx, store, project, run := claimsFixStore(t, true)
	rec := claimsFixRecord("perm-secret-clear", "req-/home/alice/clear-request", "/home/alice/clear-session")
	claimsFixLayers(t, ctx, store, project, run, rec)
	owner := NewPermissionClaimOwner("runner")
	if ok, err := store.ClaimPermissionReply(ctx, rec.SessionID, rec.RequestID, owner); err != nil || !ok {
		t.Fatalf("claim = %v %v", ok, err)
	}
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	sec, err := store.SecurityPermissionAudits(ctx, project.ID)
	if err != nil || len(sec) != 1 {
		t.Fatalf("clear borró auditoría con claim activo secreto: %+v err=%v", sec, err)
	}
	if owned, err := store.PermissionClaimOwned(ctx, rec.SessionID, rec.RequestID, owner); err != nil || !owned {
		t.Fatalf("claim activo tras clear = %v %v", owned, err)
	}
}
