package agent

import (
	"testing"

	"github.com/Autumn-27/norma/llm"
)

func TestDeepSeekDetectionAndCompactionConfig(t *testing.T) {
	cases := []struct {
		name      string
		cfg       Config
		wantDS    bool
		wantWin   int
		wantBatch int
	}{
		{
			name:      "deepseek model name default 300K batch 20",
			cfg:       Config{Format: llm.FormatOpenAI, Model: "deepseek-chat"},
			wantDS:    true,
			wantWin:   300000,
			wantBatch: 20,
		},
		{
			name:      "deepseek reasoner mixed case default 300K batch 20",
			cfg:       Config{Format: llm.FormatAnthropic, Model: "DeepSeek-Reasoner"},
			wantDS:    true,
			wantWin:   300000,
			wantBatch: 20,
		},
		{
			name:      "deepseek v3 model name",
			cfg:       Config{Format: llm.FormatOpenAI, Model: "DeepSeek-V3"},
			wantDS:    true,
			wantWin:   300000,
			wantBatch: 20,
		},
		{
			name:      "deepseek detected by base URL (openai endpoint)",
			cfg:       Config{Format: llm.FormatOpenAI, Model: "custom-alias", BaseURL: "https://api.deepseek.com/v1"},
			wantDS:    true,
			wantWin:   300000,
			wantBatch: 20,
		},
		{
			name:      "deepseek detected by base URL (anthropic endpoint)",
			cfg:       Config{Format: llm.FormatAnthropic, Model: "custom-alias", BaseURL: "https://api.deepseek.com/anthropic"},
			wantDS:    true,
			wantWin:   300000,
			wantBatch: 20,
		},
		{
			name:      "deepseek explicit context window overrides 300K",
			cfg:       Config{Format: llm.FormatOpenAI, Model: "deepseek-chat", ContextWindowK: 128},
			wantDS:    true,
			wantWin:   128000,
			wantBatch: 20,
		},
		{
			name:      "deepseek explicit larger context window overrides 300K",
			cfg:       Config{Format: llm.FormatOpenAI, Model: "deepseek-chat", ContextWindowK: 500},
			wantDS:    true,
			wantWin:   500000,
			wantBatch: 20,
		},
		{
			name:      "gpt oauth default 200K immediate clearing",
			cfg:       Config{Format: FormatChatGPT, Model: "gpt-6-sol", BaseURL: DefaultChatGPTBaseURL},
			wantDS:    false,
			wantWin:   200000,
			wantBatch: 0,
		},
		{
			name:      "gpt oauth never treated as deepseek even with deepseek string",
			cfg:       Config{Format: FormatChatGPT, Model: "deepseek-proxy-alias", BaseURL: "https://deepseek.example.com/v1"},
			wantDS:    false,
			wantWin:   200000,
			wantBatch: 0,
		},
		{
			name:      "gpt oauth explicit context window honored",
			cfg:       Config{Format: FormatChatGPT, Model: "gpt-6-sol", ContextWindowK: 400},
			wantDS:    false,
			wantWin:   400000,
			wantBatch: 0,
		},
		{
			name:      "anthropic default unchanged",
			cfg:       Config{Format: llm.FormatAnthropic, Model: "claude-opus-4-8"},
			wantDS:    false,
			wantWin:   200000,
			wantBatch: 0,
		},
		{
			name:      "openai default unchanged",
			cfg:       Config{Format: llm.FormatOpenAI, Model: "gpt-4o"},
			wantDS:    false,
			wantWin:   200000,
			wantBatch: 0,
		},
		{
			name:      "ollama default unchanged",
			cfg:       Config{Format: FormatOllama, Model: "llama3.2", BaseURL: DefaultOllamaBaseURL},
			wantDS:    false,
			wantWin:   200000,
			wantBatch: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.IsDeepSeek(); got != tc.wantDS {
				t.Fatalf("IsDeepSeek() = %v, want %v", got, tc.wantDS)
			}
			if got := tc.cfg.CompactionWindow(); got != tc.wantWin {
				t.Fatalf("CompactionWindow() = %d, want %d", got, tc.wantWin)
			}
			if got := tc.cfg.MicroCompactBatchSize(); got != tc.wantBatch {
				t.Fatalf("MicroCompactBatchSize() = %d, want %d", got, tc.wantBatch)
			}
			cc := tc.cfg.CompactionConfig()
			if cc == nil || cc.ContextWindow != tc.wantWin || cc.MicroCompactBatchSize != tc.wantBatch {
				t.Fatalf("CompactionConfig() = %+v, want ContextWindow=%d MicroCompactBatchSize=%d", cc, tc.wantWin, tc.wantBatch)
			}
		})
	}
}
