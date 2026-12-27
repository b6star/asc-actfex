package agent

import (
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestTerminalActivityStreamsChunksRedactsAndKeepsRunIdentity(t *testing.T) {
	var rows []db.Activity
	trace := observeTerminal(func(a db.Activity) { rows = append(rows, a) })("run-42", []string{"sh", "-c", "curl -H 'Authorization: Bearer SECRET_TOKEN' http://x"})
	trace.Output("stdout", []byte("password=TOPSECRET\nfirst line\npart"))
	trace.Output("stdout", []byte("ial line\n"))
	trace.Output("stderr", []byte("warn\n"))
	code := 0
	trace.Finish(&code, nil)

	if len(rows) == 0 {
		t.Fatal("no terminal activities emitted")
	}
	var output strings.Builder
	for _, row := range rows {
		if row.ToolUseID != "run-42" || row.Tool != "Process" {
			t.Fatalf("activity missing process run identity: %+v", row)
		}
		joined := row.Summary + row.Detail
		if strings.Contains(joined, "SECRET_TOKEN") || strings.Contains(joined, "TOPSECRET") {
			t.Fatalf("sensitive marker persisted: %+v", row)
		}
		if row.Kind == "process_output" {
			output.WriteString(row.Summary)
			if !strings.Contains(string(row.Metadata), `"stream"`) {
				t.Fatalf("process output missing stream metadata: %s", row.Metadata)
			}
		}
	}
	out := output.String()
	for _, want := range []string{"[redacted: possible credential]", "first line", "partial line", "warn"} {
		if !strings.Contains(out, want) {
			t.Errorf("terminal output missing %q: %q", want, out)
		}
	}
	if !strings.Contains(rows[0].Summary, "[redacted") {
		t.Errorf("process command was not redacted: %q", rows[0].Summary)
	}
}
