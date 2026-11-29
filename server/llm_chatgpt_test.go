package server

import (
	"testing"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/internal/chatgptcheck"
)

// TestApplyChatGPTAuth locks the server-side wiring: only the chatgpt format gets
// the rotating OAuth token source, while API-key formats keep a nil TokenSource
// (and therefore their static key). No database is needed.
func TestApplyChatGPTAuth(t *testing.T) {
	s := &Server{chatGPTCheck: chatGPTCheckState{
		store: chatgptcheck.NewStore(t.TempDir(), []byte("test-server-key")),
	}}

	var chatgpt agent.Config
	s.applyChatGPTAuth(&chatgpt, "chatgpt")
	if chatgpt.TokenSource == nil {
		t.Fatal("chatgpt profile must get a TokenSource")
	}

	var apiKey agent.Config
	s.applyChatGPTAuth(&apiKey, "openai-responses")
	if apiKey.TokenSource != nil {
		t.Fatal("API-key profile must not get a TokenSource")
	}

	// The token source must surface the un-connected state as a sign-in error
	// (not a raw file-not-found) so callers can guide the user to reconnect.
	if _, err := chatgpt.TokenSource(t.Context()); err == nil {
		t.Fatal("expected an error when no ChatGPT connection is saved")
	}
}
