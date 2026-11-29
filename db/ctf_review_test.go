package db

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestCTFReviewForensics(t *testing.T) {
	ctx := context.Background()
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	newTask := func(name string) *Task {
		t.Helper()
		task, err := d.CreateTaskWithOptions("synthetic local fixture", "Review artifacts", TaskCreateOptions{
			Name: name, CTFName: "Forensics fixtures", FlagFormat: "fixture{...}",
		})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	task, other := newTask("Forensics"), newTask("Other problem")
	defer d.DeleteTask(task.ID)
	defer d.DeleteTask(other.ID)
	add := func(record CTFReviewRecord) CTFReviewRecord {
		t.Helper()
		record, err := d.AddCTFReview(ctx, task.ID, record)
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	rot13 := func(text string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' {
				return 'a' + (r-'a'+13)%26
			}
			return r
		}, text)
	}
	var compressed bytes.Buffer
	zipper := gzip.NewWriter(&compressed)
	if _, err := io.WriteString(zipper, "svkgher{flagu rgvp}"); err != nil {
		t.Fatal(err)
	}
	if err := zipper.Close(); err != nil {
		t.Fatal(err)
	}
	prefix := []byte("synthetic disk image\x00")
	image := append(append([]byte(nil), prefix...), compressed.Bytes()...)
	payload := image[len(prefix):]
	reader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	decoded, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	artifact := func(path string, data []byte, parent *int64, source string) CTFReviewRecord {
		size := int64(len(data))
		return CTFReviewRecord{Kind: "artifact", Title: path, ParentID: parent, Metadata: CTFReviewMetadata{
			Path: path, SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Bytes: &size, Source: source,
		}}
	}
	imageRecord := add(artifact("image.bin", image, nil, "Supplied fixture"))
	gzipRecord := add(artifact("recovered.gz", payload, &imageRecord.ID, "Recovered bytes from fixture image"))
	textRecord := add(artifact("decoded.txt", decoded, &gzipRecord.ID, "Gzip decompression"))
	if imageRecord.Metadata.Origin != "supplied" || textRecord.Metadata.Origin != "derived" ||
		gzipRecord.ParentID == nil || *gzipRecord.ParentID != imageRecord.ID || *textRecord.ParentID != gzipRecord.ID {
		t.Fatal("artifact provenance did not round trip")
	}
	attemptInput := CTFReviewRecord{Kind: "attempt", Title: "Inspect recovered text", AssetRecordID: &gzipRecord.ID,
		Metadata: CTFReviewMetadata{Method: "gzip then ROT13", Conditions: "local fixture", State: "succeeded", Result: "Decoded text obtained"}}
	attempt := add(attemptInput)
	evidence := add(CTFReviewRecord{Kind: "evidence", Title: "Decoded text", ParentID: &attempt.ID, AssetRecordID: &textRecord.ID,
		Metadata: CTFReviewMetadata{Source: "Local fixture output"}})
	fact := add(CTFReviewRecord{Kind: "fact", Title: "Candidate in decoded text", ParentID: &evidence.ID,
		Metadata: CTFReviewMetadata{State: "observed"}})
	candidate := add(CTFReviewRecord{Kind: "flag_candidate", Title: "Fixture candidate", ParentID: &fact.ID, AssetRecordID: &textRecord.ID,
		Metadata: CTFReviewMetadata{Value: rot13(string(decoded)), Location: "decoded.txt", Transforms: "gzip → ROT13", State: "pending"}})
	if candidate.Metadata.FormatMatch == nil || !*candidate.Metadata.FormatMatch || candidate.Metadata.State != "pending" {
		t.Fatalf("format match must leave the candidate pending: %+v", candidate.Metadata)
	}
	if _, err := d.AddCTFReview(ctx, task.ID, attemptInput); !errors.Is(err, ErrCTFReviewInput) {
		t.Fatalf("duplicate attempt: %v", err)
	}
	if _, err := d.AddCTFReview(ctx, other.ID, attemptInput); !errors.Is(err, ErrCTFReviewInput) {
		t.Fatalf("cross-task target: %v", err)
	}
	attemptInput.ParentID = &evidence.ID
	add(attemptInput)
	if _, err := d.ExecContext(ctx, `INSERT INTO ctf_review_records(task_id,kind,title,parent_id,metadata)
		VALUES($1,'evidence','cross-task record',$2,'{}')`, other.ID, attempt.ID); err == nil {
		t.Fatal("database accepted a cross-task parent")
	}
	if records, err := d.ListCTFReview(ctx, other.ID); err != nil || len(records) != 0 {
		t.Fatalf("unrelated task returned records: %+v %v", records, err)
	}
	if records, err := d.ListCTFReview(ctx, task.ID); err != nil || len(records) != 8 {
		t.Fatalf("expected full lineage and review chain: %+v %v", records, err)
	}
	instance := add(CTFReviewRecord{Kind: "instance", Title: "Sample instance",
		Metadata: CTFReviewMetadata{Source: "Provided by the fixture"}})
	var serviceID int64
	if err := d.QueryRowContext(ctx, "INSERT INTO assets(type, url, service_type) VALUES ('service',$1,'http') RETURNING id",
		fmt.Sprintf("https://ctf-review-%d.example.test/", task.ID)).Scan(&serviceID); err != nil {
		t.Fatal(err)
	}
	defer d.Assets().DeleteByIDs([]int64{serviceID})
	webInput := CTFReviewRecord{Kind: "web_asset", Title: "Existing HTTP service", ParentID: &instance.ID, WebAssetID: &serviceID}
	if _, err := d.AddCTFReview(ctx, task.ID, webInput); !errors.Is(err, ErrCTFReviewInput) {
		t.Fatalf("unlinked service reference: %v", err)
	}
	if _, err := d.Assets().AttachAssetsToTask(task.ID, []int64{serviceID}, "fixture"); err != nil {
		t.Fatal(err)
	}
	add(webInput)
	intentID, err := d.Exploration(task.ExplorationID).AddNode("intent", map[string]any{"summary": "Inspect the HTTP service"}, 5, "open", "planner", nil)
	if err != nil {
		t.Fatal(err)
	}
	webRecord, err := d.ListCTFReview(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	webAssetRecord := webRecord[len(webRecord)-1]
	if webAssetRecord.Kind != "web_asset" {
		t.Fatal("web asset missing from challenge lineage")
	}
	webAttempt := add(CTFReviewRecord{Kind: "attempt", Title: "Inspect HTTP response", AssetRecordID: &webAssetRecord.ID,
		Metadata: CTFReviewMetadata{Method: "GET", Conditions: "/", State: "succeeded", Result: "Fixture response", IntentID: &intentID}})
	var anchors int
	if err := d.QueryRowContext(ctx, `SELECT count(*) FROM exploration_anchors WHERE node_id=$1 AND asset_id=$2`, intentID, serviceID).Scan(&anchors); err != nil || anchors != 1 {
		t.Fatalf("web attempt anchor: count=%d err=%v", anchors, err)
	}
	attempts, err := d.RecentCTFAttempts(ctx, task.ID, 10)
	if err != nil || len(attempts) != 3 || attempts[0].ID != webAttempt.ID {
		t.Fatalf("recent attempts: %+v %v", attempts, err)
	}
	if assets, err := d.Assets().QueryByTask(task.ID, "", 10, 0); err != nil || len(assets) != 1 || assets[0].ID != serviceID {
		t.Fatalf("existing Web asset query: %+v %v", assets, err)
	}
}
