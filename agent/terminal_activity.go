package agent

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"sync"

	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

const (
	maxTerminalLine   = 4 << 10
	maxTerminalBytes  = 128 << 10
	maxTerminalEvents = 128
)

var terminalSecret = regexp.MustCompile(`(?i)\b(password|passwd|cookie|authorization|api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret|secret|token|bearer)\b|https?://[^\s/]+:[^\s/]+@|-----BEGIN [A-Z ]*PRIVATE KEY-----|\bsk-[A-Za-z0-9_-]{12,}`)
var terminalEscape = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\))`)

func terminalSafeText(s string) string {
	s = strings.ToValidUTF8(terminalEscape.ReplaceAllString(strings.ReplaceAll(s, "\x00", ""), ""), "�")
	if terminalSecret.MatchString(s) {
		return "[redacted: possible credential]"
	}
	return s
}

type terminalLine struct {
	data       []byte
	suppressed bool
	privateKey bool
}

type terminalActivity struct {
	id        string
	emit      func(db.Activity)
	mu        sync.Mutex
	stdout    terminalLine
	stderr    terminalLine
	bytes     int
	events    int
	truncated bool
}

type terminalMetadata struct {
	Stream    string `json:"stream,omitempty"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

func observeTerminal(emit func(db.Activity)) func(string, []string) actool.ProcessTrace {
	return func(id string, args []string) actool.ProcessTrace {
		t := &terminalActivity{id: id, emit: emit}
		encoded, _ := json.Marshal(args)
		input := terminalSafeText(string(encoded))
		if len(input) > maxTerminalLine {
			input = "[command arguments omitted: length limit]"
		}
		t.record("process_start", input, terminalMetadata{}, false)
		return t
	}
}

func (t *terminalActivity) record(kind, text string, metadata terminalMetadata, isError bool) {
	raw, _ := json.Marshal(metadata)
	t.emit(db.Activity{
		Kind: kind, ToolUseID: t.id, Tool: "Process",
		Summary: text, Detail: text, Metadata: raw, IsError: isError,
	})
}

func (t *terminalActivity) appendOutput(stream, text string) {
	if text == "" || t.truncated {
		return
	}
	if t.bytes+len(text) > maxTerminalBytes || t.events >= maxTerminalEvents {
		t.truncated = true
		t.record("process_output", "[terminal capture limit reached]\n", terminalMetadata{Stream: stream, Truncated: true}, false)
		return
	}
	t.bytes += len(text)
	t.events++
	t.record("process_output", text, terminalMetadata{Stream: stream}, false)
}

func (line *terminalLine) add(p []byte) {
	if !line.suppressed && len(line.data)+len(p) <= maxTerminalLine {
		line.data = append(line.data, p...)
		return
	}
	line.data = nil
	line.suppressed = true
}

func (line *terminalLine) take() string {
	value := "[line omitted: length limit]"
	if !line.suppressed {
		raw := string(line.data)
		if strings.Contains(raw, "-----BEGIN ") && strings.Contains(raw, "PRIVATE KEY-----") {
			line.privateKey = true
		}
		if line.privateKey {
			value = "[redacted: private key]"
			if strings.Contains(raw, "-----END ") && strings.Contains(raw, "PRIVATE KEY-----") {
				line.privateKey = false
			}
		} else {
			value = terminalSafeText(raw)
		}
	}
	line.data = line.data[:0]
	line.suppressed = false
	return value
}

func (t *terminalActivity) Output(stream string, chunk []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.truncated {
		return
	}
	line := &t.stdout
	if stream == "stderr" {
		line = &t.stderr
	}
	var output strings.Builder
	for len(chunk) > 0 {
		at := bytes.IndexAny(chunk, "\r\n")
		if at < 0 {
			line.add(chunk)
			break
		}
		line.add(chunk[:at])
		output.WriteString(line.take())
		output.WriteByte(chunk[at])
		chunk = chunk[at+1:]
	}
	t.appendOutput(stream, output.String())
}

func (t *terminalActivity) Finish(code *int, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.stdout.data) > 0 || t.stdout.suppressed {
		t.appendOutput("stdout", t.stdout.take())
	}
	if len(t.stderr.data) > 0 || t.stderr.suppressed {
		t.appendOutput("stderr", t.stderr.take())
	}
	text := "Process exited"
	if code == nil {
		text = "Process could not start"
	}
	t.record("process_exit", text, terminalMetadata{ExitCode: code, Truncated: t.truncated}, err != nil)
}
