package server

import (
	"context"
	"encoding/json"
	"log"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// recordWorkerReport persists the structured Main Controller handoff for one
// settled worker run. It is derived from the worker's final result when the
// worker did not provide a richer structured report; a terminal stop without a
// result records an explicit no_report row. The write is idempotent by content
// hash, so retries and re-sent reports are stored at most once.
func (e *Engine) recordWorkerReport(t *Task, intent *db.Node, name, state string, runErr error) {
	if t == nil || intent == nil || t.Store == nil {
		return
	}
	taskID, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil || taskID <= 0 {
		return
	}
	question := ""
	if intent != nil {
		var payload map[string]any
		if json.Unmarshal(intent.Payload, &payload) == nil {
			if s, ok := payload["summary"].(string); ok && strings.TrimSpace(s) != "" {
				question = s
			} else if s, ok := payload["text"].(string); ok {
				question = s
			}
		}
	}
	report := db.WorkerReport{
		IntentID:    intent.ID,
		Worker:      name,
		Question:    question,
		ReportState: "reported",
	}
	result, ok, resultErr := t.Store.LatestResultActivity(intent.ID)
	if resultErr != nil {
		log.Printf("[worker %s] task %s intent #%d could not read result for report: %v", name, t.ID, intent.ID, resultErr)
	}
	if ok && result != nil {
		report.Observations = result.Detail
		if strings.TrimSpace(report.Observations) == "" {
			report.Observations = result.Summary
		}
		report.Interpretation = "Worker settled with state " + state
		if result.IsError {
			report.Interpretation += " (result reported an error)"
		}
		if runErr != nil {
			report.Unconfirmed = "Run error: " + runErr.Error()
		} else if state != "done" {
			report.Unconfirmed = "Intent ended as " + state + "; the assigned question may not be fully resolved."
		}
	} else {
		report.ReportState = "no_report"
		report.Observations = "No worker result report was recorded."
		report.Interpretation = "Worker stopped without a final report (state " + state + ")."
		report.Unconfirmed = "No report from this worker."
	}
	if edges, err := t.Store.EdgesTouching([]int64{intent.ID}); err == nil {
		var evidence []int64
		for _, edge := range edges {
			if edge.From == intent.ID && edge.Rel == db.RelYields {
				evidence = append(evidence, edge.To)
			}
		}
		report.EvidenceIDs = evidence
	}
	if _, _, err := t.Store.AppendWorkerReport(context.Background(), taskID, report); err != nil {
		log.Printf("[worker %s] task %s intent #%d could not persist report: %v", name, t.ID, intent.ID, err)
	}
}
