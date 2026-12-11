// Package telegram runs the project chatbots. One bot token belongs to one
// project; the bot forwards text to that project's Nexus assistant and answers
// with the assistant's reply plus any actions it executed.
package telegram

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

type Assistant interface {
	GlobalReplyWithFiles(ctx context.Context, text string, files []opencode.PromptFile) (planner.AssistantMessage, planner.AssistantMessage, error)
	Supports(ctx context.Context, capability string) bool
}

type Approver interface {
	Approve(runID, stepID string, approved bool) bool
}

type PresenceChecker interface {
	WebActive() bool
}

type PermissionApprover interface {
	ReplyPermission(ctx context.Context, runID, requestID, decision string) error
}

type Bot struct {
	store       *planner.Store
	assistant   Assistant
	approver    Approver
	presence    PresenceChecker
	permissions PermissionApprover
	logger      *slog.Logger
	baseURL     string
	client      *http.Client

	mu      sync.Mutex
	running map[string]context.CancelFunc

	callbackMu sync.Mutex
	callbacks  map[string]callbackAction

	pendingMu sync.Mutex
	pending   map[string]pendingMessage
}

type pendingMessage struct {
	Token     string
	ChatID    string
	MessageID int64
	Text      string
}

func New(store *planner.Store, assistant Assistant, approver Approver, logger *slog.Logger) *Bot {
	if logger == nil {
		logger = slog.Default()
	}
	return &Bot{
		store: store, assistant: assistant, approver: approver, logger: logger,
		baseURL:   "https://api.telegram.org",
		client:    &http.Client{Timeout: 40 * time.Second},
		running:   make(map[string]context.CancelFunc),
		callbacks: make(map[string]callbackAction),
		pending:   make(map[string]pendingMessage),
	}
}

// SetBaseURL changes the Telegram API root (tests use a local double).
func (b *Bot) SetBaseURL(u string) { b.baseURL = strings.TrimRight(u, "/") }

func (b *Bot) SetPresence(p PresenceChecker) { b.presence = p }

func (b *Bot) SetPermissioner(p PermissionApprover) { b.permissions = p }

// NotifyPermission warns the project chat that opencode is waiting for a
// tool-level decision. The person can answer with /permitir from Telegram.
func (b *Bot) NotifyPermission(ctx context.Context, projectID, runID, stepID, stepTitle string, req opencode.PermissionRequest) {
	token, chatID, settings, ok := b.alertTarget(ctx, projectID)
	if !ok || !settings.NotifyApproval {
		return
	}
	name := "proyecto"
	if project, err := b.store.GetProject(ctx, projectID); err == nil {
		name = project.Name
	}
	detail := strings.TrimSpace(req.Message)
	if detail == "" {
		detail = strings.Join(req.Resources, ", ")
	}
	if detail == "" {
		detail = "sin detalle"
	}
	msg := fmt.Sprintf("Permiso pendiente en %s: %s\nAcción: %s\n%s", name, stepTitle, req.Action, detail)
	once := b.registerCallback(callbackAction{Kind: "permission", RunID: runID, RequestID: req.ID, Decision: "once", ChatID: chatID})
	always := b.registerCallback(callbackAction{Kind: "permission", RunID: runID, RequestID: req.ID, Decision: "always", ChatID: chatID})
	reject := b.registerCallback(callbackAction{Kind: "permission", RunID: runID, RequestID: req.ID, Decision: "reject", ChatID: chatID})
	if once == "" || always == "" || reject == "" {
		_ = b.send(ctx, token, chatID, msg+fmt.Sprintf("\n\n/permitir %s %s once\n/permitir %s %s always\n/permitir %s %s reject", runID, req.ID, runID, req.ID, runID, req.ID))
		return
	}
	rows := [][]inlineButton{
		{{Text: "✅ Permitir una vez", CallbackData: "nx:" + once}},
		{{Text: "✅ Permitir siempre", CallbackData: "nx:" + always}},
		{{Text: "⛔ Rechazar", CallbackData: "nx:" + reject}},
	}
	if messageID, err := b.sendButtons(ctx, token, chatID, msg, rows); err == nil {
		b.rememberPending(permissionKey(runID, req.ID), pendingMessage{
			Token: token, ChatID: chatID, MessageID: messageID, Text: msg,
		})
	}
}

// AssistantReady sends a background assistant reply to the linked Telegram
// chats, but only when the web UI is not visible and focused.
func (b *Bot) AssistantReady(ctx context.Context, text string) {
	if b.presence != nil && b.presence.WebActive() {
		return
	}
	channels, err := b.store.ListEnabledTelegramChannels(ctx)
	if err != nil {
		b.logger.Warn("telegram.assistant_notify_channels", "err", err)
		return
	}
	out := strings.TrimSpace(text)
	if out == "" {
		return
	}
	runes := []rune(out)
	if len(runes) > 3500 {
		out = string(runes[:3500]) + "\n…"
	}
	for _, ch := range channels {
		if strings.TrimSpace(ch.Token) == "" || strings.TrimSpace(ch.ChatID) == "" {
			continue
		}
		if err := b.send(ctx, ch.Token, ch.ChatID, "Nexus · respuesta lista\n\n"+out); err != nil {
			b.logger.Warn("telegram.assistant_notify", "channel", ch.ID, "err", err)
		}
	}
}

func (b *Bot) Run(ctx context.Context) error {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	b.sync(ctx)
	for {
		select {
		case <-ctx.Done():
			b.stopAll()
			return ctx.Err()
		case <-ticker.C:
			b.sync(ctx)
		}
	}
}

func (b *Bot) stopAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, cancel := range b.running {
		cancel()
	}
	b.running = map[string]context.CancelFunc{}
}

func (b *Bot) sync(ctx context.Context) {
	channels, err := b.store.ListEnabledTelegramChannels(ctx)
	if err != nil {
		b.logger.Warn("telegram.channels", "err", err)
		return
	}
	active := map[string]bool{}
	for _, ch := range channels {
		active[ch.ID] = true
		b.mu.Lock()
		_, exists := b.running[ch.ID]
		if !exists && strings.TrimSpace(ch.Token) != "" {
			runCtx, cancel := context.WithCancel(ctx)
			b.running[ch.ID] = cancel
			go b.poll(runCtx, ch)
			b.logger.Info("telegram.started", "channel", ch.ID)
		}
		b.mu.Unlock()
	}
	b.mu.Lock()
	for id, cancel := range b.running {
		if !active[id] {
			cancel()
			delete(b.running, id)
		}
	}
	b.mu.Unlock()
}

func (b *Bot) poll(ctx context.Context, ch planner.TelegramChannel) {
	offset := int64(0)
	for {
		if ctx.Err() != nil {
			return
		}
		updates, err := b.getUpdates(ctx, ch.Token, offset)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			b.logger.Warn("telegram.poll", "channel", ch.ID, "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		for _, update := range updates {
			if update.UpdateID >= offset {
				offset = update.UpdateID + 1
			}
			if update.CallbackQuery != nil {
				b.handleCallback(ctx, ch, *update.CallbackQuery)
				continue
			}
			if update.Message == nil {
				continue
			}
			b.handle(ctx, ch, *update.Message)
		}
	}
}

func (b *Bot) registerCallback(action callbackAction) string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ""
	}
	token := hex.EncodeToString(raw[:])
	b.callbackMu.Lock()
	if len(b.callbacks) > 800 {
		b.callbacks = make(map[string]callbackAction)
	}
	b.callbacks[token] = action
	b.callbackMu.Unlock()
	return token
}

func approvalKey(runID, stepID string) string {
	return "approval:" + runID + ":" + stepID
}

func permissionKey(runID, requestID string) string {
	return "permission:" + runID + ":" + requestID
}

func (b *Bot) rememberPending(key string, message pendingMessage) {
	if key == "" || message.MessageID == 0 {
		return
	}
	b.pendingMu.Lock()
	if len(b.pending) > 800 {
		b.pending = make(map[string]pendingMessage)
	}
	b.pending[key] = message
	b.pendingMu.Unlock()
}

func (b *Bot) takePending(key string) (pendingMessage, bool) {
	b.pendingMu.Lock()
	defer b.pendingMu.Unlock()
	message, ok := b.pending[key]
	if ok {
		delete(b.pending, key)
	}
	return message, ok
}

// ResolveApproval closes the Telegram approval message when the decision was
// made in the web UI.
func (b *Bot) ResolveApproval(ctx context.Context, runID, stepID string, approved bool) {
	message, ok := b.takePending(approvalKey(runID, stepID))
	if !ok {
		return
	}
	label := "✅ Aprobado desde la UI."
	if !approved {
		label = "⛔ Rechazado desde la UI."
	}
	_ = b.editMessage(ctx, message.Token, message.ChatID, message.MessageID, message.Text+"\n\n"+label)
}

// ResolvePermission closes the Telegram permission message when the decision
// was made in the web UI.
func (b *Bot) ResolvePermission(ctx context.Context, runID, requestID, decision string) {
	message, ok := b.takePending(permissionKey(runID, requestID))
	if !ok {
		return
	}
	label := map[string]string{
		"once":   "✅ Permiso aprobado una vez desde la UI.",
		"always": "✅ Permiso aprobado siempre desde la UI.",
		"reject": "⛔ Permiso rechazado desde la UI.",
	}[decision]
	if label == "" {
		label = "El permiso ya no está pendiente."
	}
	_ = b.editMessage(ctx, message.Token, message.ChatID, message.MessageID, message.Text+"\n\n"+label)
}

// resolveRunMessages closes any leftover buttons for a finished run.
func (b *Bot) resolveRunMessages(ctx context.Context, runID, label string) {
	prefixes := []string{"approval:" + runID + ":", "permission:" + runID + ":"}
	b.pendingMu.Lock()
	var keys []string
	for key := range b.pending {
		for _, prefix := range prefixes {
			if strings.HasPrefix(key, prefix) {
				keys = append(keys, key)
				break
			}
		}
	}
	b.pendingMu.Unlock()
	for _, key := range keys {
		message, ok := b.takePending(key)
		if !ok {
			continue
		}
		_ = b.editMessage(ctx, message.Token, message.ChatID, message.MessageID, message.Text+"\n\n"+label)
	}
}

func (b *Bot) takeCallback(token string) (callbackAction, bool) {
	b.callbackMu.Lock()
	defer b.callbackMu.Unlock()
	action, ok := b.callbacks[token]
	if ok {
		delete(b.callbacks, token)
	}
	return action, ok
}

func (b *Bot) handleCallback(ctx context.Context, ch planner.TelegramChannel, cq callbackQuery) {
	_ = b.answerCallback(ctx, ch.Token, cq.ID, "")
	if cq.Message == nil {
		return
	}
	chatID := fmt.Sprintf("%d", cq.Message.Chat.ID)
	token := strings.TrimPrefix(cq.Data, "nx:")
	action, ok := b.takeCallback(token)
	if !ok || action.ChatID != chatID {
		_ = b.send(ctx, ch.Token, chatID, "Ese botón ya no es válido. Pedí el estado de nuevo.")
		return
	}
	text := strings.TrimSpace(cq.Message.Text)
	switch action.Kind {
	case "approval":
		b.takePending(approvalKey(action.RunID, action.StepID))
		approved := action.Decision == "approve"
		if b.approver == nil || !b.approver.Approve(action.RunID, action.StepID, approved) {
			_ = b.send(ctx, ch.Token, chatID, "No hay una aprobación pendiente con esos datos.")
			return
		}
		label := "✅ Aprobado. El run continúa."
		if !approved {
			label = "⛔ Rechazado. El run se detiene."
		}
		_ = b.answerCallback(ctx, ch.Token, cq.ID, strings.TrimSpace(label))
		_ = b.editMessage(ctx, ch.Token, chatID, cq.Message.MessageID, text+"\n\n"+label)
	case "permission":
		b.takePending(permissionKey(action.RunID, action.RequestID))
		if b.permissions == nil {
			_ = b.send(ctx, ch.Token, chatID, "No puedo responder permisos en este momento.")
			return
		}
		if err := b.permissions.ReplyPermission(ctx, action.RunID, action.RequestID, action.Decision); err != nil {
			_ = b.send(ctx, ch.Token, chatID, "No pude registrar el permiso: "+err.Error())
			return
		}
		label := map[string]string{
			"once":   "✅ Permitido una vez.",
			"always": "✅ Permitido siempre.",
			"reject": "⛔ Rechazado.",
		}[action.Decision]
		_ = b.answerCallback(ctx, ch.Token, cq.ID, label)
		_ = b.editMessage(ctx, ch.Token, chatID, cq.Message.MessageID, text+"\n\n"+label)
	}
}

func (b *Bot) handle(ctx context.Context, ch planner.TelegramChannel, msg message) {
	chatID := fmt.Sprintf("%d", msg.Chat.ID)
	if ch.ChatID != "" && ch.ChatID != chatID {
		return
	}
	if ch.ChatID == "" {
		if err := b.store.UpdateTelegramChatID(ctx, ch.ID, chatID); err != nil {
			b.logger.Warn("telegram.bind_chat", "channel", ch.ID, "err", err)
		}
		ch.ChatID = chatID
	}
	text := strings.TrimSpace(msg.Text)
	if text == "/start" || text == "/help" || text == "" {
		_ = b.send(ctx, ch.Token, chatID, "Soy el asistente de Nexus Planner. Contame qué plan, rutina o skill querés armar. También podés preguntarme por el estado del proyecto.")
		return
	}
	if strings.HasPrefix(text, "/aprobar ") || strings.HasPrefix(text, "/rechazar ") {
		fields := strings.Fields(text)
		if len(fields) != 3 || b.approver == nil {
			_ = b.send(ctx, ch.Token, chatID, "Uso: /aprobar <run> <step> o /rechazar <run> <step>")
			return
		}
		approved := fields[0] == "/aprobar"
		if b.approver.Approve(fields[1], fields[2], approved) {
			_ = b.send(ctx, ch.Token, chatID, "Decisión registrada. El run continúa.")
		} else {
			_ = b.send(ctx, ch.Token, chatID, "No hay una aprobación pendiente con esos IDs.")
		}
		return
	}
	if text == "/estado" || text == "/status" {
		b.sendStatus(ctx, ch, chatID)
		return
	}
	if strings.HasPrefix(text, "/permitir ") || strings.HasPrefix(text, "/permit ") {
		fields := strings.Fields(text)
		if len(fields) != 4 || b.permissions == nil {
			_ = b.send(ctx, ch.Token, chatID, "Uso: /permitir <run> <request> once|always|reject")
			return
		}
		decision := fields[3]
		if decision != "once" && decision != "always" && decision != "reject" {
			_ = b.send(ctx, ch.Token, chatID, "Decisión inválida: usá once, always o reject")
			return
		}
		if err := b.permissions.ReplyPermission(ctx, fields[1], fields[2], decision); err != nil {
			_ = b.send(ctx, ch.Token, chatID, "No pude registrar el permiso: "+err.Error())
			return
		}
		_ = b.send(ctx, ch.Token, chatID, "Permiso registrado. La ejecución continúa.")
		return
	}
	if msg.Voice != nil {
		b.handleVoice(ctx, ch, chatID, msg.Voice.FileID)
		return
	}
	if len(msg.Photo) > 0 {
		b.handlePhoto(ctx, ch, chatID, msg.Photo[len(msg.Photo)-1].FileID)
		return
	}

	_ = b.chatAction(ctx, ch.Token, chatID, "typing")
	_, reply, err := b.assistant.GlobalReplyWithFiles(ctx, text, nil)
	if err != nil {
		b.logger.Warn("telegram.assistant", "channel", ch.ID, "err", err)
		_ = b.send(ctx, ch.Token, chatID, "No pude responder: "+err.Error())
		return
	}
	out := reply.Content
	var actions []struct {
		Detail string `json:"detail"`
		OK     bool   `json:"ok"`
	}
	if json.Unmarshal([]byte(reply.Actions), &actions) == nil && len(actions) > 0 {
		var lines []string
		for _, a := range actions {
			if a.Detail != "" {
				lines = append(lines, "• "+a.Detail)
			}
		}
		if len(lines) > 0 {
			out += "\n\n" + strings.Join(lines, "\n")
		}
	}
	_ = b.send(ctx, ch.Token, chatID, out)
}

// alertTarget resolves where a project wants its alerts and which global bot
// token sends them. The assistant chat and an alert group can differ.
func (b *Bot) alertTarget(ctx context.Context, projectID string) (string, string, planner.ProjectTelegram, bool) {
	settings, err := b.store.ProjectTelegram(ctx, projectID)
	if err != nil || !settings.Enabled {
		return "", "", settings, false
	}
	channels, err := b.store.ListEnabledTelegramChannels(ctx)
	if err != nil || len(channels) == 0 {
		return "", "", settings, false
	}
	token := channels[0].Token
	chatID := strings.TrimSpace(settings.ChatID)
	if chatID == "" && settings.UseGlobalChat {
		for _, ch := range channels {
			if strings.TrimSpace(ch.ChatID) != "" {
				chatID = ch.ChatID
				token = ch.Token
				break
			}
		}
	}
	if chatID == "" {
		return "", "", settings, false
	}
	return token, chatID, settings, true
}

// NotifyRunFinished reports a completed/failed run to the project's alert chat.
func (b *Bot) NotifyRunFinished(ctx context.Context, projectID, runID, title, status, detail string) {
	b.resolveRunMessages(ctx, runID, "El run terminó; este aviso ya no está activo.")
	token, chatID, settings, ok := b.alertTarget(ctx, projectID)
	if !ok {
		return
	}
	if status == "completed" && !settings.NotifySuccess {
		return
	}
	if status == "failed" && !settings.NotifyFailure {
		return
	}
	name := "proyecto"
	if project, err := b.store.GetProject(ctx, projectID); err == nil {
		name = project.Name
	}
	label := "terminó"
	if status == "failed" {
		label = "falló"
	}
	msg := fmt.Sprintf("Proyecto: %s\nRun: %s\nLa ejecución %s.", name, title, label)
	if strings.TrimSpace(detail) != "" {
		msg += "\n" + detail
	}
	_ = b.send(ctx, token, chatID, msg)
}

// NotifyRunStep reports step progress to the project's alert chat.
func (b *Bot) NotifyRunStep(ctx context.Context, projectID, runID, runTitle, stepTitle string, position, total int, status, detail string) {
	token, chatID, settings, ok := b.alertTarget(ctx, projectID)
	if !ok || !settings.NotifyProgress {
		return
	}
	if status == "completed" {
		return
	}
	name := "proyecto"
	if project, err := b.store.GetProject(ctx, projectID); err == nil {
		name = project.Name
	}
	label := "en ejecución"
	if status == "failed" {
		label = "falló"
	}
	msg := fmt.Sprintf("Proyecto: %s\nRun: %s\nPaso %d/%d: %s\n%s", name, runTitle, position, total, stepTitle, label)
	if strings.TrimSpace(detail) != "" {
		msg += "\n" + truncateRunes(detail, 1200)
	}
	_ = b.send(ctx, token, chatID, msg)
}

func truncateRunes(s string, max int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max]) + "…"
}

// NotifyApproval sends the pending gate to the project's alert chat.
func (b *Bot) NotifyApproval(ctx context.Context, projectID, runID, stepID, title string) {
	token, chatID, settings, ok := b.alertTarget(ctx, projectID)
	if !ok || !settings.NotifyApproval {
		return
	}
	name := "proyecto"
	if project, err := b.store.GetProject(ctx, projectID); err == nil {
		name = project.Name
	}
	msg := fmt.Sprintf("Aprobación pendiente en %s: %s\nRun: %s", name, title, runID)
	approveToken := b.registerCallback(callbackAction{Kind: "approval", RunID: runID, StepID: stepID, Decision: "approve", ChatID: chatID})
	rejectToken := b.registerCallback(callbackAction{Kind: "approval", RunID: runID, StepID: stepID, Decision: "reject", ChatID: chatID})
	if approveToken == "" || rejectToken == "" {
		_ = b.send(ctx, token, chatID, msg+fmt.Sprintf("\n\n/aprobar %s %s\n/rechazar %s %s", runID, stepID, runID, stepID))
		return
	}
	rows := [][]inlineButton{{
		{Text: "✅ Aprobar", CallbackData: "nx:" + approveToken},
		{Text: "⛔ Rechazar", CallbackData: "nx:" + rejectToken},
	}}
	if messageID, err := b.sendButtons(ctx, token, chatID, msg, rows); err == nil {
		b.rememberPending(approvalKey(runID, stepID), pendingMessage{
			Token: token, ChatID: chatID, MessageID: messageID, Text: msg,
		})
	}
}

func (b *Bot) handleVoice(ctx context.Context, ch planner.TelegramChannel, chatID, fileID string) {
	if !b.assistant.Supports(ctx, "audio") {
		_ = b.send(ctx, ch.Token, chatID, "El modelo del asistente no acepta audio. Elegí un modelo con audio en Nexus → Asistente → Modelo.")
		return
	}
	path, cleanup, err := b.download(ctx, ch.Token, fileID, "audio.ogg")
	if err != nil {
		_ = b.send(ctx, ch.Token, chatID, "No pude descargar el audio: "+err.Error())
		return
	}
	defer cleanup()
	_ = b.chatAction(ctx, ch.Token, chatID, "typing")
	_, reply, err := b.assistant.GlobalReplyWithFiles(ctx, "Transcribí el audio adjunto y respondé al pedido que contiene.", []opencode.PromptFile{{URI: "file://" + path, Name: "audio.ogg"}})
	if err != nil {
		_ = b.send(ctx, ch.Token, chatID, "No pude procesar el audio: "+err.Error())
		return
	}
	_ = b.send(ctx, ch.Token, chatID, reply.Content)
}

func (b *Bot) handlePhoto(ctx context.Context, ch planner.TelegramChannel, chatID, fileID string) {
	if !b.assistant.Supports(ctx, "image") {
		_ = b.send(ctx, ch.Token, chatID, "El modelo del asistente no acepta imágenes. Elegí un modelo con imagen en Nexus → Asistente → Modelo.")
		return
	}
	path, cleanup, err := b.download(ctx, ch.Token, fileID, "image.jpg")
	if err != nil {
		_ = b.send(ctx, ch.Token, chatID, "No pude descargar la imagen: "+err.Error())
		return
	}
	defer cleanup()
	_ = b.chatAction(ctx, ch.Token, chatID, "typing")
	_, reply, err := b.assistant.GlobalReplyWithFiles(ctx, "Mirá la imagen adjunta y respondé al pedido que la acompaña.", []opencode.PromptFile{{URI: "file://" + path, Name: "image.jpg"}})
	if err != nil {
		_ = b.send(ctx, ch.Token, chatID, "No pude procesar la imagen: "+err.Error())
		return
	}
	_ = b.send(ctx, ch.Token, chatID, reply.Content)
}

func (b *Bot) download(ctx context.Context, token, fileID, name string) (string, func(), error) {
	var info struct {
		OK     bool `json:"ok"`
		Result struct {
			FilePath string `json:"file_path"`
		} `json:"result"`
	}
	if err := b.call(ctx, token, "getFile", url.Values{"file_id": {fileID}}, nil, &info); err != nil {
		return "", func() {}, err
	}
	if !info.OK || info.Result.FilePath == "" {
		return "", func() {}, fmt.Errorf("telegram no devolvió file_path")
	}
	dir, err := os.MkdirTemp("", "nexus-telegram-*")
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, name)
	endpoint := fmt.Sprintf("%s/file/bot%s/%s", b.baseURL, token, info.Result.FilePath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		cleanup()
		return "", func() {}, err
	}
	resp, err := b.client.Do(req)
	if err != nil {
		cleanup()
		return "", func() {}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		cleanup()
		return "", func() {}, fmt.Errorf("telegram file HTTP %d", resp.StatusCode)
	}
	out, err := os.Create(path)
	if err != nil {
		cleanup()
		return "", func() {}, err
	}
	if _, err := io.Copy(out, io.LimitReader(resp.Body, 20<<20)); err != nil {
		out.Close()
		cleanup()
		return "", func() {}, err
	}
	out.Close()
	return path, cleanup, nil
}

func (b *Bot) sendStatus(ctx context.Context, ch planner.TelegramChannel, chatID string) {
	projects, err := b.store.ListProjects(ctx)
	if err != nil {
		_ = b.send(ctx, ch.Token, chatID, "No pude leer los proyectos.")
		return
	}
	var lines []string
	for _, p := range projects {
		plans, _ := b.store.ListPlans(ctx, p.ID)
		var planLines []string
		for _, plan := range plans {
			status := plan.LastRunStatus
			if status == "" {
				status = "sin ejecutar"
			}
			planLines = append(planLines, fmt.Sprintf("%s=%s", plan.Name, status))
		}
		lines = append(lines, fmt.Sprintf("• %s: %s", p.Name, strings.Join(planLines, ", ")))
	}
	if len(lines) == 0 {
		lines = []string{"No hay proyectos todavía."}
	}
	_ = b.send(ctx, ch.Token, chatID, "Estado:\n"+strings.Join(lines, "\n"))
}

// ---- Telegram HTTP ----

type update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *message       `json:"message"`
	CallbackQuery *callbackQuery `json:"callback_query"`
}

type callbackQuery struct {
	ID      string   `json:"id"`
	Data    string   `json:"data"`
	Message *message `json:"message"`
}

type callbackAction struct {
	Kind      string
	RunID     string
	StepID    string
	RequestID string
	Decision  string
	ChatID    string
}

type inlineButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data"`
}

type message struct {
	MessageID int64  `json:"message_id"`
	Text      string `json:"text"`
	Chat      struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
	Voice *struct {
		FileID   string `json:"file_id"`
		Duration int    `json:"duration"`
		MimeType string `json:"mime_type"`
	} `json:"voice"`
	Photo []struct {
		FileID   string `json:"file_id"`
		FileSize int    `json:"file_size"`
		Width    int    `json:"width"`
		Height   int    `json:"height"`
	} `json:"photo"`
}

func (b *Bot) getUpdates(ctx context.Context, token string, offset int64) ([]update, error) {
	q := url.Values{}
	q.Set("timeout", "25")
	if offset > 0 {
		q.Set("offset", fmt.Sprintf("%d", offset))
	}
	var resp struct {
		OK          bool     `json:"ok"`
		Result      []update `json:"result"`
		Description string   `json:"description"`
	}
	if err := b.call(ctx, token, "getUpdates", q, nil, &resp); err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, fmt.Errorf("telegram: %s", resp.Description)
	}
	return resp.Result, nil
}

func (b *Bot) sendButtons(ctx context.Context, token, chatID, text string, rows [][]inlineButton) (int64, error) {
	body := map[string]any{
		"chat_id": chatID, "text": text, "disable_web_page_preview": true,
		"reply_markup": map[string]any{"inline_keyboard": rows},
	}
	var resp struct {
		OK     bool `json:"ok"`
		Result struct {
			MessageID int64 `json:"message_id"`
		} `json:"result"`
		Description string `json:"description"`
	}
	if err := b.call(ctx, token, "sendMessage", nil, body, &resp); err != nil {
		return 0, err
	}
	return resp.Result.MessageID, nil
}

func (b *Bot) editMessage(ctx context.Context, token, chatID string, messageID int64, text string) error {
	body := map[string]any{
		"chat_id": chatID, "message_id": messageID, "text": text,
		"disable_web_page_preview": true,
		"reply_markup":             map[string]any{"inline_keyboard": []any{}},
	}
	var resp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	return b.call(ctx, token, "editMessageText", nil, body, &resp)
}

func (b *Bot) answerCallback(ctx context.Context, token, callbackID, text string) error {
	body := map[string]any{"callback_query_id": callbackID}
	if strings.TrimSpace(text) != "" {
		body["text"] = text
	}
	return b.call(ctx, token, "answerCallbackQuery", nil, body, nil)
}

func (b *Bot) send(ctx context.Context, token, chatID, text string) error {
	for len(text) > 4000 {
		if err := b.send(ctx, token, chatID, text[:4000]); err != nil {
			return err
		}
		text = text[4000:]
	}
	body := map[string]any{"chat_id": chatID, "text": text, "disable_web_page_preview": true}
	var resp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	return b.call(ctx, token, "sendMessage", nil, body, &resp)
}

func (b *Bot) chatAction(ctx context.Context, token, chatID, action string) error {
	body := map[string]any{"chat_id": chatID, "action": action}
	return b.call(ctx, token, "sendChatAction", nil, body, nil)
}

func (b *Bot) call(ctx context.Context, token, method string, query url.Values, body any, out any) error {
	endpoint := fmt.Sprintf("%s/bot%s/%s", b.baseURL, token, method)
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("telegram %s: HTTP %d: %s", method, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}
