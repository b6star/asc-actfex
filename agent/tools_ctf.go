package agent

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

// Only the planner requests this build-verified inventory. The category is a
// map key, never a file name or a command supplied by the model.
func lookupCTFTools(catalogPath string) actool.CoreTool {
	return readTool("lookup_ctf_tools",
		"Look up one category of preinstalled commands and Python imports in the ACTFEX image only when a specific tool choice is unclear or a worker reports a missing dependency. This is a build inventory, not a live probe.",
		obj(map[string]any{
			"category": map[string]any{"type": "string", "enum": []string{"files", "image", "forensics", "binary", "crypto", "web"}},
		}, "category"),
		func(_ context.Context, raw json.RawMessage) (actool.Result, error) {
			var input struct {
				Category string `json:"category"`
			}
			if err := json.Unmarshal(raw, &input); err != nil || input.Category == "" {
				return actool.Errorf("one CTF tool category is required"), nil
			}
			data, err := os.ReadFile(catalogPath)
			var catalog map[string]json.RawMessage
			if err != nil || json.Unmarshal(data, &catalog) != nil {
				return actool.Errorf("CTF tool inventory unavailable in this environment"), nil
			}
			group, ok := catalog[input.Category]
			if !ok {
				return actool.Errorf("unknown CTF tool category"), nil
			}
			return jsonResult(group)
		})
}

// challengeRecords exposes the complete task-local lineage to workers and the
// planner. The API and this tool use the same DB validation and transaction.
func (t *ToolSet) challengeRecords() actool.CoreTool {
	return t.readExpTool("list_challenge_records",
		"Read this challenge's artifacts, instances, attempts, evidence, facts and flag candidates. Inspect attempts before repeating a method; records are task-local.",
		obj(map[string]any{"kind": str("Optional record kind filter; empty returns all kinds")}),
		func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
			if t.taskID <= 0 {
				return actool.Errorf("task context required"), nil
			}
			var input struct {
				Kind string `json:"kind"`
			}
			if err := json.Unmarshal(raw, &input); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			records, err := t.ts.ListCTFReview(ctx, t.taskID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if input.Kind != "" {
				filtered := make([]db.CTFReviewRecord, 0)
				for _, record := range records {
					if record.Kind == input.Kind {
						filtered = append(filtered, record)
					}
				}
				records = filtered
			}
			return jsonResult(map[string]any{"records": records, "count": len(records)})
		})
}

func (t *ToolSet) recordChallenge() actool.CoreTool {
	metadata := obj(map[string]any{
		"path": str("Artifact path"), "sha256": str("Artifact SHA-256 hex digest"),
		"bytes": intp("Artifact size in bytes"), "source": str("Where the artifact or evidence came from"),
		"method": str("Attempt method"), "conditions": str("Specific parameters and conditions"),
		"result": str("Observed attempt outcome"), "reason": str("Failure reason or independent verification basis"),
		"activity_id": idp("Existing execution activity entry ID"),
		"intent_id":   idp("Assigned intent ID; for attempts"),
		"state":       str("Attempt: succeeded/failed/inconclusive; fact: observed/inferred/verified/contradicted; candidate: pending/verified/rejected"),
		"value":       str("Flag candidate value"), "location": str("Discovery location"),
		"transforms":     str("Transform chain used to derive the candidate"),
		"link_direction": str("Optional asset link arrow: forward (default) or both"),
	})
	return t.writeExpTool("record_challenge",
		"Record one task-local CTF asset, attempt, evidence, fact or flag candidate. Use parent_id for artifact derivation and Attempt→Evidence→Fact→FlagCandidate lineage. For attempt, supply asset_record_id, method, conditions, result, state and intent_id. A repeated method/conditions/target requires parent_id pointing to new evidence. Format matching never verifies a candidate and this tool never submits one.",
		obj(map[string]any{
			"kind":  map[string]any{"type": "string", "enum": []string{"artifact", "instance", "resource", "web_asset", "attempt", "evidence", "fact", "flag_candidate"}},
			"title": str("Short graph node title"), "description": str("Detailed observation or explanation"),
			"parent_id": idp("Parent challenge record ID"), "asset_record_id": idp("Target or related challenge asset record ID"),
			"web_asset_id": idp("Existing task-linked Service or Endpoint asset ID; web_asset kind only"),
			"metadata":     metadata,
		}, "kind", "title", "metadata"),
		func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
			if t.taskID <= 0 {
				return actool.Errorf("task context required"), nil
			}
			var record db.CTFReviewRecord
			if err := json.Unmarshal(raw, &record); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if (record.Kind == "fact" && (record.Metadata.State == "verified" || record.Metadata.State == "contradicted")) ||
				(record.Kind == "flag_candidate" && record.Metadata.State != "pending") {
				return actool.Errorf("agent records stay observed/inferred or pending; an operator must review verification or rejection"), nil
			}
			if record.Kind == "attempt" && record.Metadata.IntentID == nil && t.ownerNode > 0 {
				id := t.ownerNode
				record.Metadata.IntentID = &id
			}
			saved, err := t.ts.AddCTFReview(ctx, t.taskID, record)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			t.writes.CTF++
			return jsonResult(saved)
		})
}

// plannerChallengeAttempts puts a small attempt index in every planning round.
// The agent can fetch the full chain with list_challenge_records when needed.
func (t *ToolSet) plannerChallengeAttempts(ctx context.Context) string {
	if t.ts == nil || t.taskID <= 0 {
		return ""
	}
	attempts, err := t.ts.RecentCTFAttempts(ctx, t.taskID, 30)
	if err != nil || len(attempts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n[Challenge attempt history, newest first; inspect before dispatching duplicate work]:")
	for _, a := range attempts {
		b.WriteString("\n- #")
		b.WriteString(strconv.FormatInt(a.ID, 10))
		b.WriteString(" asset #")
		if a.AssetRecordID != nil {
			b.WriteString(strconv.FormatInt(*a.AssetRecordID, 10))
		} else {
			b.WriteString("?")
		}
		b.WriteString(" method=")
		b.WriteString(a.Metadata.Method)
		b.WriteString(" conditions=")
		b.WriteString(a.Metadata.Conditions)
		b.WriteString(" state=")
		b.WriteString(a.Metadata.State)
		b.WriteString(" result=")
		b.WriteString(a.Metadata.Result)
		if a.Metadata.Reason != "" {
			b.WriteString(" reason=")
			b.WriteString(a.Metadata.Reason)
		}
	}
	return b.String()
}
