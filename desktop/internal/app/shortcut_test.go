package app

import (
	"testing"

	"nexus/desktop/internal/nexusapi"
)

func TestOpenAssistantFromShortcut(t *testing.T) {
	a := New(nexusapi.New("http://127.0.0.1:1", "nexus", ""))
	a.state.Set(state{screen: screenTaskEditor})
	a.OpenAssistantFromShortcut()
	if st := a.snapshot(); st.screen != screenTaskEditor {
		t.Fatalf("el atajo salió de un editor: %v", st.screen)
	}

	a.state.Set(state{screen: screenHome})
	a.OpenAssistantFromShortcut()
	waitState(t, a, "asistente", func(st state) bool { return st.screen == screenAssistant && !st.loading })
}
