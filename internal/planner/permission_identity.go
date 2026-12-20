package planner

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Permission identity: session/request ids are stored redacted in every
// audit layer, and distinct secret/path-like ids can redact to the same
// placeholder (e.g. req-/home/alice/aaa and req-/home/bob/bbb). Matching
// layers by the redacted form alone therefore misattributes one permission
// to another. Identity is instead the hash of the RAW id ("h2:"), stamped
// on the record (SessionHash/RequestHash) and on hash columns before the
// ids are redacted, so colliding placeholders stay distinct everywhere:
// claims, security/assistant audits, embedded step records, telemetry
// events, learning (via the chosen record id) and clear tombstones.
//
// Legacy rows written before raw hashes existed only carry the redacted
// form. Their identity is the legacy alias hash of the redacted form
// ("h1:", the pre-existing claim hash). Alias matching is a read/migration
// fallback only: it is used when no raw-hash candidate exists, and when
// several distinct legacy records alias-match the same lookup the raw id
// is irrecoverable, so callers fail closed (no layer is mutated / no
// record is returned) instead of guessing which permission it was. The
// one deliberate exception is the duplicate-reply claim guard: a completed
// legacy alias claim keeps blocking (fail-closed) until an owned
// completion/renewal with the raw ids migrates it to the raw identity,
// because allowing a second reply to an already-answered permission is
// worse than blocking a distinct one whose raw id was lost.
const (
	permissionRawHashPrefix    = "h2:"
	permissionLegacyHashPrefix = "h1:"
)

func permissionHashOf(prefix, value string) string {
	sum := sha256.Sum256([]byte(value))
	return prefix + hex.EncodeToString(sum[:])
}

func isPermissionIDHash(value string) bool {
	return isPermissionClaimHash(value, permissionRawHashPrefix) ||
		isPermissionClaimHash(value, permissionLegacyHashPrefix)
}

// permissionIDHasPlaceholder reports whether an id already went through
// redaction and lost its raw form.
func permissionIDHasPlaceholder(id string) bool {
	return strings.Contains(id, "[REDACTADO]")
}

// permissionRawIDHash is the strong identity of one raw id. An id that is
// already a hash keeps it; an id that already carries a redaction
// placeholder has no recoverable raw form, so it degrades to the legacy
// alias instead of pretending the placeholder is the raw id.
func permissionRawIDHash(id string) string {
	id = strings.TrimSpace(id)
	if isPermissionIDHash(id) {
		return id
	}
	if permissionIDHasPlaceholder(id) {
		return permissionLegacyIDHash(id)
	}
	return permissionHashOf(permissionRawHashPrefix, id)
}

// permissionLegacyIDHash is the alias identity: hash of the redacted form,
// exactly what pre-h2 claims/tombstones stored.
func permissionLegacyIDHash(id string) string {
	id = strings.TrimSpace(id)
	if isPermissionIDHash(id) {
		return id
	}
	return permissionHashOf(permissionLegacyHashPrefix, RedactJevText(id))
}

// permissionIdentity is one permission's identity in every form a layer
// might carry it: raw hash, legacy alias and redacted text.
type permissionIdentity struct {
	sessionHash, requestHash   string
	sessionAlias, requestAlias string
	sessionRedacted            string
	requestRedacted            string
	hasSession                 bool
}

func permissionIdentityFromRaw(sessionID, requestID string) permissionIdentity {
	sessionID, requestID = strings.TrimSpace(sessionID), strings.TrimSpace(requestID)
	return permissionIdentity{
		sessionHash:     permissionRawIDHash(sessionID),
		requestHash:     permissionRawIDHash(requestID),
		sessionAlias:    permissionLegacyIDHash(sessionID),
		requestAlias:    permissionLegacyIDHash(requestID),
		sessionRedacted: RedactJevText(sessionID),
		requestRedacted: RedactJevText(requestID),
		hasSession:      sessionID != "",
	}
}

// effectiveIDHash resolves the identity hash of a stored record field: the
// stamped hash when present, otherwise derived from the stored id (raw or
// normal ids hash strong; placeholder ids degrade to the alias).
func effectiveIDHash(id, stamped string) string {
	if isPermissionIDHash(strings.TrimSpace(stamped)) {
		return strings.TrimSpace(stamped)
	}
	if strings.TrimSpace(id) == "" {
		return ""
	}
	return permissionRawIDHash(id)
}

// permissionIdentityFromRecord builds the identity a stored record carries.
func permissionIdentityFromRecord(rec JevPermissionDecision) permissionIdentity {
	sessionHash := effectiveIDHash(rec.SessionID, rec.SessionHash)
	if sessionHash == "" {
		sessionHash = permissionRawIDHash("")
	}
	requestHash := effectiveIDHash(rec.RequestID, rec.RequestHash)
	if requestHash == "" {
		requestHash = permissionRawIDHash("")
	}
	return permissionIdentity{
		sessionHash:     sessionHash,
		requestHash:     requestHash,
		sessionAlias:    permissionLegacyIDHash(rec.SessionID),
		requestAlias:    permissionLegacyIDHash(rec.RequestID),
		sessionRedacted: RedactJevText(rec.SessionID),
		requestRedacted: RedactJevText(rec.RequestID),
		hasSession:      strings.TrimSpace(rec.SessionID) != "" || rec.SessionHash != "",
	}
}

// stampPermissionIdentity fills SessionHash/RequestHash from the ids as
// they are right now. Callers must stamp BEFORE sanitizing/redacting, while
// the raw ids are still available; an already-stamped hash is never
// recomputed from a redacted id.
func stampPermissionIdentity(rec *JevPermissionDecision) {
	if rec == nil {
		return
	}
	if !isPermissionIDHash(rec.SessionHash) && strings.TrimSpace(rec.SessionID) != "" {
		rec.SessionHash = permissionRawIDHash(rec.SessionID)
	}
	if !isPermissionIDHash(rec.RequestHash) && strings.TrimSpace(rec.RequestID) != "" {
		rec.RequestHash = permissionRawIDHash(rec.RequestID)
	}
}

// Match strengths between a lookup identity and a stored record.
const (
	permissionMatchNone   = 0
	permissionMatchAlias  = 1 // legacy redacted-form match; may collide
	permissionMatchStrong = 2 // raw-hash match; distinct ids never collide
)

// matchPart compares one identity part (session or request). When both
// sides carry a raw hash, equality decides and a mismatch vetoes the
// match even if the redacted forms collide. Alias hashes only match the
// other side's alias.
func matchPart(targetHash, targetAlias, targetRedacted string, rec JevPermissionDecision, session bool) int {
	var recHash, recAlias, recRedacted string
	if session {
		recHash = effectiveIDHash(rec.SessionID, rec.SessionHash)
		recAlias = permissionLegacyIDHash(rec.SessionID)
		recRedacted = RedactJevText(rec.SessionID)
	} else {
		recHash = effectiveIDHash(rec.RequestID, rec.RequestHash)
		recAlias = permissionLegacyIDHash(rec.RequestID)
		recRedacted = RedactJevText(rec.RequestID)
	}
	targetStrong := isPermissionClaimHash(targetHash, permissionRawHashPrefix)
	recStrong := isPermissionClaimHash(recHash, permissionRawHashPrefix)
	switch {
	case targetStrong && recStrong:
		if targetHash == recHash {
			return permissionMatchStrong
		}
		return permissionMatchNone
	case targetStrong && recHash != "":
		// Stored legacy alias vs raw lookup.
		if recHash == targetAlias {
			return permissionMatchAlias
		}
		return permissionMatchNone
	case recStrong && targetHash != "":
		// Lookup only knows the alias (redacted input) vs stored raw hash:
		// compare through the record's alias.
		if targetHash == recAlias {
			return permissionMatchAlias
		}
		return permissionMatchNone
	case targetHash != "" && recHash != "":
		if targetHash == recHash {
			return permissionMatchAlias
		}
		return permissionMatchNone
	default:
		if targetRedacted != "" && targetRedacted == recRedacted {
			return permissionMatchAlias
		}
		return permissionMatchNone
	}
}

// matchRecord reports how strongly this lookup identity matches a stored
// record. A session the record does not carry is a wildcard at alias
// strength (legacy rows without session), never strong.
func (id permissionIdentity) matchRecord(rec JevPermissionDecision) int {
	strength := matchPart(id.requestHash, id.requestAlias, id.requestRedacted, rec, false)
	if strength == permissionMatchNone {
		return permissionMatchNone
	}
	if !id.hasSession {
		return strength
	}
	if strings.TrimSpace(rec.SessionID) == "" && rec.SessionHash == "" {
		if strength > permissionMatchAlias {
			return permissionMatchAlias
		}
		return strength
	}
	sessionStrength := matchPart(id.sessionHash, id.sessionAlias, id.sessionRedacted, rec, true)
	if sessionStrength == permissionMatchNone {
		return permissionMatchNone
	}
	if sessionStrength < strength {
		return sessionStrength
	}
	return strength
}

// claimKeys returns the claim/tombstone keys for this identity: the raw
// key first, then the legacy alias key when it differs.
func (id permissionIdentity) claimKeys() []string {
	raw := id.sessionHash + "/" + id.requestHash
	alias := id.sessionAlias + "/" + id.requestAlias
	if raw == alias {
		return []string{raw}
	}
	return []string{raw, alias}
}

// recordClaimKeys returns the keys under which a stored record's claim or
// tombstone may live (its stamped identity plus its alias).
func recordClaimKeys(rec JevPermissionDecision) []string {
	return permissionIdentityFromRecord(rec).claimKeys()
}

// permissionIdentityFromRecordAndRaw merges a record's stamped identity
// with raw caller ids: strong stamped hashes win, raw ids supply the
// alias/redacted forms and any part the record does not carry.
func permissionIdentityFromRecordAndRaw(rec JevPermissionDecision, sessionID, requestID string) permissionIdentity {
	if strings.TrimSpace(sessionID) == "" {
		sessionID = rec.SessionID
	}
	if strings.TrimSpace(requestID) == "" {
		requestID = rec.RequestID
	}
	id := permissionIdentityFromRaw(sessionID, requestID)
	if isPermissionClaimHash(rec.SessionHash, permissionRawHashPrefix) {
		id.sessionHash = rec.SessionHash
		id.hasSession = true
	}
	if isPermissionClaimHash(rec.RequestHash, permissionRawHashPrefix) {
		id.requestHash = rec.RequestHash
	}
	return id
}

// PermissionRawIDHash exposes the raw-id identity hash for callers that
// match in-memory records against stored (redacted, hash-stamped) ones.
func PermissionRawIDHash(id string) string {
	return permissionRawIDHash(id)
}
