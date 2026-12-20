package opencode

import (
	"encoding/json"
	"testing"
)

func TestSessionTokensParseCacheAndReasoning(t *testing.T) {
	var session Session
	raw := `{"id":"ses1","outcome":"succeeded","tokens":{"input":120,"output":30,"reasoning":7,"cache":{"read":90,"write":15}}}`
	if err := json.Unmarshal([]byte(raw), &session); err != nil {
		t.Fatal(err)
	}
	if session.Tokens.Input != 120 || session.Tokens.Output != 30 || session.Tokens.Reasoning != 7 ||
		session.Tokens.Cache.Read != 90 || session.Tokens.Cache.Write != 15 {
		t.Fatalf("tokens = %+v", session.Tokens)
	}
}
