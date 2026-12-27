package agent

import (
	"strings"
	"testing"

	"github.com/Autumn-27/norma/harness"
)

func TestMainReviewWrapupRetainsDeadlineJudgment(t *testing.T) {
	settlement := wrapupSettlementForMainReview(true)
	if settlement == nil || strings.Contains(settlement.Prompt, "TodoWrite") {
		t.Fatalf("unified review has an invalid round prompt: %+v", settlement)
	}
	if !strings.Contains(settlement.PromptByReason[harness.ReasonTimeout], "final goal judgment") {
		t.Fatalf("task timeout no longer asks for final judgment: %+v", settlement.PromptByReason)
	}
}
