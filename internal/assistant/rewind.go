package assistant

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

const (
	rewindTimeout            = 15 * time.Second
	localOnlyReconcileWindow = 5 * time.Minute
	localOnlyReconcileSkew   = time.Second
)

var (
	errSessionBusy    = errors.New("sesión de opencode ocupada")
	errSessionPending = errors.New("sesión de opencode con pedido pendiente")
	// errRewindVerifyTransient marks a verification failure that may heal on
	// retry (5xx/network/timeout, busy/pending session). The persisted intent
	// must survive it: dropping it after the external commit applied would
	// leave Nexus intact with no way to retry the finalize.
	errRewindVerifyTransient = errors.New("verificación del rebobinado transitoria")
)

// transientVerifyError classifies a client error during rewind verification:
// 5xx and status-less failures (network/timeout) are transient; a definitive
// 4xx is not.
func transientVerifyError(err error) error {
	if err == nil {
		return nil
	}
	if status, ok := opencode.HTTPStatus(err); ok && status < 500 {
		return err
	}
	return fmt.Errorf("%w: %v", errRewindVerifyTransient, err)
}

func isTransientVerifyError(err error) bool {
	return errors.Is(err, errRewindVerifyTransient) ||
		errors.Is(err, errSessionBusy) || errors.Is(err, errSessionPending)
}

func uuidString() string { return uuid.NewString() }

func encodeStoredPage(page *PageContext) string {
	if page == nil {
		return ""
	}
	raw, _ := json.Marshal(page)
	return string(raw)
}

func decodeStoredPage(raw string, fallback *PageContext) *PageContext {
	raw = strings.TrimSpace(raw)
	if raw != "" {
		var page PageContext
		if json.Unmarshal([]byte(raw), &page) == nil {
			return normalizePageContext(&page)
		}
	}
	return normalizePageContext(fallback)
}

func (s *Service) ensureSessionIdle(ctx context.Context, sessionID string) error {
	if s.client == nil {
		return opencode.ErrUnavailable
	}
	active, err := s.client.ActiveSessions(ctx)
	if err != nil {
		// Fail closed: an unknown active-state (including 404) must not be
		// treated as an idle session.
		return fmt.Errorf("%w: no pude verificar si la sesión está ocupada: %w", ErrRewindBoundary, transientVerifyError(err))
	}
	if active[sessionID] {
		return fmt.Errorf("%w: la sesión de opencode está ocupada por un turno externo: %w", ErrRewindBoundary, errSessionBusy)
	}
	perms, err := s.client.Permissions(ctx, "")
	if err != nil {
		// A 404 from the permission endpoint is also fail-closed: it may mean
		// the session/server changed, not that there are no pending permissions.
		return fmt.Errorf("%w: no pude verificar permisos pendientes: %w", ErrRewindBoundary, transientVerifyError(err))
	}
	for _, item := range perms {
		if item.SessionID == sessionID {
			return fmt.Errorf("%w: la sesión tiene un permiso pendiente: %w", ErrRewindBoundary, errSessionPending)
		}
	}
	forms, err := s.client.Forms(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("%w: no pude verificar formularios pendientes: %w", ErrRewindBoundary, transientVerifyError(err))
	}
	if len(forms) > 0 {
		return fmt.Errorf("%w: la sesión tiene un formulario pendiente: %w", ErrRewindBoundary, errSessionPending)
	}
	return nil
}

// rewindBoundaryExists reports whether boundaryID is still present in opencode.
func (s *Service) rewindBoundaryExists(ctx context.Context, sessionID, boundaryID string) (bool, error) {
	callCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
	defer cancel()
	_, err := s.client.Message(callCtx, sessionID, boundaryID)
	if err == nil {
		return true, nil
	}
	if isNotFoundError(err) {
		return false, nil
	}
	return false, err
}

// rewindBoundaryApplied reports whether the opencode commit already removed
// the boundary message (possibly after a lost HTTP response or daemon crash).
func (s *Service) rewindBoundaryApplied(ctx context.Context, sessionID, boundaryID string) (bool, error) {
	exists, err := s.rewindBoundaryExists(ctx, sessionID, boundaryID)
	if err != nil {
		return false, err
	}
	return !exists, nil
}

func (s *Service) newestUserMessage(ctx context.Context, sessionID string) (opencode.Message, bool, error) {
	callCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
	defer cancel()
	msgs, err := s.client.UserMessages(callCtx, sessionID, 500)
	if err != nil {
		return opencode.Message{}, false, err
	}
	// UserMessages returns the list in opencode's order (newest first). Trust
	// that order instead of comparing timestamps: a newer external turn with a
	// missing/zero clock or an older clock must never be hidden by an older
	// linked boundary that happens to have a larger timestamp.
	for _, msg := range msgs {
		if msg.Type != "" && msg.Type != "user" {
			continue
		}
		return msg, true, nil
	}
	return opencode.Message{}, false, nil
}

func (s *Service) verifyRewindStillLatest(ctx context.Context, sessionID, boundaryID string) error {
	latest, ok, err := s.newestUserMessage(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("%w: no pude verificar el último turno de opencode: %w", ErrRewindBoundary, transientVerifyError(err))
	}
	if !ok || latest.ID != boundaryID {
		return fmt.Errorf("%w: el último turno de opencode cambió; no se revierte un turno externo", ErrRewindBoundary)
	}
	return nil
}

// verifyRewindStillCurrent re-checks both session idle state and the latest
// turn right before every revert stage/commit, closing the verify→commit gap.
func (s *Service) verifyRewindStillCurrent(ctx context.Context, sessionID, boundaryID string) error {
	if err := s.ensureSessionIdle(ctx, sessionID); err != nil {
		return err
	}
	return s.verifyRewindStillLatest(ctx, sessionID, boundaryID)
}

func (s *Service) verifyRewindCommitted(ctx context.Context, rw planner.GlobalAssistantRewind, target planner.AssistantMessage) error {
	if err := s.ensureSessionIdle(ctx, rw.SessionID); err != nil {
		return err
	}
	return s.verifyRewindBoundaryGone(ctx, rw, target)
}

// localPreviousOpencodeID returns the opencode id of the Nexus user turn
// right before target, when linked. It identifies the legitimate prior turn
// for intents persisted before PreviousID existed.
func (s *Service) localPreviousOpencodeID(ctx context.Context, target planner.AssistantMessage) string {
	msgs, err := s.store.ListGlobalAssistantMessages(ctx, 200)
	if err != nil {
		return ""
	}
	previous := ""
	for _, msg := range msgs {
		if msg.ID == target.ID {
			return previous
		}
		if msg.Role == "user" {
			previous = strings.TrimSpace(msg.OpencodeMessageID)
		}
	}
	return ""
}

func (s *Service) verifyRewindBoundaryGone(ctx context.Context, rw planner.GlobalAssistantRewind, target planner.AssistantMessage) error {
	latest, ok, err := s.newestUserMessage(ctx, rw.SessionID)
	if err != nil {
		return fmt.Errorf("%w: no pude verificar el último turno tras el revert: %w", ErrRewindBoundary, transientVerifyError(err))
	}
	if !ok {
		if strings.TrimSpace(rw.PreviousID) != "" {
			return fmt.Errorf("%w: el turno previo esperado ya no está en opencode", ErrRewindBoundary)
		}
		return nil
	}
	if latest.ID == rw.BoundaryID {
		return fmt.Errorf("%w: el boundary %s sigue presente en opencode", ErrRewindBoundary, rw.BoundaryID)
	}
	// Identity first: the remaining newest turn must be exactly the prior
	// turn captured before the commit (or the linked prior Nexus turn). A
	// legitimate prior turn <1s older than the target shares its second
	// timestamp and must not block finalize forever.
	expectedPrevious := strings.TrimSpace(rw.PreviousID)
	if expectedPrevious == "" {
		expectedPrevious = s.localPreviousOpencodeID(ctx, target)
	}
	if expectedPrevious != "" {
		if latest.ID == expectedPrevious {
			return nil
		}
		return fmt.Errorf("%w: queda un turno de opencode distinto del previo esperado", ErrRewindBoundary)
	}
	created := opencodeMessageTime(latest.Time.Created)
	if created.IsZero() || target.CreatedAt.IsZero() {
		// Without timestamps we cannot prove the remaining turn predates the
		// staged boundary; fail closed rather than finalize over a newer turn.
		return fmt.Errorf("%w: no pude verificar la antigüedad del último turno tras el revert", ErrRewindBoundary)
	}
	// If the boundary is gone because the commit already applied, any
	// remaining turn must be older than the target. A newer/equal turn means
	// an external turn appeared after the intent was staged.
	cutoff := target.CreatedAt.Add(-localOnlyReconcileSkew)
	if !created.Before(cutoff) {
		return fmt.Errorf("%w: queda un turno de opencode más nuevo que el turno a rebobinar", ErrRewindBoundary)
	}
	return nil
}

// dropPendingRewindIntent deletes a corrupt intent. It clears the staged
// revert only when clearOwnStaged proves the boundary is ours; a foreign
// boundary must never cancel someone else's legitimate staged revert.
func (s *Service) dropPendingRewindIntent(rw planner.GlobalAssistantRewind, clearOwnStaged bool) error {
	if clearOwnStaged {
		if sid := strings.TrimSpace(rw.SessionID); sid != "" {
			s.clearStagedRevert(sid, strings.TrimSpace(rw.BoundaryID))
		}
	}
	_ = s.store.DeleteGlobalAssistantRewind(context.Background(), strings.TrimSpace(rw.TargetID))
	return fmt.Errorf("%w: intento de rebobinado incompleto o corrupto", ErrRewindBoundary)
}

// validatePendingRewindIntent ties a persisted intent to the current target,
// current global session and exact opencode boundary before any external call.
// A corrupt/foreign intent must never commit a revert in another session or
// over an unrelated opencode turn.
func (s *Service) validatePendingRewindIntent(ctx context.Context, rw planner.GlobalAssistantRewind, target planner.AssistantMessage) error {
	sessionID := strings.TrimSpace(rw.SessionID)
	currentSession, err := s.store.GlobalAssistantSession(ctx)
	if err != nil {
		return err
	}
	sessionMatches := sessionID != "" && sessionID == strings.TrimSpace(currentSession)
	boundary := strings.TrimSpace(rw.BoundaryID)
	linked := strings.TrimSpace(target.OpencodeMessageID)
	ownBoundary := linked != "" && boundary == linked
	if strings.TrimSpace(rw.TargetID) == "" || sessionID == "" || boundary == "" ||
		(rw.Action != "undo" && rw.Action != "resend") ||
		target.ID == "" || target.ID != strings.TrimSpace(rw.TargetID) || target.Role != "user" {
		// Only a boundary proven to be the target's own may clear a
		// staged revert; a corrupt intent with a foreign boundary must
		// not cancel someone else's staged revert.
		return s.dropPendingRewindIntent(rw, sessionMatches && ownBoundary)
	}
	if !sessionMatches {
		return s.dropPendingRewindIntent(rw, false)
	}
	if linked != "" && boundary != linked {
		// Foreign boundary: drop without touching opencode at all.
		return s.dropPendingRewindIntent(rw, false)
	}
	if previous := strings.TrimSpace(rw.PreviousID); previous != "" &&
		(previous == boundary || previous == strings.TrimSpace(rw.TargetID)) {
		return s.dropPendingRewindIntent(rw, ownBoundary)
	}
	if strings.TrimSpace(rw.PageJSON) != "" {
		var page PageContext
		if json.Unmarshal([]byte(rw.PageJSON), &page) != nil {
			return s.dropPendingRewindIntent(rw, ownBoundary)
		}
	}
	if rw.Action == "undo" {
		if strings.TrimSpace(rw.ReplacementID) != "" || strings.TrimSpace(rw.ReplacementText) != "" {
			return s.dropPendingRewindIntent(rw, ownBoundary)
		}
	}
	if rw.Action == "resend" {
		replacementID := strings.TrimSpace(rw.ReplacementID)
		if replacementID == "" ||
			replacementID == strings.TrimSpace(rw.TargetID) ||
			replacementID == boundary ||
			replacementID == sessionID ||
			strings.TrimSpace(rw.ReplacementText) == "" ||
			strings.TrimSpace(rw.ReplacementText) != strings.TrimSpace(target.Content) {
			return s.dropPendingRewindIntent(rw, ownBoundary)
		}
		// A replacement id colliding with an existing chat message would
		// only fail at finalize, after the external revert already
		// committed. Reject it here, before touching opencode.
		if _, err := s.store.GetGlobalAssistantMessage(ctx, replacementID); err == nil {
			return s.dropPendingRewindIntent(rw, ownBoundary)
		} else if !errors.Is(err, planner.ErrNotFound) {
			return err
		}
	}
	if ownBoundary {
		return nil
	}
	// Legacy targets predate the stored opencode message id. Verify the
	// persisted boundary still belongs to this target's prompt and window.
	callCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
	msg, msgErr := s.client.Message(callCtx, sessionID, boundary)
	cancel()
	if msgErr != nil {
		if isNotFoundError(msgErr) {
			return nil
		}
		return fmt.Errorf("%w: no pude verificar el boundary del intento pendiente: %w", ErrRewindBoundary, transientVerifyError(msgErr))
	}
	if (msg.ID != "" && msg.ID != boundary) || (msg.Type != "" && msg.Type != "user") {
		return s.dropPendingRewindIntent(rw, false)
	}
	suffix := "\nMensaje de la persona:\n" + strings.TrimSpace(target.Content)
	if !strings.HasSuffix(msg.Text, suffix) ||
		!withinLocalOnlyWindow(target.CreatedAt, opencodeMessageTime(msg.Time.Created)) {
		return s.dropPendingRewindIntent(rw, false)
	}
	attachmentsOK, matchErr := s.localOnlyAttachmentsMatch(target, msg)
	if matchErr != nil {
		return matchErr
	}
	if !attachmentsOK {
		return s.dropPendingRewindIntent(rw, false)
	}
	return nil
}

// abandonPendingRewind decides the intent's fate after a failed resolve:
// transient verification failures preserve it for retry; definitive failures
// clear only our own staged revert and drop the intent so it cannot block
// the chat forever.
func (s *Service) abandonPendingRewind(rw planner.GlobalAssistantRewind, err error) error {
	if isTransientVerifyError(err) {
		return err
	}
	s.clearStagedRevert(strings.TrimSpace(rw.SessionID), strings.TrimSpace(rw.BoundaryID))
	_ = s.store.DeleteGlobalAssistantRewind(context.Background(), rw.TargetID)
	return err
}

func (s *Service) verifyPendingRewindCommit(ctx context.Context, rw planner.GlobalAssistantRewind, target planner.AssistantMessage) error {
	if err := s.verifyRewindCommitted(ctx, rw, target); err != nil {
		// Post-commit verification: a transient 500 here must not delete
		// the intent while local history is still intact, or the retry
		// that would finalize it becomes impossible.
		return s.abandonPendingRewind(rw, err)
	}
	return nil
}

func (s *Service) resolvePendingRewindExternal(ctx context.Context, rw planner.GlobalAssistantRewind, target planner.AssistantMessage) error {
	if err := s.validatePendingRewindIntent(ctx, rw, target); err != nil {
		return err
	}
	sessionID := strings.TrimSpace(rw.SessionID)
	boundary := strings.TrimSpace(rw.BoundaryID)
	if err := s.ensureSessionIdle(ctx, sessionID); err != nil {
		return err
	}
	exists, err := s.rewindBoundaryExists(ctx, sessionID, boundary)
	if err != nil {
		return fmt.Errorf("%w: no pude verificar el revert de opencode: %w", ErrRewindBoundary, transientVerifyError(err))
	}
	if !exists {
		// The boundary may be absent because the commit was applied or because
		// another turn/session replaced it. Re-verify idle state, latest turn
		// and boundary absence before finalizing instead of assuming success.
		return s.verifyPendingRewindCommit(ctx, rw, target)
	}
	// Capture/verify the prior turn identity before committing, healing
	// intents persisted before PreviousID existed.
	{
		callCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
		msgs, listErr := s.client.UserMessages(callCtx, sessionID, 500)
		cancel()
		if listErr != nil {
			return fmt.Errorf("%w: no pude verificar el turno previo: %w", ErrRewindBoundary, transientVerifyError(listErr))
		}
		previous := ""
		seenBoundary := false
		for _, msg := range msgs {
			if msg.Type != "" && msg.Type != "user" {
				continue
			}
			if !seenBoundary {
				if msg.ID == boundary {
					seenBoundary = true
				}
				continue
			}
			previous = msg.ID
			break
		}
		if seenBoundary {
			if strings.TrimSpace(rw.PreviousID) == "" && previous != "" {
				rw.PreviousID = previous
				if err := s.store.SaveGlobalAssistantRewind(ctx, rw); err != nil {
					return err
				}
			} else if strings.TrimSpace(rw.PreviousID) != "" && strings.TrimSpace(rw.PreviousID) != previous {
				return s.abandonPendingRewind(rw, fmt.Errorf("%w: el turno previo de opencode cambió", ErrRewindBoundary))
			}
		}
	}
	// Re-verify idle + latest immediately before commit; never commit a staged
	// revert for an old boundary if opencode moved on to another user turn.
	if err := s.verifyRewindStillCurrent(ctx, sessionID, boundary); err != nil {
		return s.abandonPendingRewind(rw, err)
	}
	commitCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
	commitErr := s.client.RevertCommit(commitCtx, sessionID)
	cancel()
	if commitErr == nil {
		return s.verifyPendingRewindCommit(ctx, rw, target)
	}
	exists, checkErr := s.rewindBoundaryExists(ctx, sessionID, boundary)
	if checkErr == nil && !exists {
		return s.verifyPendingRewindCommit(ctx, rw, target)
	}
	if checkErr != nil {
		return fmt.Errorf("%w: estado del revert de opencode incierto: %w", ErrRewindBoundary, transientVerifyError(checkErr))
	}
	// A daemon restart may have lost the staged marker: re-stage once and retry,
	// but re-check idle/latest again before both stage and commit.
	if err := s.verifyRewindStillCurrent(ctx, sessionID, boundary); err != nil {
		return s.abandonPendingRewind(rw, err)
	}
	stageCtx, stageCancel := context.WithTimeout(ctx, rewindTimeout)
	stageErr := s.client.RevertStage(stageCtx, sessionID, boundary, false)
	stageCancel()
	if stageErr == nil {
		if err := s.verifyRewindStillCurrent(ctx, sessionID, boundary); err != nil {
			return s.abandonPendingRewind(rw, err)
		}
		commitCtx, cancel = context.WithTimeout(ctx, rewindTimeout)
		commitErr = s.client.RevertCommit(commitCtx, sessionID)
		cancel()
		if commitErr == nil {
			return s.verifyPendingRewindCommit(ctx, rw, target)
		}
		exists, checkErr = s.rewindBoundaryExists(ctx, sessionID, boundary)
		if checkErr == nil && !exists {
			return s.verifyPendingRewindCommit(ctx, rw, target)
		}
		if checkErr != nil {
			return fmt.Errorf("%w: estado del revert de opencode incierto: %w", ErrRewindBoundary, transientVerifyError(checkErr))
		}
	}
	// Boundary proven still present: the commit did not apply, so dropping
	// the intent is safe and a fresh attempt can re-stage.
	return s.abandonPendingRewind(rw, fmt.Errorf("%w: no se pudo confirmar el revert de opencode: %v", ErrRewindBoundary, commitErr))
}

func opencodeMessageTime(v float64) time.Time {
	if v <= 0 {
		return time.Time{}
	}
	if v > 1e12 {
		return time.UnixMilli(int64(v))
	}
	return time.Unix(int64(v), 0)
}

func withinLocalOnlyWindow(targetCreated, candidate time.Time) bool {
	// Missing timestamps cannot prove a turn belongs to the local attempt's
	// bounded window; fail closed instead of assuming it is safe to link/undo.
	if targetCreated.IsZero() || candidate.IsZero() {
		return false
	}
	lower := targetCreated.Add(-localOnlyReconcileSkew)
	upper := targetCreated.Add(localOnlyReconcileWindow)
	return !candidate.Before(lower) && !candidate.After(upper)
}

func messageFileBytes(f opencode.MessageFile) ([]byte, string, bool) {
	mime := strings.TrimSpace(f.MIME)
	if data := strings.TrimSpace(f.Data); data != "" {
		raw, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			return nil, "", false
		}
		return raw, mime, true
	}
	uri := strings.TrimSpace(f.Source.URI)
	if strings.HasPrefix(uri, "data:") {
		m, raw, err := decodeDataURL(uri)
		if err != nil {
			return nil, "", false
		}
		if mime == "" {
			mime = m
		}
		return raw, mime, true
	}
	return nil, "", false
}

func (s *Service) localOnlyAttachmentsMatch(target planner.AssistantMessage, msg opencode.Message) (bool, error) {
	if len(target.Attachments) == 0 {
		return len(msg.Files) == 0, nil
	}
	if len(msg.Files) != len(target.Attachments) {
		return false, nil
	}
	used := make([]bool, len(msg.Files))
	for _, att := range target.Attachments {
		if strings.TrimSpace(att.ID) == "" {
			return false, fmt.Errorf("%w: adjunto sin identificador para reconciliar", ErrRewindBoundary)
		}
		data, err := os.ReadFile(s.store.AttachmentPath(att.ID))
		if err != nil {
			return false, fmt.Errorf("%w: no pude leer adjunto para reconciliar: %v", ErrRewindBoundary, err)
		}
		matched := false
		for i, file := range msg.Files {
			if used[i] {
				continue
			}
			fileData, mime, ok := messageFileBytes(file)
			if !ok || !bytes.Equal(fileData, data) {
				continue
			}
			if att.MIME != "" && mime != "" && !strings.EqualFold(att.MIME, mime) {
				continue
			}
			if att.Name != "" && file.Name != "" && att.Name != file.Name {
				continue
			}
			used[i] = true
			matched = true
			break
		}
		if !matched {
			return false, nil
		}
	}
	return true, nil
}

// reconcileLocalOnlyExternal checks whether a prompt that never got its ID
// persisted actually reached opencode. It requires a unique match within a
// bounded time window, including attachment identity. Ambiguous, out-of-window
// or attachment-mismatched matches fail closed instead of linking or reposting.
func (s *Service) reconcileLocalOnlyExternal(ctx context.Context, target planner.AssistantMessage) (planner.AssistantMessage, error) {
	if s.client == nil || strings.TrimSpace(target.OpencodeMessageID) != "" {
		return target, nil
	}
	sessionID, err := s.store.GlobalAssistantSession(ctx)
	if err != nil {
		return target, err
	}
	if strings.TrimSpace(sessionID) == "" {
		return target, nil
	}
	if err := s.ensureSessionIdle(ctx, sessionID); err != nil {
		return target, err
	}
	callCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
	msgs, err := s.client.UserMessages(callCtx, sessionID, 500)
	cancel()
	if err != nil {
		return target, fmt.Errorf("%w: no pude verificar el turno externo: %v", ErrRewindBoundary, err)
	}
	if target.CreatedAt.IsZero() {
		return target, fmt.Errorf("%w: intento local sin timestamp; no se reconcilia", ErrRewindBoundary)
	}
	for _, msg := range msgs {
		if msg.Type != "" && msg.Type != "user" {
			continue
		}
		if opencodeMessageTime(msg.Time.Created).IsZero() {
			return target, fmt.Errorf("%w: opencode devolvió un turno sin timestamp; no se reconcilia", ErrRewindBoundary)
		}
	}
	suffix := "\nMensaje de la persona:\n" + strings.TrimSpace(target.Content)
	var matches []opencode.Message
	textMatches := 0
	for _, msg := range msgs {
		if msg.Type != "" && msg.Type != "user" {
			continue
		}
		if !strings.HasSuffix(msg.Text, suffix) {
			continue
		}
		textMatches++
		if msg.ID == "" {
			continue
		}
		if !withinLocalOnlyWindow(target.CreatedAt, opencodeMessageTime(msg.Time.Created)) {
			continue
		}
		ok, matchErr := s.localOnlyAttachmentsMatch(target, msg)
		if matchErr != nil {
			return target, matchErr
		}
		if ok {
			matches = append(matches, msg)
		}
	}
	if len(matches) > 1 {
		return target, fmt.Errorf("%w: el prompt coincide con varios turnos recientes; no se reconcilia sin unicidad", ErrRewindBoundary)
	}
	if len(matches) == 1 {
		if err := s.store.SetGlobalAssistantOpencodeMessageID(ctx, target.ID, matches[0].ID); err != nil {
			return target, err
		}
		target.OpencodeMessageID = matches[0].ID
		return target, nil
	}
	if textMatches > 0 {
		return target, fmt.Errorf("%w: el prompt coincide con turnos fuera de la ventana o con adjuntos distintos; no se reconcilia", ErrRewindBoundary)
	}
	// If opencode has any user turn created at/after the local attempt, we
	// cannot safely assume the local prompt was never applied.
	for _, msg := range msgs {
		if msg.Type != "" && msg.Type != "user" {
			continue
		}
		created := opencodeMessageTime(msg.Time.Created)
		if !created.Before(target.CreatedAt) {
			return target, fmt.Errorf("%w: opencode tiene un turno posterior al intento local; no se duplica", ErrRewindBoundary)
		}
	}
	return target, nil
}

func (s *Service) finalizeResendLocal(ctx context.Context, targetID, replacementID, text string, files []opencode.PromptFile, page *PageContext) (planner.AssistantMessage, GlobalJob, error) {
	replacement := planner.AssistantMessage{ID: replacementID, Role: "user", Content: text}
	user, removed, err := s.store.ReplaceGlobalAssistantFrom(ctx, targetID, &replacement, nil)
	if err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	s.deleteAttachmentFiles(removed)
	now := time.Now()
	job := GlobalJob{
		ID:        fmt.Sprintf("job-%d", now.UnixNano()),
		Status:    "running",
		StartedAt: &now,
	}
	s.setJob(&job)
	s.logger.Info("assistant.job.started", "job", job.ID)
	go s.runGlobalJob(job.ID, user.ID, text, files, page)
	return user, job, nil
}

func (s *Service) finalizeUndoLocal(ctx context.Context, targetID string) error {
	_, removed, err := s.store.ReplaceGlobalAssistantFrom(ctx, targetID, nil, nil)
	if err != nil {
		return err
	}
	s.deleteAttachmentFiles(removed)
	s.ResetGlobalJob()
	return nil
}

func (s *Service) recoverPendingResend(ctx context.Context, rw planner.GlobalAssistantRewind, requestedPage *PageContext) (planner.AssistantMessage, GlobalJob, error) {
	if err := s.beginTurn(); err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	started := false
	defer func() {
		if !started {
			s.endTurn()
		}
	}()
	target, err := s.globalUserTarget(ctx, rw.TargetID)
	if err != nil {
		if errors.Is(err, planner.ErrNotFound) {
			// The target is gone; the intent can never finalize. Drop it
			// (clearing only our own staged revert) instead of blocking.
			_ = s.dropPendingRewindIntent(rw, false)
		}
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	text := strings.TrimSpace(rw.ReplacementText)
	if text == "" {
		text = strings.TrimSpace(target.Content)
	}
	if text == "" {
		return planner.AssistantMessage{}, GlobalJob{}, fmt.Errorf("mensaje vacío")
	}
	files, err := s.promptFilesFromMessage(ctx, target)
	if err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	if err := s.resolvePendingRewindExternal(ctx, rw, target); err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	page := decodeStoredPage(rw.PageJSON, requestedPage)
	user, job, err := s.finalizeResendLocal(ctx, rw.TargetID, rw.ReplacementID, text, files, page)
	if err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	started = true
	return user, job, nil
}

func (s *Service) recoverPendingUndo(ctx context.Context, rw planner.GlobalAssistantRewind) error {
	if err := s.beginTurn(); err != nil {
		return err
	}
	defer s.endTurn()
	target, err := s.globalUserTarget(ctx, rw.TargetID)
	if err != nil {
		if errors.Is(err, planner.ErrNotFound) {
			_ = s.dropPendingRewindIntent(rw, false)
		}
		return err
	}
	if err := s.resolvePendingRewindExternal(ctx, rw, target); err != nil {
		return err
	}
	return s.finalizeUndoLocal(ctx, rw.TargetID)
}

// resumeResendReceipt makes a retried resend actually recover/execute the
// replacement turn after a crash instead of returning success with no reply.
func (s *Service) resumeResendReceipt(ctx context.Context, user planner.AssistantMessage, requestedPage *PageContext) (planner.AssistantMessage, GlobalJob, error) {
	if s.GlobalJobRunning() {
		return user, s.GlobalJobStatus(), nil
	}
	msgs, err := s.store.ListGlobalAssistantMessages(ctx, 200)
	if err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	idx := -1
	latestUserID := ""
	for i, msg := range msgs {
		if msg.Role == "user" {
			latestUserID = msg.ID
		}
		if msg.ID == user.ID {
			idx = i
		}
	}
	if idx >= 0 {
		for j := idx + 1; j < len(msgs); j++ {
			if msgs[j].Role != "assistant" {
				continue
			}
			if strings.HasPrefix(msgs[j].Content, "No pude responder:") {
				return user, GlobalJob{Status: "failed", Error: msgs[j].Content}, nil
			}
			return user, GlobalJob{Status: "completed"}, nil
		}
	}
	// A newer turn exists after this receipt: never replay an old turn.
	if latestUserID != user.ID {
		return user, GlobalJob{Status: "completed"}, nil
	}
	if err := s.beginTurn(); err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	started := false
	defer func() {
		if !started {
			s.endTurn()
		}
	}()
	files, err := s.promptFilesFromMessage(ctx, user)
	if err != nil {
		return planner.AssistantMessage{}, GlobalJob{}, err
	}
	if user.OpencodeMessageID == "" {
		reconciled, recErr := s.reconcileLocalOnlyExternal(ctx, user)
		if recErr != nil {
			return planner.AssistantMessage{}, GlobalJob{}, recErr
		}
		user = reconciled
	}
	if user.OpencodeMessageID != "" {
		sessionID, sessErr := s.store.GlobalAssistantSession(ctx)
		if sessErr != nil {
			return planner.AssistantMessage{}, GlobalJob{}, sessErr
		}
		if strings.TrimSpace(sessionID) == "" {
			return planner.AssistantMessage{}, GlobalJob{}, fmt.Errorf("%w: no hay sesión de opencode para el turno enlazado", ErrRewindBoundary)
		}
		if latestErr := s.verifyRewindStillLatest(ctx, sessionID, user.OpencodeMessageID); latestErr != nil {
			return planner.AssistantMessage{}, GlobalJob{}, latestErr
		}
	}
	if user.OpencodeMessageID == "" {
		_ = s.store.MarkGlobalAssistantLocalOnly(ctx, user.ID)
	}
	page := normalizePageContext(requestedPage)
	now := time.Now()
	job := GlobalJob{
		ID:        fmt.Sprintf("job-%d", now.UnixNano()),
		Status:    "running",
		StartedAt: &now,
	}
	s.setJob(&job)
	s.logger.Info("assistant.job.recovered", "job", job.ID, "user", user.ID)
	started = true
	if user.OpencodeMessageID != "" {
		go s.runRecoveredLinkedGlobalJob(job.ID, user, page)
	} else {
		go s.runGlobalJob(job.ID, user.ID, user.Content, files, page)
	}
	return user, job, nil
}

func (s *Service) failGlobalJob(id string, err error) {
	errText := "No pude responder: " + err.Error()
	s.finishJob(id, "failed", errText)
	saveCtx, saveCancel := context.WithTimeout(context.Background(), 10*time.Second)
	msg, saveErr := s.store.AddGlobalAssistantMessage(saveCtx, planner.AssistantMessage{Role: "assistant", Content: errText})
	saveCancel()
	if saveErr != nil {
		s.logger.Warn("assistant.job.save_error", "job", id, "err", saveErr)
		return
	}
	s.notify(msg.Content)
	s.logger.Warn("assistant.job.failed", "job", id, "err", err)
}

func (s *Service) runRecoveredLinkedGlobalJob(jobID string, user planner.AssistantMessage, page *PageContext) {
	defer s.endTurn()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	reply, err := s.finishRecoveredLinkedTurn(ctx, user, page)
	if err != nil {
		s.failGlobalJob(jobID, err)
		return
	}
	s.finishJob(jobID, "completed", "")
	s.notify(reply.Content)
	s.logger.Info("assistant.job.completed", "job", jobID)
}

func assistantMessageText(msg opencode.Message) string {
	var out string
	for _, part := range msg.Content {
		if part.Type == "text" && strings.TrimSpace(part.Text) != "" {
			out = strings.TrimSpace(part.Text)
		}
	}
	if out == "" {
		out = strings.TrimSpace(msg.Text)
	}
	return out
}

func finishedAssistantTextAfterMessage(msgs []opencode.Message, boundaryID string) (string, error) {
	idx := -1
	for i, msg := range msgs {
		if msg.ID == boundaryID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return "", fmt.Errorf("%w: no encontré el turno recuperado en opencode", ErrRewindBoundary)
	}
	var final *opencode.Message
	for i := idx + 1; i < len(msgs); i++ {
		msg := msgs[i]
		if msg.Type == "user" {
			return "", fmt.Errorf("%w: opencode tiene un turno posterior al recuperado", ErrRewindBoundary)
		}
		if msg.Type == "assistant" {
			copyMsg := msg
			final = &copyMsg
		}
	}
	if final == nil {
		return "", fmt.Errorf("%w: opencode no devolvió respuesta para el turno recuperado", ErrRewindBoundary)
	}
	if final.Finish != "stop" {
		return "", fmt.Errorf("%w: respuesta recuperada incompleta (finish %q)", ErrRewindBoundary, final.Finish)
	}
	if final.Error != nil && strings.TrimSpace(final.Error.Message) != "" {
		return "", fmt.Errorf("%w: respuesta recuperada con error: %s", ErrRewindBoundary, final.Error.Message)
	}
	raw := assistantMessageText(*final)
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("%w: respuesta recuperada vacía", ErrRewindBoundary)
	}
	return raw, nil
}

func (s *Service) recoveredLinkedFinalText(ctx context.Context, sessionID, boundaryID string) (string, error) {
	msgs, err := s.client.Messages(ctx, sessionID)
	if err != nil {
		return "", err
	}
	return finishedAssistantTextAfterMessage(msgs, boundaryID)
}

func (s *Service) finishRecoveredLinkedTurn(ctx context.Context, user planner.AssistantMessage, page *PageContext) (planner.AssistantMessage, error) {
	if strings.TrimSpace(user.OpencodeMessageID) == "" {
		return planner.AssistantMessage{}, fmt.Errorf("%w: el turno recuperado no tiene boundary de opencode", ErrRewindBoundary)
	}
	sessionID, err := s.ensureGlobalSession(ctx)
	if err != nil {
		return planner.AssistantMessage{}, err
	}
	unlockSession := s.lockSession(sessionID)
	defer unlockSession()
	projectID := ""
	if page != nil {
		projectID = strings.TrimSpace(page.ProjectID)
	}
	s.setTurnPermissionContext(ctx, projectID)
	defer s.clearTurnPermissionContext()
	if err := s.verifyRewindStillLatest(ctx, sessionID, user.OpencodeMessageID); err != nil {
		return planner.AssistantMessage{}, err
	}
	idleErr := s.ensureSessionIdle(ctx, sessionID)
	if idleErr == nil {
		raw, err := s.recoveredLinkedFinalText(ctx, sessionID, user.OpencodeMessageID)
		if err != nil {
			return planner.AssistantMessage{}, err
		}
		// Close the snapshot→save gap: an external turn (or a still-running
		// session) that appeared while Messages was being read must not let us
		// persist/execute a recovered reply as if it belonged to our turn.
		if err := s.verifyRecoveredReplyStillCurrent(ctx, sessionID, user.OpencodeMessageID); err != nil {
			return planner.AssistantMessage{}, err
		}
		return s.saveGlobalReplyMessage(ctx, raw, nil)
	}
	if !errors.Is(idleErr, errSessionBusy) && !errors.Is(idleErr, errSessionPending) {
		return planner.AssistantMessage{}, idleErr
	}
	poller := s.newFormPoller(sessionID)
	var formDelay time.Duration
	if errors.Is(idleErr, errSessionPending) {
		// A pending form belongs to the recovered turn: capture and cancel it
		// now instead of warmup marking it as a pre-existing ignored form.
		formDelay, err = poller.poll(ctx)
		if err != nil {
			return planner.AssistantMessage{}, err
		}
	} else {
		formDelay, err = s.initialFormCheck(ctx, poller)
		if err != nil {
			s.interruptSession(sessionID)
			return planner.AssistantMessage{}, err
		}
	}
	_, root, mode := s.turnPermissionContext()
	var permTick func(context.Context) error
	if s.jev != nil && s.jev.Configured(ctx) && (mode == planner.JevModeShadow || mode == planner.JevModeOn) {
		permTick = func(c context.Context) error {
			s.processGlobalPermissions(c, sessionID, projectID, root, mode)
			return nil
		}
	}
	if err := s.waitTurn(ctx, sessionID, formDelay, globalPermissionPollInterval, poller, permTick); err != nil {
		return planner.AssistantMessage{}, err
	}
	// Only accept a final response once the session is idle, the latest user
	// turn is still the recovered boundary, and the assistant message finished.
	if err := s.verifyRewindStillLatest(ctx, sessionID, user.OpencodeMessageID); err != nil {
		return planner.AssistantMessage{}, err
	}
	if err := s.ensureSessionIdle(ctx, sessionID); err != nil {
		return planner.AssistantMessage{}, err
	}
	msgs, err := s.client.Messages(ctx, sessionID)
	if err != nil {
		return planner.AssistantMessage{}, withFormQuestions(err, poller.questions)
	}
	raw, err := finishedAssistantTextAfterMessage(msgs, user.OpencodeMessageID)
	if err != nil {
		return planner.AssistantMessage{}, withFormQuestions(err, poller.questions)
	}
	if err := s.verifyRecoveredReplyStillCurrent(ctx, sessionID, user.OpencodeMessageID); err != nil {
		return planner.AssistantMessage{}, withFormQuestions(err, poller.questions)
	}
	return s.saveGlobalReplyMessage(ctx, raw, poller.questions)
}

func (s *Service) verifyRecoveredReplyStillCurrent(ctx context.Context, sessionID, boundaryID string) error {
	if err := s.verifyRewindStillLatest(ctx, sessionID, boundaryID); err != nil {
		return err
	}
	return s.ensureSessionIdle(ctx, sessionID)
}

func (s *Service) saveGlobalReplyMessage(ctx context.Context, raw string, questions []string) (planner.AssistantMessage, error) {
	results := s.runGlobalActions(ctx, raw)
	clean := strings.TrimSpace(actionRe.ReplaceAllString(raw, ""))
	clean = appendFormQuestions(clean, questions)
	if clean == "" {
		clean = "Listo."
	}
	actionsJSON, _ := json.Marshal(results)
	return s.store.AddGlobalAssistantMessage(ctx, planner.AssistantMessage{Role: "assistant", Content: clean, Actions: string(actionsJSON)})
}

func assistantTextAfterMessage(msgs []opencode.Message, messageID string) string {
	idx := -1
	for i, msg := range msgs {
		if msg.ID == messageID {
			idx = i
			break
		}
	}
	if idx < 0 || idx+1 >= len(msgs) {
		return ""
	}
	return lastAssistantText(msgs[idx+1:])
}
