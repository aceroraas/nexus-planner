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
		// Older/simple opencode servers may not expose /session/active. Keep
		// compatibility with them instead of blocking every rewind forever.
		if isNotFoundError(err) {
			return nil
		}
		return fmt.Errorf("%w: no pude verificar si la sesión está ocupada: %v", ErrRewindBoundary, err)
	}
	if active[sessionID] {
		return fmt.Errorf("%w: la sesión de opencode está ocupada por un turno externo", ErrRewindBoundary)
	}
	return nil
}

// rewindBoundaryApplied reports whether the opencode commit already removed
// the boundary message (possibly after a lost HTTP response or daemon crash).
func (s *Service) rewindBoundaryApplied(ctx context.Context, sessionID, boundaryID string) (bool, error) {
	callCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
	defer cancel()
	_, err := s.client.Message(callCtx, sessionID, boundaryID)
	if err == nil {
		return false, nil
	}
	if isNotFoundError(err) {
		return true, nil
	}
	return false, err
}

func (s *Service) resolvePendingRewindExternal(ctx context.Context, rw planner.GlobalAssistantRewind) error {
	if err := s.ensureSessionIdle(ctx, rw.SessionID); err != nil {
		return err
	}
	applied, err := s.rewindBoundaryApplied(ctx, rw.SessionID, rw.BoundaryID)
	if err != nil {
		return fmt.Errorf("%w: no pude verificar el revert de opencode: %v", ErrRewindBoundary, err)
	}
	if applied {
		return nil
	}
	commitCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
	commitErr := s.client.RevertCommit(commitCtx, rw.SessionID)
	cancel()
	if commitErr == nil {
		return nil
	}
	applied, checkErr := s.rewindBoundaryApplied(ctx, rw.SessionID, rw.BoundaryID)
	if checkErr == nil && applied {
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
		applied, checkErr = s.rewindBoundaryApplied(ctx, rw.SessionID, rw.BoundaryID)
		if checkErr == nil && applied {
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
		raw = lastAssistantText(msgs)
	}
	results := s.runGlobalActions(ctx, raw)
	clean := strings.TrimSpace(actionRe.ReplaceAllString(raw, ""))
	clean = appendFormQuestions(clean, poller.questions)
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
