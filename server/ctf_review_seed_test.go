package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestSuppliedFilesBecomeOneArtifactWithoutOpeningReview(t *testing.T) {
	skipWithoutDSN(t)
	root := t.TempDir()
	m, err := NewManager(root, "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	draft := filepath.Join(root, "drafts", "fixture", "uploads")
	if err := os.MkdirAll(draft, 0o700); err != nil {
		t.Fatal(err)
	}
	paths := []string{filepath.Join(draft, "one.img"), filepath.Join(draft, "two.txt")}
	contents := [][]byte{[]byte("synthetic image bytes"), []byte("synthetic note")}
	if err := os.WriteFile(paths[0], contents[0], 0o600); err != nil {
		t.Fatal(err)
	}
	description := "Synthetic fixture\n\n" + uploadedFileMarker + "\n- " + paths[0] + "\n- " + paths[1]
	task, err := m.CreateTaskWithOptions(description, "Inspect supplied files", db.TaskCreateOptions{CTFName: "Fixture"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	taskID, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer m.pg.DeleteTask(taskID)
	s := &Server{m: m}
	s.syncUploadedChallengeArtifacts(ctx, task, taskID)
	records, err := m.pg.ListCTFReview(ctx, taskID)
	if err != nil || len(records) != 0 {
		t.Fatalf("partial upload should not create an artifact: %+v %v", records, err)
	}
	if err := os.WriteFile(paths[1], contents[1], 0o600); err != nil {
		t.Fatal(err)
	}
	s.syncUploadedChallengeArtifacts(ctx, task, taskID)
	records, err = m.pg.ListCTFReview(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Kind != "artifact" || len(records[0].Metadata.Members) != 2 {
		t.Fatalf("want one artifact with two files; got %+v", records)
	}
	firstID := records[0].ID
	for i, member := range records[0].Metadata.Members {
		digest := sha256.Sum256(contents[i])
		if member.Name != filepath.Base(paths[i]) || member.SHA256 != hex.EncodeToString(digest[:]) ||
			member.Bytes != int64(len(contents[i])) || !strings.HasPrefix(member.Path, "uploads/") {
			t.Fatalf("member %d: %+v", i, member)
		}
		copied := filepath.Join(db.TaskWorkspaceDir(root, task.ID, task.CTFName), filepath.FromSlash(member.Path))
		if data, err := os.ReadFile(copied); err != nil || string(data) != string(contents[i]) {
			t.Fatalf("copied member %d: %q %v", i, data, err)
		}
	}
	s.syncUploadedChallengeArtifacts(ctx, task, taskID)
	records, err = m.pg.ListCTFReview(ctx, taskID)
	if err != nil || len(records) != 1 || records[0].ID != firstID {
		t.Fatalf("retry changed record: %+v %v", records, err)
	}
}
