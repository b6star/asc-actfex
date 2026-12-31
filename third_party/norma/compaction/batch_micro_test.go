package compaction

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

func TestDeepSeekMicroCompactBatchesBy20(t *testing.T) {
	rs := &recSummarizer{}
	c := New(Config{
		ContextWindow:         300000,
		MaxOutputTokens:       8000,
		KeepRecent:            2,
		MicroCompactBatchSize: 20,
	}, rs.fn)

	// In the micro-only band (micro=175200, auto=279000, predictive=269000):
	// 1..19 stale results beyond microKeepRecent (5) must NOT clear anything.
	const lastTok = 200000
	for stale := 1; stale < 20; stale++ {
		msgs := manyReadPairs(microKeepRecent + stale)
		out := c.Pre(context.Background(), msgs, lastTok)
		if got := countCleared(out); got != 0 {
			t.Fatalf("stale=%d (<20): cleared=%d, want 0 (prompt cache must stay intact)", stale, got)
		}
		if rs.calls != 0 || boundaryCount(out) != 0 {
			t.Fatalf("stale=%d: unexpected autoCompact (calls=%d boundaries=%d)", stale, rs.calls, boundaryCount(out))
		}
	}

	// At 20 stale results (25 total), all 20 clear at once and the 5 most recent stay intact.
	msgs := manyReadPairs(microKeepRecent + 20)
	out := c.Pre(context.Background(), msgs, lastTok)
	if got := countCleared(out); got != 20 {
		t.Fatalf("stale=20: cleared=%d, want 20", got)
	}
	for i := 0; i < 20; i++ {
		if !strings.Contains(resultText(out[2*i+1].Content[0]), "cleared") {
			t.Fatalf("stale=20: result r%d should be cleared", i)
		}
	}
	for i := 20; i < 25; i++ {
		if strings.Contains(resultText(out[2*i+1].Content[0]), "cleared") {
			t.Fatalf("stale=20: recent result r%d should be preserved", i)
		}
	}

	// Adding 1..19 more results (26..44 total) clears 0 additional results.
	for extra := 1; extra < 20; extra++ {
		grown := append([]llm.Message(nil), out...)
		for j := 0; j < extra; j++ {
			grown = append(grown, toolPair("Read", "n"+strconv.Itoa(j), strings.Repeat("y", 200))...)
		}
		res := c.Pre(context.Background(), grown, lastTok)
		if got := countCleared(res); got != 20 {
			t.Fatalf("extra=%d (<20 new stale): cleared=%d, want 20 (no incremental clear)", extra, got)
		}
	}

	// Adding the 20th new result (45 total) clears the next batch of 20 (40 total cleared).
	batch2 := append([]llm.Message(nil), out...)
	for j := 0; j < 20; j++ {
		batch2 = append(batch2, toolPair("Read", "n"+strconv.Itoa(j), strings.Repeat("y", 200))...)
	}
	res2 := c.Pre(context.Background(), batch2, lastTok)
	if got := countCleared(res2); got != 40 {
		t.Fatalf("second batch of 20: cleared=%d, want 40", got)
	}
	for i := 40; i < 45; i++ {
		if strings.Contains(resultText(res2[2*i+1].Content[0]), "cleared") {
			t.Fatalf("second batch: recent result r%d should be preserved", i)
		}
	}
	if rs.calls != 0 || boundaryCount(res2) != 0 {
		t.Fatalf("batch clearing must not trigger autoCompact (calls=%d boundaries=%d)", rs.calls, boundaryCount(res2))
	}
}

func TestDeepSeekMicroCompactFlushesBeforeAutoCompactWhenUnder20(t *testing.T) {
	t.Run("skips autocompact when flush brings tokens under threshold", func(t *testing.T) {
		rs := &recSummarizer{}
		c := New(Config{
			ContextWindow:         300000,
			MaxOutputTokens:       8000,
			KeepRecent:            2,
			MicroCompactBatchSize: 20,
		}, rs.fn)

		// 5 stale results (<20), small real token footprint.
		msgs := manyReadPairs(microKeepRecent + 5)
		// lastInputTokens is at the autoThreshold (279000) -> force flush first,
		// then re-estimate drops far below threshold -> AutoCompact skipped.
		out := c.Pre(context.Background(), msgs, c.autoThreshold())
		if got := countCleared(out); got != 5 {
			t.Fatalf("expected all 5 pending stale results to be flushed before autoCompact, cleared=%d", got)
		}
		if rs.calls != 0 || boundaryCount(out) != 0 {
			t.Fatalf("autoCompact should be skipped after flush drops tokens below threshold (calls=%d boundaries=%d)", rs.calls, boundaryCount(out))
		}
	})

	t.Run("flushes before summarizing when still over threshold", func(t *testing.T) {
		rs := &recSummarizer{}
		c := New(Config{
			ContextWindow:         32000,
			MaxOutputTokens:       8000,
			KeepRecent:            2,
			MicroCompactBatchSize: 20,
		}, rs.fn)

		// Add 5 stale compactable results (<20) plus large non-compactable user text
		// so that even after flushing the 5 results, tokens stay above autoThreshold.
		msgs := manyReadPairs(microKeepRecent + 5)
		for i := 0; i < 6; i++ {
			msgs = append(msgs, bigMsg(llm.RoleUser, 12000))
		}
		out := c.Pre(context.Background(), msgs, 0)
		if got := countCleared(out); got != 5 {
			t.Fatalf("expected 5 stale results cleared before autoCompact, cleared=%d", got)
		}
		if rs.calls != 1 || boundaryCount(out) != 1 {
			t.Fatalf("autoCompact should run when still over threshold (calls=%d boundaries=%d)", rs.calls, boundaryCount(out))
		}
		// Summarizer input must already contain the cleared tool-result placeholder.
		seenCleared := 0
		for _, m := range rs.last {
			for _, b := range m.Content {
				if b.Type == llm.BlockToolResult && strings.Contains(resultText(b), "cleared") {
					seenCleared++
				}
			}
		}
		if seenCleared != 5 {
			t.Fatalf("summarizer saw %d cleared tool results, want 5", seenCleared)
		}
	})
}

func TestDeepSeekMicroCompactScopesToPostBoundary(t *testing.T) {
	rs := &recSummarizer{}
	c := New(Config{
		ContextWindow:         300000,
		MaxOutputTokens:       8000,
		KeepRecent:            2,
		MicroCompactBatchSize: 20,
	}, rs.fn)

	// 15 stale compactable results before boundary + 10 stale after boundary.
	// Combined would be 25 (>=20), but post-boundary only has 10 (<20).
	var msgs []llm.Message
	msgs = append(msgs, manyReadPairs(microKeepRecent+15)...)
	msgs = append(msgs, llm.BoundaryMessage(llm.BoundaryMeta{Trigger: "auto", PreTokens: 280000}))
	msgs = append(msgs, llm.UserText("summary"))
	msgs = append(msgs, manyReadPairs(microKeepRecent+10)...)

	out := c.Pre(context.Background(), msgs, 200000)
	if got := countCleared(out); got != 0 {
		t.Fatalf("pre-boundary results must not trigger a post-boundary batch clear, cleared=%d", got)
	}
}

func TestDefaultAndGPTOAuthMicroCompactClearsImmediately(t *testing.T) {
	rs := &recSummarizer{}
	// MicroCompactBatchSize=0 preserves existing GPT OAuth / default behavior.
	c := New(Config{
		ContextWindow:   200000,
		MaxOutputTokens: 8000,
		KeepRecent:      2,
	}, rs.fn)

	// Micro-only band: eff=192000, micro=115200, auto=179000, growth=23000 -> predictive>169000.
	const lastTok = 130000
	msgs := manyReadPairs(microKeepRecent)
	out := c.Pre(context.Background(), msgs, lastTok)
	if got := countCleared(out); got != 0 {
		t.Fatalf("at keepRecent: cleared=%d, want 0", got)
	}

	// Each new result immediately clears one stale result (no batching).
	for extra := 1; extra <= 3; extra++ {
		msgs = append(msgs, toolPair("Read", "extra"+strconv.Itoa(extra), strings.Repeat("y", 200))...)
		out = c.Pre(context.Background(), msgs, lastTok)
		if got := countCleared(out); got != extra {
			t.Fatalf("extra=%d: cleared=%d, want %d (immediate clearing)", extra, got, extra)
		}
		msgs = out
	}
	if rs.calls != 0 || boundaryCount(out) != 0 {
		t.Fatalf("unexpected autoCompact (calls=%d boundaries=%d)", rs.calls, boundaryCount(out))
	}
}
