package db

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
)

func TestTaskAnalysisExportSelections(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	if err := d.EnsureLLMRecordsTable(); err != nil {
		t.Fatal(err)
	}
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	task, err := d.CreateTask("analysis export", "test goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	selected := make(map[string]bool)
	for _, group := range TaskAnalysisGroups {
		selected[group] = true
	}
	files := make(map[string]*bytes.Buffer)
	open := func(name string) (io.Writer, error) {
		buffer := new(bytes.Buffer)
		files[name] = buffer
		return buffer, nil
	}
	expID, counts, err := d.WriteTaskAnalysisTables(t.Context(), task.ID, selected, open)
	if err != nil {
		t.Fatal(err)
	}
	if expID != task.ExplorationID || counts["tasks"] != 1 {
		t.Fatalf("unexpected export metadata: exp=%d counts=%v", expID, counts)
	}
	for name, data := range files {
		if !json.Valid(data.Bytes()) {
			t.Fatalf("invalid JSON: %s", name)
		}
	}
	if len(files) < 30 {
		t.Fatalf("missing expected record types: %d", len(files))
	}
	selected = map[string]bool{"llm": true}
	files = make(map[string]*bytes.Buffer)
	_, _, err = d.WriteTaskAnalysisTables(t.Context(), task.ID, selected, open)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files["database/llm/llm_records.json"] == nil {
		t.Fatalf("selection leaked unrelated sections: %v", files)
	}
}
