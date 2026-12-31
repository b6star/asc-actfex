package db

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
)

// TaskAnalysisGroups are the stable, independently selectable parts of an
// analysis export. Transcripts and workspace logs are added by the server.
var TaskAnalysisGroups = []string{
	"overview", "graph", "activity", "planning", "findings", "llm", "usage",
	"side_questions", "interception", "credentials", "transcripts", "logs",
}

type taskAnalysisTable struct {
	group string
	name  string
	query string
	args  []any
}

// WriteTaskAnalysisTables exports only selected tables from one consistent,
// read-only database snapshot. open creates a JSON file in the caller's ZIP.
func (d *DB) WriteTaskAnalysisTables(ctx context.Context, taskID int64, selected map[string]bool, open func(string) (io.Writer, error)) (int64, map[string]int64, error) {
	tx, err := d.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	var expID int64
	if err := tx.QueryRowContext(ctx, `SELECT exploration_id FROM tasks WHERE id=$1 AND deleted_at IS NULL`, taskID).Scan(&expID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil, ErrTaskArchiveNotFound
		}
		return 0, nil, err
	}
	tables := []taskAnalysisTable{
		{"overview", "tasks", `SELECT * FROM tasks WHERE id=$1`, []any{taskID}},
		{"overview", "explorations", `SELECT * FROM explorations WHERE id=$1`, []any{expID}},
		{"overview", "task_scope", `SELECT * FROM task_scope WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"overview", "task_constraints", `SELECT * FROM task_constraints WHERE exploration_id=$1 ORDER BY id`, []any{expID}},
		{"overview", "task_relations", `SELECT * FROM task_relations WHERE task_id=$1 ORDER BY created_at,source_task_id`, []any{taskID}},
		{"overview", "task_llm_profiles", `SELECT * FROM task_llm_profiles WHERE task_id=$1 ORDER BY position`, []any{taskID}},
		{"overview", "task_worker_limits", `SELECT * FROM task_worker_limits WHERE task_id=$1`, []any{taskID}},
		{"overview", "main_sessions", `SELECT * FROM main_sessions WHERE exploration_id=$1 ORDER BY seq`, []any{expID}},
		{"graph", "exploration_nodes", `SELECT * FROM exploration_nodes WHERE exploration_id=$1 ORDER BY id`, []any{expID}},
		{"graph", "exploration_edges", `SELECT * FROM exploration_edges WHERE exploration_id=$1 ORDER BY src_id,dst_id`, []any{expID}},
		{"graph", "exploration_anchors", `SELECT a.* FROM exploration_anchors a JOIN exploration_nodes n ON n.id=a.node_id WHERE n.exploration_id=$1 ORDER BY a.node_id,a.asset_id`, []any{expID}},
		{"graph", "task_asset_links", `SELECT * FROM task_asset_links WHERE task_id=$1 ORDER BY asset_id`, []any{taskID}},
		{"graph", "assets", `SELECT asset.* FROM assets asset WHERE asset.id IN (` + archiveAssetIDsQuery() + `) ORDER BY asset.id`, []any{taskID, expID}},
		{"graph", "ctf_review_records", `SELECT * FROM ctf_review_records WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"graph", "coverage_ledger", `SELECT * FROM coverage_ledger WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"graph", "coverage_ledger_history", `SELECT * FROM coverage_ledger_history WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"activity", "activity", `SELECT * FROM activity WHERE exploration_id=$1 ORDER BY id`, []any{expID}},
		{"planning", "task_plans", `SELECT * FROM task_plans WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"planning", "task_worker_reports", `SELECT * FROM task_worker_reports WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"planning", "task_plan_reports", `SELECT pr.* FROM task_plan_reports pr JOIN task_plans p ON p.id=pr.plan_id WHERE p.task_id=$1 ORDER BY pr.plan_id,pr.report_id`, []any{taskID}},
		{"findings", "findings", `SELECT * FROM findings WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"findings", "finding_retests", `SELECT r.* FROM finding_retests r JOIN findings f ON f.id=r.finding_id WHERE f.task_id=$1 ORDER BY r.id`, []any{taskID}},
		{"findings", "finding_traffic_bindings", `SELECT b.* FROM finding_traffic_bindings b JOIN findings f ON f.id=b.finding_id WHERE f.task_id=$1 ORDER BY b.finding_id,b.position,b.id`, []any{taskID}},
		{"findings", "traffic_evidence_snapshots", `SELECT s.* FROM traffic_evidence_snapshots s WHERE EXISTS(SELECT 1 FROM finding_traffic_bindings b JOIN findings f ON f.id=b.finding_id WHERE b.snapshot_id=s.id AND f.task_id=$1) ORDER BY s.id`, []any{taskID}},
		{"llm", "llm_records", `SELECT * FROM llm_records WHERE COALESCE(task_id,'')=$1 ORDER BY id`, []any{fmt.Sprint(taskID)}},
		{"usage", "llm_usage", `SELECT * FROM llm_usage WHERE COALESCE(task_id,'')=$1 OR exploration_id=$2 ORDER BY id`, []any{fmt.Sprint(taskID), expID}},
		{"usage", "tool_usage", `SELECT * FROM tool_usage WHERE task_id=$1 OR exploration_id=$2 ORDER BY id`, []any{taskID, expID}},
		{"usage", "skill_usage", `SELECT * FROM skill_usage WHERE task_id=$1 OR exploration_id=$2 ORDER BY id`, []any{taskID, expID}},
		{"side_questions", "side_question_sessions", `SELECT * FROM side_question_sessions WHERE task_id=$1 ORDER BY session_key`, []any{taskID}},
		{"side_questions", "side_question_requests", `SELECT r.* FROM side_question_requests r JOIN side_question_sessions s ON s.session_key=r.session_key WHERE s.task_id=$1 ORDER BY r.ordinal`, []any{taskID}},
		{"interception", "intercept_pending", `SELECT * FROM intercept_pending WHERE COALESCE(task_id,'')=$1 ORDER BY id`, []any{fmt.Sprint(taskID)}},
		{"interception", "task_intercept_rules", `SELECT * FROM task_intercept_rules WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"interception", "target_pins", `SELECT * FROM target_pins WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"credentials", "task_credentials", `SELECT * FROM task_credentials WHERE task_id=$1 ORDER BY id`, []any{taskID}},
	}
	counts := make(map[string]int64)
	for _, table := range tables {
		if !selected[table.group] {
			continue
		}
		writer, err := open("database/" + table.group + "/" + table.name + ".json")
		if err != nil {
			return 0, nil, err
		}
		count, err := writeTaskAnalysisRows(ctx, tx, writer, table.query, table.args...)
		if err != nil {
			return 0, nil, fmt.Errorf("export %s: %w", table.name, err)
		}
		counts[table.name] = count
	}
	return expID, counts, tx.Commit()
}

func writeTaskAnalysisRows(ctx context.Context, tx *sql.Tx, destination io.Writer, inner string, args ...any) (int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT row_to_json(row_data)::text FROM (`+inner+`) row_data`, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	w := bufio.NewWriter(destination)
	if _, err := w.WriteString("[\n"); err != nil {
		return 0, err
	}
	var count int64
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return 0, err
		}
		if count > 0 {
			if _, err := w.WriteString(",\n"); err != nil {
				return 0, err
			}
		}
		if _, err := w.Write(raw); err != nil {
			return 0, err
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if _, err := w.WriteString("\n]\n"); err != nil {
		return 0, err
	}
	return count, w.Flush()
}
