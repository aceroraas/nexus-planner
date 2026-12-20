package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"nexus/desktop/internal/nexusapi"
)

// assistantEpochFake serves a mutable global chat; hooks let a test simulate
// a mutation landing while a poll/open request is in flight.
type assistantEpochFake struct {
	mu       sync.Mutex
	messages []map[string]any
	job      string
	onJob    func()
	sendGate chan struct{}
	sendErr  bool
	resends  int
}

func (f *assistantEpochFake) server() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /api/assistant/global/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": f.messages})
		case "GET /api/assistant/global/job":
			if f.onJob != nil {
				hook := f.onJob
				f.onJob = nil
				// Simulate a mutation completing mid-poll: the epoch moves
				// and this response is now stale.
				hook()
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"job": map[string]any{"id": "j1", "status": f.job}})
		case "GET /api/assistant/global/permissions":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}})
		case "POST /api/assistant/global/messages":
			if f.sendGate != nil {
				gate := f.sendGate
				f.mu.Unlock()
				<-gate
				f.mu.Lock()
			}
			if f.sendErr {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "daemon caído"})
				return
			}
			user := map[string]any{"id": "m3", "role": "user", "content": "nuevo", "actions": "[]", "created_at": "2026-12-13T10:01:00Z"}
			f.messages = append(f.messages, user)
			f.job = "running"
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user": user, "job": map[string]any{"id": "j2", "status": "running"},
			})
		case "POST /api/assistant/global/messages/m1/resend":
			f.resends++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user": map[string]any{"id": "m9", "role": "user", "content": "hola", "actions": "[]", "created_at": "2026-12-13T10:02:00Z"},
				"job":  map[string]any{"id": "j3", "status": "running"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
}

func epochFakeMessages() []map[string]any {
	return []map[string]any{
		{"id": "m1", "role": "user", "content": "hola", "actions": "[]", "created_at": "2026-12-13T10:00:00Z"},
		{"id": "m2", "role": "assistant", "content": "listo", "actions": "[]", "created_at": "2026-12-13T10:00:05Z"},
	}
}

func openEpochAssistant(t *testing.T, fake *assistantEpochFake) (*App, *httptest.Server) {
	t.Helper()
	server := fake.server()
	a := New(nexusapi.New(server.URL, "nexus", ""))
	a.openAssistant()
	waitState(t, a, "historial cargado", func(st state) bool {
		return st.screen == screenAssistant && !st.loading && len(st.assistantMessages) == 2
	})
	return a, server
}

// (h) A poll that started before a mutation must not resurrect cleared
// history or flip a running job back to idle.
func TestAssistantPollEpochDoesNotOverwriteMutation(t *testing.T) {
	fake := &assistantEpochFake{messages: epochFakeMessages(), job: "idle"}
	a, server := openEpochAssistant(t, fake)
	defer server.Close()

	// Post-mutation state: history cleared, job running.
	a.post(func(st *state) {
		st.assistantMessages = nil
		st.assistantJob = nexusapi.AssistantJob{ID: "j2", Status: "running"}
	})
	// The in-flight poll returns the pre-mutation snapshot; the hook bumps
	// the epoch as the mutation would.
	fake.mu.Lock()
	fake.onJob = func() { a.assistantEpoch.Add(1) }
	fake.mu.Unlock()
	a.refreshAssistant()
	st := a.snapshot()
	if len(st.assistantMessages) != 0 {
		t.Fatalf("poll viejo resucitó el historial: %+v", st.assistantMessages)
	}
	if !st.assistantJob.Running() {
		t.Fatalf("poll viejo pisó el job running: %+v", st.assistantJob)
	}

	// Same for open: a stale open load must not overwrite post-mutation state.
	fake.mu.Lock()
	fake.onJob = func() { a.assistantEpoch.Add(1) }
	fake.mu.Unlock()
	a.openAssistant()
	waitState(t, a, "open descartado sin loading pegado", func(st state) bool { return !st.loading })
	st = a.snapshot()
	if len(st.assistantMessages) != 0 || !st.assistantJob.Running() {
		t.Fatalf("open viejo pisó el estado: msgs=%+v job=%+v", st.assistantMessages, st.assistantJob)
	}
}

// (k) Confirmations are invalidated when the last message changes or a job
// starts; confirming then is a visible error, never a silent no-op or a
// stale resend.
func TestAssistantConfirmInvalidatedByNewTurnAndRunningJob(t *testing.T) {
	fake := &assistantEpochFake{messages: epochFakeMessages(), job: "idle"}
	a, server := openEpochAssistant(t, fake)
	defer server.Close()

	a.requestAssistantAction("resend", "m1")
	if st := a.snapshot(); st.assistantConfirmMode != "resend" {
		t.Fatalf("confirmación no abierta: %+v", st)
	}
	// External turn arrives; the poll (which now fetches history while a
	// confirmation is open) must invalidate it with a visible error.
	fake.mu.Lock()
	fake.messages = append(fake.messages, map[string]any{
		"id": "external-1", "role": "user", "content": "turno externo", "actions": "[]", "created_at": "2026-12-13T10:03:00Z",
	})
	fake.mu.Unlock()
	a.refreshAssistant()
	st := a.snapshot()
	if st.assistantConfirmMode != "" || !strings.Contains(st.err, "cancelé la confirmación") {
		t.Fatalf("confirmación no invalidada: mode=%q err=%q", st.assistantConfirmMode, st.err)
	}

	// Confirming while a job runs: visible error, no resend sent.
	a.post(func(st *state) {
		st.assistantMessages = []nexusapi.AssistantMessage{
			{ID: "m1", Role: "user", Content: "hola"},
			{ID: "m2", Role: "assistant", Content: "listo"},
		}
		st.assistantJob = nexusapi.AssistantJob{Status: "idle"}
		st.err = ""
	})
	a.requestAssistantAction("resend", "m1")
	a.post(func(st *state) { st.assistantJob = nexusapi.AssistantJob{ID: "j9", Status: "running"} })
	a.confirmAssistantAction()
	st = a.snapshot()
	if st.assistantConfirmMode != "" || !strings.Contains(st.err, "está respondiendo") {
		t.Fatalf("confirmar con job corriendo fue no-op silencioso: mode=%q err=%q", st.assistantConfirmMode, st.err)
	}
	fake.mu.Lock()
	resends := fake.resends
	fake.mu.Unlock()
	if resends != 0 {
		t.Fatalf("se envió un resend con el job corriendo: %d", resends)
	}
}

// (k) A send error must not overwrite a new draft typed while sending.
func TestAssistantSendErrorKeepsNewDraft(t *testing.T) {
	fake := &assistantEpochFake{messages: epochFakeMessages(), job: "idle", sendErr: true}
	a, server := openEpochAssistant(t, fake)
	defer server.Close()

	gate := make(chan struct{})
	fake.mu.Lock()
	fake.sendGate = gate
	fake.mu.Unlock()
	a.assistantDraft.Set("mensaje que falla")
	a.sendAssistant()
	// New draft typed while the send is in flight.
	a.assistantDraft.Set("borrador nuevo")
	close(gate)
	waitState(t, a, "error de envío visible", func(st state) bool {
		return !st.busy && strings.Contains(st.err, "No pude enviar")
	})
	if got := a.assistantDraft.Peek(); got != "borrador nuevo" {
		t.Fatalf("el error pisó el borrador nuevo: %q", got)
	}
	// Without a new draft, the failed text comes back.
	fake.mu.Lock()
	fake.sendGate = nil
	fake.mu.Unlock()
	a.assistantDraft.Set("otro que falla")
	a.sendAssistant()
	waitState(t, a, "segundo error de envío visible", func(st state) bool {
		return !st.busy && strings.Contains(st.err, "No pude enviar")
	})
	if got := a.assistantDraft.Peek(); got != "otro que falla" {
		t.Fatalf("el texto fallido no volvió al composer: %q", got)
	}
}
