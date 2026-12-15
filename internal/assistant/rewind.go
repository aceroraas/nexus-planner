package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"strings"
	"time"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

const rewindTimeout = 15 * time.Second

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
		return fmt.Errorf("%w: no pude verificar si la sesión está ocupada: %v", ErrRewindBoundary, err)
	}
	if active[sessionID] {
		return fmt.Errorf("%w: la sesión de opencode está ocupada por un turno externo", ErrRewindBoundary)
	}
	perms, err := s.client.Permissions(ctx, "")
	if err != nil {
		if !isNotFoundError(err) {
			return fmt.Errorf("%w: no pude verificar permisos pendientes: %v", ErrRewindBoundary, err)
		}
	} else {
		for _, item := range perms {
			if item.SessionID == sessionID {
				return fmt.Errorf("%w: la sesión tiene un permiso pendiente", ErrRewindBoundary)
			}
		}
	}
	forms, err := s.client.Forms(ctx, sessionID)
	if err != nil {
		if !isNotFoundError(err) {
			return fmt.Errorf("%w: no pude verificar formularios pendientes: %v", ErrRewindBoundary, err)
		}
	} else if len(forms) > 0 {
		return fmt.Errorf("%w: la sesión tiene un formulario pendiente", ErrRewindBoundary)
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

func (s *Service) verifyRewindStillLatest(ctx context.Context, sessionID, boundaryID string) error {
	msgs, err := s.client.UserMessages(ctx, sessionID, 500)
	if err != nil {
		return fmt.Errorf("%w: no pude verificar el último turno de opencode: %v", ErrRewindBoundary, err)
	}
	if len(msgs) == 0 || msgs[0].ID != boundaryID {
		return fmt.Errorf("%w: el último turno de opencode cambió; no se revierte un turno externo", ErrRewindBoundary)
	}
	return nil
}

func (s *Service) resolvePendingRewindExternal(ctx context.Context, rw planner.GlobalAssistantRewind) error {
	if err := s.ensureSessionIdle(ctx, rw.SessionID); err != nil {
		return err
	}
	exists, err := s.rewindBoundaryExists(ctx, rw.SessionID, rw.BoundaryID)
	if err != nil {
		return fmt.Errorf("%w: no pude verificar el revert de opencode: %v", ErrRewindBoundary, err)
	}
	if exists {
		// Never commit a staged revert for an old boundary if opencode has
		// moved on to another user turn in the meantime.
		if err := s.verifyRewindStillLatest(ctx, rw.SessionID, rw.BoundaryID); err != nil {
			s.clearStagedRevert(rw.SessionID)
			_ = s.store.DeleteGlobalAssistantRewind(context.Background(), rw.TargetID)
			return err
		}
	} else {
		return nil
	}
	commitCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
	commitErr := s.client.RevertCommit(commitCtx, rw.SessionID)
	cancel()
	if commitErr == nil {
		return nil
	}
	exists, checkErr := s.rewindBoundaryExists(ctx, rw.SessionID, rw.BoundaryID)
	if checkErr == nil && !exists {
		return nil
	}
	// A daemon restart may have lost the staged marker: re-stage once and retry.
	stageCtx, stageCancel := context.WithTimeout(ctx, rewindTimeout)
	stageErr := s.client.RevertStage(stageCtx, rw.SessionID, rw.BoundaryID, false)
	stageCancel()
	if stageErr == nil {
		commitCtx, cancel = context.WithTimeout(ctx, rewindTimeout)
		commitErr = s.client.RevertCommit(commitCtx, rw.SessionID)
		cancel()
		if commitErr == nil {
			return nil
		}
		exists, checkErr = s.rewindBoundaryExists(ctx, rw.SessionID, rw.BoundaryID)
		if checkErr == nil && !exists {
			return nil
		}
	}
	if checkErr != nil {
		return fmt.Errorf("%w: estado del revert de opencode incierto: %v", ErrRewindBoundary, checkErr)
	}
	s.clearStagedRevert(rw.SessionID)
	_ = s.store.DeleteGlobalAssistantRewind(context.Background(), rw.TargetID)
	return fmt.Errorf("%w: no se pudo confirmar el revert de opencode: %v", ErrRewindBoundary, commitErr)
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

// reconcileLocalOnlyExternal checks whether a prompt that never got its ID
// persisted actually reached opencode, and links that newest turn instead of
// reposting or deleting blindly.
func (s *Service) reconcileLocalOnlyExternal(ctx context.Context, target planner.AssistantMessage) (planner.AssistantMessage, error) {
	if s.client == nil || strings.TrimSpace(target.OpencodeMessageID) != "" {
		return target, nil
	}
	sessionID, err := s.store.GlobalAssistantSession(ctx)
	if err != nil || strings.TrimSpace(sessionID) == "" {
		return target, nil
	}
	if err := s.ensureSessionIdle(ctx, sessionID); err != nil {
		return target, err
	}
	callCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
	msgs, err := s.client.UserMessages(callCtx, sessionID, 500)
	cancel()
	if err != nil {
		if isNotFoundError(err) {
			return target, nil
		}
		return target, fmt.Errorf("%w: no pude verificar el turno externo: %v", ErrRewindBoundary, err)
	}
	if len(msgs) == 0 {
		return target, nil
	}
	newest := msgs[0]
	if newest.ID == "" || (newest.Type != "" && newest.Type != "user") {
		return target, nil
	}
	suffix := "\nMensaje de la persona:\n" + strings.TrimSpace(target.Content)
	if !strings.HasSuffix(newest.Text, suffix) {
		return target, nil
	}
	if created := opencodeMessageTime(newest.Time.Created); !created.IsZero() && created.Year() >= 2000 && !target.CreatedAt.IsZero() && created.Before(target.CreatedAt.Add(-10*time.Second)) {
		return target, nil
	}
	if err := s.store.SetGlobalAssistantOpencodeMessageID(ctx, target.ID, newest.ID); err != nil {
		return target, err
	}
	target.OpencodeMessageID = newest.ID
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
	if err := s.resolvePendingRewindExternal(ctx, rw); err != nil {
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
	if _, err := s.globalUserTarget(ctx, rw.TargetID); err != nil {
		return err
	}
	if err := s.resolvePendingRewindExternal(ctx, rw); err != nil {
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

func (s *Service) finishRecoveredLinkedTurn(ctx context.Context, user planner.AssistantMessage, page *PageContext) (planner.AssistantMessage, error) {
	sessionID, err := s.ensureGlobalSession(ctx)
	if err != nil {
		return planner.AssistantMessage{}, err
	}
	projectID := ""
	if page != nil {
		projectID = strings.TrimSpace(page.ProjectID)
	}
	s.setTurnPermissionContext(ctx, projectID)
	defer s.clearTurnPermissionContext()
	if msgs, err := s.client.Messages(ctx, sessionID); err == nil {
		if raw := assistantTextAfterMessage(msgs, user.OpencodeMessageID); strings.TrimSpace(raw) != "" {
			return s.saveGlobalReplyMessage(ctx, raw, nil)
		}
	}
	poller := s.newFormPoller(sessionID)
	formDelay, err := s.initialFormCheck(ctx, poller)
	if err != nil {
		s.interruptSession(sessionID)
		return planner.AssistantMessage{}, err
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
	msgs, err := s.client.Messages(ctx, sessionID)
	if err != nil {
		return planner.AssistantMessage{}, err
	}
	raw := assistantTextAfterMessage(msgs, user.OpencodeMessageID)
	if strings.TrimSpace(raw) == "" {
		foundUser := false
		for _, msg := range msgs {
			if msg.ID == user.OpencodeMessageID {
				foundUser = true
				break
			}
		}
		if !foundUser {
			raw = lastAssistantText(msgs)
		}
	}
	if strings.TrimSpace(raw) == "" {
		return planner.AssistantMessage{}, fmt.Errorf("opencode no devolvió respuesta para el turno recuperado")
	}
	return s.saveGlobalReplyMessage(ctx, raw, poller.questions)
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
