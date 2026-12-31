package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestTaskAnalysisExportZip(t *testing.T) {
	dataDir := t.TempDir()
	m, err := NewManager(dataDir, "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer m.Close()
	task, err := m.pg.CreateTask("export", "analyze", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer m.pg.DeleteTask(task.ID)
	transcripts := filepath.Join(dataDir, "transcripts")
	if err := os.MkdirAll(transcripts, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(transcripts, fmt.Sprintf("exp%d-main.jsonl", task.ExplorationID))
	if err := os.WriteFile(transcript, []byte("{\"role\":\"user\"}\n{\"role\":\"assistant\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outputDir := filepath.Join(db.TaskWorkspaceDir(dataDir, fmt.Sprint(task.ID)), "cmd-output")
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outputDir, "command.txt"), []byte("sample output"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(context.Background(), m, dataDir, dataDir, dataDir)
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("GET", fmt.Sprintf("/api/tasks/%d/analysis-export?sections=overview,transcripts,logs", task.ID), nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("export HTTP %d: %s", response.Code, response.Body.String())
	}
	archive, err := zip.NewReader(bytes.NewReader(response.Body.Bytes()), int64(response.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, item := range archive.File {
		reader, err := item.Open()
		if err != nil {
			t.Fatal(err)
		}
		files[item.Name], err = io.ReadAll(reader)
		_ = reader.Close()
		if err != nil || !json.Valid(files[item.Name]) {
			t.Fatalf("invalid JSON in %s: %v", item.Name, err)
		}
	}
	if files["database/overview/tasks.json"] == nil || files["database/llm/llm_records.json"] != nil || files["database/credentials/task_credentials.json"] != nil {
		t.Fatalf("selected sections were not respected: %v", files)
	}
	var transcriptRows []json.RawMessage
	if err := json.Unmarshal(files[fmt.Sprintf("transcripts/exp%d-main.json", task.ExplorationID)], &transcriptRows); err != nil || len(transcriptRows) != 2 {
		t.Fatalf("transcript conversion: %d rows, %v", len(transcriptRows), err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(files["manifest.json"], &manifest); err != nil || manifest["format"] != "actfex-task-analysis-v1" {
		t.Fatalf("manifest: %v %v", manifest, err)
	}
	logFound := false
	for name, body := range files {
		if len(name) >= 5 && name[:5] == "logs/" && bytes.Contains(body, []byte("sample output")) {
			logFound = true
		}
	}
	if !logFound {
		t.Fatal("command output missing from ZIP")
	}
}
