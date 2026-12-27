package db

import (
	"regexp"
	"strings"
	"unicode"
)

const graphSummaryLimit = 320

var (
	graphANSI          = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\))`)
	graphSecretKV      = regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|api[_-]?key|access[_-]?token|refresh[_-]?token|authorization|cookie|client[_-]?secret)\b(\s*[:=]\s*|\s+)([^\s,;]+)`)
	graphBearer        = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/-]+=*`)
	graphSecretPrefix  = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`)
	graphURLCredential = regexp.MustCompile(`(https?://)[^/\s:@]+:[^/\s@]+@`)
	graphPrivateKey    = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`)
	graphLongHex       = regexp.MustCompile(`\b[0-9a-fA-F]{32,}\b`)
)

// CleanGraphSummary produces one short, control-free, secret-redacted sentence
// suitable for graph input. Only the caller-provided safe summary field is fed
// here; raw payloads, logs and original file contents are never copied.
func CleanGraphSummary(raw string) string {
	return SanitizeGraphText(raw, graphSummaryLimit)
}

// SanitizeGraphText applies the same secret/control redaction as summaries and
// optionally caps the result to a rune limit (<= 0 = no cap).
func SanitizeGraphText(raw string, limit int) string {
	raw = graphANSI.ReplaceAllString(raw, "")
	raw = graphPrivateKey.ReplaceAllString(raw, "[redacted private key]")
	raw = graphURLCredential.ReplaceAllString(raw, "${1}[redacted]@")
	raw = graphBearer.ReplaceAllString(raw, "Bearer [redacted]")
	raw = graphSecretPrefix.ReplaceAllString(raw, "[redacted]")
	raw = graphSecretKV.ReplaceAllString(raw, "${1}${2}[redacted]")
	raw = graphLongHex.ReplaceAllString(raw, "[redacted]")
	raw = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw)
	raw = strings.Join(strings.Fields(raw), " ")
	if raw == "" {
		return ""
	}
	if limit > 0 {
		runes := []rune(raw)
		if len(runes) > limit {
			return string(runes[:limit-1]) + "…"
		}
	}
	return raw
}

// DeriveNodeSummary extracts only the approved human-readable summary fields
// from an exploration node payload. Unknown fields (detail, evidence, raw
// output, binary data, tool responses) are intentionally ignored.
func DeriveNodeSummary(payload map[string]any) string {
	for _, key := range []string{"summary", "text", "title", "name", "question", "goal", "description"} {
		if value, ok := payload[key].(string); ok {
			if cleaned := CleanGraphSummary(value); cleaned != "" {
				return cleaned
			}
		}
	}
	return ""
}
