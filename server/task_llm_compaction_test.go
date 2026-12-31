package server

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
)

func TestCompactionConfigResolver(t *testing.T) {
	dsCfg := agent.Config{Format: llm.FormatOpenAI, Model: "deepseek-chat"}
	dsGot := compactionConfigResolver(dsCfg)()
	if dsGot.ContextWindow != 300000 || dsGot.MicroCompactBatchSize != 20 {
		t.Fatalf("deepseek resolver = %+v, want ContextWindow=300000 MicroCompactBatchSize=20", dsGot)
	}

	gptCfg := agent.Config{Format: agent.FormatChatGPT, Model: "gpt-6-sol"}
	gptGot := compactionConfigResolver(gptCfg)()
	if gptGot.ContextWindow != 200000 || gptGot.MicroCompactBatchSize != 0 {
		t.Fatalf("gpt oauth resolver = %+v, want ContextWindow=200000 MicroCompactBatchSize=0", gptGot)
	}
}

func TestTaskLLMCompactionConfigUsesExecutingProfile(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) - skipping", err)
	}
	defer m.Close()

	stamp := time.Now().UnixNano()
	dsID, err := m.pg.SaveProfile(&db.LLMProfile{
		Name:   fmt.Sprintf("ds-compaction-%d", stamp),
		Format: "openai",
		Model:  "deepseek-chat",
		APIKey: "test-key",
	})
	if err != nil {
		t.Fatal(err)
	}
	gptID, err := m.pg.SaveProfile(&db.LLMProfile{
		Name:   fmt.Sprintf("gpt-compaction-%d", stamp),
		Format: "chatgpt",
		Model:  "gpt-6-sol",
	})
	if err != nil {
		_ = m.pg.DeleteProfile(dsID)
		t.Fatal(err)
	}
	dsExplicitID, err := m.pg.SaveProfile(&db.LLMProfile{
		Name:           fmt.Sprintf("ds-explicit-%d", stamp),
		Format:         "openai",
		Model:          "custom-model",
		BaseURL:        "https://api.deepseek.com/v1",
		APIKey:         "test-key",
		ContextWindowK: 128,
	})
	if err != nil {
		_ = m.pg.DeleteProfile(dsID)
		_ = m.pg.DeleteProfile(gptID)
		t.Fatal(err)
	}
	task, err := m.CreateTaskWithOptions("compaction profile routing", "verify executing profile policy", db.TaskCreateOptions{
		LLMProfileIDs: []int64{dsID, gptID},
	})
	if err != nil {
		_ = m.pg.DeleteProfile(dsID)
		_ = m.pg.DeleteProfile(gptID)
		_ = m.pg.DeleteProfile(dsExplicitID)
		t.Fatal(err)
	}
	defer func() {
		_, _ = m.DeleteTask(task.ID, DeleteTaskOptions{})
		_ = m.pg.SetAgentLLMProfile("worker", nil)
		_ = m.pg.DeleteProfile(dsID)
		_ = m.pg.DeleteProfile(gptID)
		_ = m.pg.DeleteProfile(dsExplicitID)
	}()

	s := &Server{
		m:             m,
		provByProfile: map[int64]*provEntry{},
		llmOn:         true,
		llmProv:       &scriptedLLMProvider{},
		llmCfg:        agent.Config{Format: llm.FormatAnthropic, Model: "claude-opus-4-8"},
	}
	rt := &taskLLMRuntime{s: s, taskID: task.ID, agentKey: "worker"}

	// Active head is DeepSeek (0 -> 300K, batch 20), NOT chain minimum (200K).
	got := rt.CompactionConfigFor(context.Background())
	if got.ContextWindow != 300000 || got.MicroCompactBatchSize != 20 {
		t.Fatalf("active deepseek = %+v, want 300000 / batch 20", got)
	}
	if w := rt.CompactionWindow(); w != 300000 {
		t.Fatalf("CompactionWindow() = %d, want 300000", w)
	}

	// Per-run pin to GPT OAuth in the same chain switches to 200K / batch 0.
	pinned := rt.CompactionConfigFor(withLLMProfilePin(context.Background(), gptID))
	if pinned.ContextWindow != 200000 || pinned.MicroCompactBatchSize != 0 {
		t.Fatalf("pinned gpt oauth = %+v, want 200000 / batch 0", pinned)
	}

	// Switching the task's active profile to GPT OAuth switches default resolution.
	if _, err := m.ReplaceTaskLLMProfiles(task.ID, []int64{dsID, gptID}, gptID); err != nil {
		t.Fatal(err)
	}
	got = rt.CompactionConfigFor(context.Background())
	if got.ContextWindow != 200000 || got.MicroCompactBatchSize != 0 {
		t.Fatalf("active gpt oauth = %+v, want 200000 / batch 0", got)
	}

	// Agent binding outranks task chain; explicit ContextWindowK overrides 300K.
	if err := m.pg.SetAgentLLMProfile("worker", &dsExplicitID); err != nil {
		t.Fatal(err)
	}
	got = rt.CompactionConfigFor(context.Background())
	if got.ContextWindow != 128000 || got.MicroCompactBatchSize != 20 {
		t.Fatalf("agent-bound explicit deepseek = %+v, want 128000 / batch 20", got)
	}
	if w := rt.CompactionWindow(); w != 128000 {
		t.Fatalf("CompactionWindow() bound = %d, want 128000", w)
	}

	// Clearing binding and chain falls back to global config.
	if err := m.pg.SetAgentLLMProfile("worker", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReplaceTaskLLMProfiles(task.ID, nil, 0); err != nil {
		t.Fatal(err)
	}
	s.llmCfg = agent.Config{Format: llm.FormatOpenAI, Model: "deepseek-reasoner"}
	got = rt.CompactionConfigFor(context.Background())
	if got.ContextWindow != 300000 || got.MicroCompactBatchSize != 20 {
		t.Fatalf("global deepseek fallback = %+v, want 300000 / batch 20", got)
	}
}
