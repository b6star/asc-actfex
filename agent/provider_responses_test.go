package agent

import (
	"context"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

// TestConfigFromOpenAIResponses locks the openai-responses format wiring:
// ConfigFrom resolves the Responses format, strips a full /responses endpoint
// back to the API base, and Provider() round-trips the short name. NewProvider
// must build a working provider for it.
func TestConfigFromOpenAIResponses(t *testing.T) {
	c := ConfigFrom("openai-responses", "gpt-5", "https://gw.example/v1/responses", "sk-x", "")
	if c.Format != llm.FormatOpenAIResponses {
		t.Fatalf("format=%v, want FormatOpenAIResponses", c.Format)
	}
	if c.BaseURL != "https://gw.example/v1" {
		t.Fatalf("base_url=%q, want the /responses suffix stripped", c.BaseURL)
	}
	if c.Provider() != "openai-responses" {
		t.Fatalf("Provider()=%q", c.Provider())
	}
	if !c.Stream { // default streaming preserved
		t.Fatal("Stream should default true")
	}
	if _, err := c.NewProvider(); err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
}

// TestConfigFromChatGPT locks the OAuth-backed ChatGPT mapping: it is a distinct
// format that needs no static key, defaults to the OpenAI API base and a Responses
// model, strips a full /responses endpoint, and builds a provider without a key.
func TestConfigFromChatGPT(t *testing.T) {
	c := ConfigFrom("chatgpt", "", "", "", "")
	if c.Format != FormatChatGPT {
		t.Fatalf("format=%v, want FormatChatGPT", c.Format)
	}
	if c.BaseURL != DefaultChatGPTBaseURL {
		t.Fatalf("base_url=%q, want %q", c.BaseURL, DefaultChatGPTBaseURL)
	}
	if c.Model != "gpt-6-sol" {
		t.Fatalf("model=%q, want gpt-6-sol", c.Model)
	}
	if c.NeedsAPIKey() {
		t.Fatal("chatgpt must not require a static API key")
	}
	if c.Provider() != "chatgpt" {
		t.Fatalf("Provider()=%q", c.Provider())
	}
	if _, err := c.NewProvider(); err != nil {
		t.Fatalf("NewProvider: %v", err)
	}

	full := ConfigFrom("chatgpt", "gpt-6-sol", "https://api.openai.com/v1/responses", "", "")
	if full.BaseURL != DefaultChatGPTBaseURL {
		t.Fatalf("full endpoint base_url=%q, want the /responses suffix stripped", full.BaseURL)
	}

	// Same must ignore the TokenSource closure identity: a rebuilt equivalent
	// config with a different closure still matches.
	withToken := full
	withToken.TokenSource = func(_ context.Context) (string, error) { return "a", nil }
	rebuilt := full
	rebuilt.TokenSource = func(_ context.Context) (string, error) { return "b", nil }
	if !withToken.Same(rebuilt) {
		t.Fatal("Same should treat equivalent configs with different closures as equal")
	}
	if (Config{}).Same(withToken) {
		t.Fatal("Same must distinguish a nil TokenSource from a set one")
	}
}
