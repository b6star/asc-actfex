package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

var ErrCTFReviewInput = errors.New("invalid challenge record")

var ctfSHA256 = regexp.MustCompile("^[a-f0-9]{64}$")

type CTFReviewMetadata struct {
	Path          string              `json:"path,omitempty"`
	SHA256        string              `json:"sha256,omitempty"`
	Bytes         *int64              `json:"bytes,omitempty"`
	Source        string              `json:"source,omitempty"`
	Members       []CTFArtifactMember `json:"members,omitempty"`
	Origin        string              `json:"origin,omitempty"`
	Method        string              `json:"method,omitempty"`
	Conditions    string              `json:"conditions,omitempty"`
	Result        string              `json:"result,omitempty"`
	Reason        string              `json:"reason,omitempty"`
	ActivityID    *int64              `json:"activity_id,omitempty"`
	IntentID      *int64              `json:"intent_id,omitempty"`
	State         string              `json:"state,omitempty"`
	Value         string              `json:"value,omitempty"`
	Location      string              `json:"location,omitempty"`
	Transforms    string              `json:"transforms,omitempty"`
	FormatMatch   *bool               `json:"format_match,omitempty"`
	LinkDirection string              `json:"link_direction,omitempty"`
}

// CTFArtifactMember is a supplied file inside one task-local root artifact.
// Its path is relative to the task workspace, not a separate graph node.
type CTFArtifactMember struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
	Source string `json:"source"`
}

type CTFReviewRecord struct {
	ID            int64             `json:"id"`
	Kind          string            `json:"kind"`
	Title         string            `json:"title"`
	Description   string            `json:"description"`
	ParentID      *int64            `json:"parent_id,omitempty"`
	AssetRecordID *int64            `json:"asset_record_id,omitempty"`
	WebAssetID    *int64            `json:"web_asset_id,omitempty"`
	Metadata      CTFReviewMetadata `json:"metadata"`
}

func reviewError(message string) error {
	return fmt.Errorf("%w: %s", ErrCTFReviewInput, message)
}

func ctfAssetKind(kind string) bool {
	return kind == "artifact" || kind == "instance" || kind == "resource" || kind == "web_asset"
}

func ctfFormatMatch(format, value string) *bool {
	prefix, suffix, ok := strings.Cut(strings.TrimSpace(format), "...")
	if !ok || prefix == "" || suffix == "" || strings.Contains(suffix, "...") {
		return nil
	}
	matches := strings.HasPrefix(value, prefix) && strings.HasSuffix(value, suffix) &&
		len(value) > len(prefix)+len(suffix)
	return &matches
}

const ctfReviewColumns = "id, kind, title, description, parent_id, asset_record_id, web_asset_id, metadata"

func scanCTFReview(row interface{ Scan(...any) error }) (CTFReviewRecord, error) {
	var record CTFReviewRecord
	var metadata []byte
	if err := row.Scan(&record.ID, &record.Kind, &record.Title, &record.Description,
		&record.ParentID, &record.AssetRecordID, &record.WebAssetID, &metadata); err != nil {
		return record, err
	}
	if err := json.Unmarshal(metadata, &record.Metadata); err != nil {
		return record, err
	}
	return record, nil
}

func (d *DB) ListCTFReview(ctx context.Context, taskID int64) ([]CTFReviewRecord, error) {
	rows, err := d.QueryContext(ctx, "SELECT "+ctfReviewColumns+" FROM ctf_review_records WHERE task_id=$1 ORDER BY id", taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []CTFReviewRecord{}
	for rows.Next() {
		record, err := scanCTFReview(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

func (d *DB) GetCTFReview(ctx context.Context, taskID, recordID int64) (CTFReviewRecord, error) {
	return scanCTFReview(d.QueryRowContext(ctx, "SELECT "+ctfReviewColumns+" FROM ctf_review_records WHERE task_id=$1 AND id=$2", taskID, recordID))
}

// RecentCTFAttempts gives the planner a bounded, task-local history before it
// dispatches another direction. The full chain remains available via ListCTFReview.
func (d *DB) RecentCTFAttempts(ctx context.Context, taskID int64, limit int) ([]CTFReviewRecord, error) {
	if limit < 1 || limit > 100 {
		limit = 30
	}
	rows, err := d.QueryContext(ctx, "SELECT "+ctfReviewColumns+" FROM ctf_review_records WHERE task_id=$1 AND kind='attempt' ORDER BY id DESC LIMIT $2", taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []CTFReviewRecord{}
	for rows.Next() {
		record, err := scanCTFReview(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

func (s *ExplorationStore) ListCTFReview(ctx context.Context, taskID int64) ([]CTFReviewRecord, error) {
	return s.db.ListCTFReview(ctx, taskID)
}
func (s *ExplorationStore) RecentCTFAttempts(ctx context.Context, taskID int64, limit int) ([]CTFReviewRecord, error) {
	return s.db.RecentCTFAttempts(ctx, taskID, limit)
}
func (s *ExplorationStore) AddCTFReview(ctx context.Context, taskID int64, record CTFReviewRecord) (CTFReviewRecord, error) {
	return s.db.AddCTFReview(ctx, taskID, record)
}

func (d *DB) AddCTFReview(ctx context.Context, taskID int64, record CTFReviewRecord) (CTFReviewRecord, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return record, err
	}
	defer tx.Rollback()
	var explorationID int64
	var flagFormat string
	err = tx.QueryRowContext(ctx, "SELECT exploration_id, flag_format FROM tasks WHERE id=$1 AND deleted_at IS NULL FOR SHARE", taskID).
		Scan(&explorationID, &flagFormat)
	if err != nil {
		return record, err
	}
	kindOf := func(id *int64) (string, error) {
		if id == nil {
			return "", nil
		}
		var kind string
		err := tx.QueryRowContext(ctx, "SELECT kind FROM ctf_review_records WHERE task_id=$1 AND id=$2", taskID, *id).Scan(&kind)
		if errors.Is(err, sql.ErrNoRows) {
			return "", reviewError("related record must belong to this task")
		}
		return kind, err
	}
	parent, err := kindOf(record.ParentID)
	if err != nil {
		return record, err
	}
	asset, err := kindOf(record.AssetRecordID)
	if err != nil {
		return record, err
	}
	record.Title = strings.TrimSpace(record.Title)
	if record.Title == "" || len(record.Title) > 120 {
		return record, reviewError("title must be 1–120 bytes")
	}
	if asset != "" && (!ctfAssetKind(asset) || ctfAssetKind(record.Kind)) {
		return record, reviewError("linked asset must be an asset in this task")
	}
	if (record.Kind == "web_asset") != (record.WebAssetID != nil) {
		return record, reviewError("a Web asset ID is required only for Web asset records")
	}
	m := &record.Metadata
	m.FormatMatch = nil
	if m.LinkDirection != "" && m.LinkDirection != "forward" && m.LinkDirection != "both" {
		return record, reviewError("link direction must be forward or both")
	}
	if m.LinkDirection != "" && record.AssetRecordID == nil {
		return record, reviewError("link direction requires a linked asset")
	}
	switch record.Kind {
	case "artifact":
		m.SHA256 = strings.ToLower(strings.TrimSpace(m.SHA256))
		m.Path = strings.TrimSpace(m.Path)
		if (parent != "" && parent != "artifact") || m.Path == "" ||
			!ctfSHA256.MatchString(m.SHA256) || m.Bytes == nil || *m.Bytes < 0 || strings.TrimSpace(m.Source) == "" {
			return record, reviewError("artifact needs a path, SHA-256, size, source and an optional parent artifact")
		}
		for _, member := range m.Members {
			if strings.TrimSpace(member.Name) == "" || strings.TrimSpace(member.Path) == "" ||
				!ctfSHA256.MatchString(member.SHA256) || member.Bytes < 0 || strings.TrimSpace(member.Source) == "" {
				return record, reviewError("artifact member needs a name, path, SHA-256, size and source")
			}
		}
		m.Origin = "supplied"
		if parent != "" {
			m.Origin = "derived"
		}
	case "instance", "resource":
		if parent != "" || strings.TrimSpace(m.Source) == "" {
			return record, reviewError("provided instance or resource needs a source and belongs directly to the challenge")
		}
	case "web_asset":
		if parent != "instance" && parent != "web_asset" {
			return record, reviewError("Web assets belong under an instance or another Web asset")
		}
		var linkedID int64
		err := tx.QueryRowContext(ctx, `SELECT a.id
			FROM task_asset_links l JOIN assets a ON a.id=l.asset_id
			WHERE l.task_id=$1 AND l.asset_id=$2 AND a.type IN ('service','endpoint') FOR SHARE OF l`, taskID, *record.WebAssetID).Scan(&linkedID)
		if errors.Is(err, sql.ErrNoRows) {
			return record, reviewError("select a service or endpoint already linked to this task")
		}
		if err != nil {
			return record, err
		}
	case "attempt":
		m.Method = strings.Join(strings.Fields(m.Method), " ")
		m.Conditions = strings.Join(strings.Fields(m.Conditions), " ")
		if asset == "" || m.Method == "" || strings.TrimSpace(m.Result) == "" || (parent != "" && parent != "evidence") {
			return record, reviewError("attempt needs a target, method, result and optional new evidence")
		}
		if m.State != "succeeded" && m.State != "failed" && m.State != "inconclusive" {
			return record, reviewError("invalid attempt result state")
		}
		if m.State == "failed" && strings.TrimSpace(m.Reason) == "" {
			return record, reviewError("failed attempts need a reason")
		}
	case "evidence":
		if parent != "attempt" || strings.TrimSpace(m.Source) == "" {
			return record, reviewError("evidence needs a parent attempt and a source")
		}
	case "fact":
		if parent != "evidence" || (m.State != "observed" && m.State != "inferred" && m.State != "verified" && m.State != "contradicted") {
			return record, reviewError("fact needs evidence and a valid observation or review state")
		}
		if (m.State == "verified" || m.State == "contradicted") && strings.TrimSpace(m.Reason) == "" {
			return record, reviewError("verified or contradicted facts need an operator's justification")
		}
	case "flag_candidate":
		m.Value = strings.TrimSpace(m.Value)
		if (parent != "fact" && parent != "evidence") || m.Value == "" || strings.TrimSpace(m.Location) == "" {
			return record, reviewError("candidate needs evidence or a fact, a value and discovery location")
		}
		if m.State != "pending" && m.State != "verified" && m.State != "rejected" {
			return record, reviewError("invalid candidate review state")
		}
		if m.State != "pending" && strings.TrimSpace(m.Reason) == "" {
			return record, reviewError("candidate review needs an operator's justification")
		}
		m.FormatMatch = ctfFormatMatch(flagFormat, m.Value)
	default:
		return record, reviewError("unknown record type")
	}
	if m.IntentID != nil {
		var exists bool
		err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM exploration_nodes WHERE exploration_id=$1 AND id=$2 AND kind='intent')", explorationID, *m.IntentID).Scan(&exists)
		if err != nil {
			return record, err
		}
		if !exists || record.Kind != "attempt" {
			return record, reviewError("intent reference is only available for attempts and must belong to this task")
		}
	}
	if m.ActivityID != nil {
		var exists bool
		err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM activity WHERE exploration_id=$1 AND id=$2)", explorationID, *m.ActivityID).Scan(&exists)
		if err != nil {
			return record, err
		}
		if !exists {
			return record, reviewError("execution log entry must belong to this task")
		}
	}
	metadata, err := json.Marshal(m)
	if err != nil {
		return record, err
	}
	saved, err := scanCTFReview(tx.QueryRowContext(ctx, `INSERT INTO ctf_review_records
		(task_id, kind, title, description, parent_id, asset_record_id, web_asset_id, metadata)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+ctfReviewColumns, taskID, record.Kind, record.Title,
		record.Description, record.ParentID, record.AssetRecordID, record.WebAssetID, string(metadata)))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return record, reviewError("this record already exists")
		}
		return record, err
	}
	// A CTF Web attempt shares the same global asset lineage as the legacy graph.
	// Artifact attempts stay task-local; exploration_anchors references global assets.
	if record.Kind == "attempt" && m.IntentID != nil && record.AssetRecordID != nil {
		var webID sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT web_asset_id FROM ctf_review_records
			WHERE task_id=$1 AND id=$2 AND kind='web_asset'`, taskID, *record.AssetRecordID).Scan(&webID); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return record, err
		}
		if webID.Valid {
			if _, err := tx.ExecContext(ctx, `INSERT INTO exploration_anchors(node_id,asset_id)
				VALUES($1,$2) ON CONFLICT DO NOTHING`, *m.IntentID, webID.Int64); err != nil {
				return record, err
			}
		}
	}
	return saved, tx.Commit()
}
