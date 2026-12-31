package server

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Autumn-27/artex/db"
)

func taskAnalysisSelection(raw string) (map[string]bool, []string, error) {
	known := make(map[string]bool, len(db.TaskAnalysisGroups))
	for _, group := range db.TaskAnalysisGroups {
		known[group] = true
	}
	selected := make(map[string]bool)
	if raw == "" {
		for _, group := range db.TaskAnalysisGroups {
			if group != "credentials" {
				selected[group] = true
			}
		}
	} else {
		for _, group := range strings.Split(raw, ",") {
			if !known[group] {
				return nil, nil, fmt.Errorf("unknown analysis section %q", group)
			}
			selected[group] = true
		}
	}
	ordered := make([]string, 0, len(selected))
	for _, group := range db.TaskAnalysisGroups {
		if selected[group] {
			ordered = append(ordered, group)
		}
	}
	return selected, ordered, nil
}

func (s *Server) exportTaskAnalysis(w http.ResponseWriter, r *http.Request) {
	idText, ok := canonicalTaskID(r.PathValue("id"))
	if !ok {
		writeErr(w, 400, "invalid task id")
		return
	}
	selected, ordered, err := taskAnalysisSelection(r.URL.Query().Get("sections"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	id, _ := strconv.ParseInt(idText, 10, 64)
	task, err := s.m.pg.GetTask(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if task == nil {
		writeErr(w, 404, "task not found")
		return
	}
	file, err := os.CreateTemp("", "actfex-task-analysis-*.zip")
	if err != nil {
		writeErr(w, 500, "could not create export file")
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	zw := zip.NewWriter(file)
	open := func(name string) (io.Writer, error) { return zw.Create(name) }
	expID, counts, err := s.m.pg.WriteTaskAnalysisTables(r.Context(), id, selected, open)
	if err == nil && selected["transcripts"] {
		var transcriptCounts map[string]int64
		transcriptCounts, err = writeTaskAnalysisTranscripts(r.Context(), s.m.dir, expID, open)
		for name, count := range transcriptCounts {
			counts[name] = count
		}
	}
	if err == nil && selected["logs"] {
		var logCounts map[string]int64
		logCounts, err = writeTaskAnalysisLogs(r.Context(), s.m.dir, idText, task.CTFName, expID, open)
		for name, count := range logCounts {
			counts[name] = count
		}
	}
	if err == nil {
		var manifest io.Writer
		manifest, err = open("manifest.json")
		if err == nil {
			err = json.NewEncoder(manifest).Encode(map[string]any{
				"format": "actfex-task-analysis-v1", "task_id": id, "exploration_id": expID,
				"exported_at": time.Now().UTC(), "sections": ordered, "counts": counts,
				"note": "Database tables use one read-only snapshot; transcript and log files reflect their state when read. Credentials appear only when selected.",
			})
		}
	}
	if err != nil {
		_ = zw.Close()
		writeErr(w, 500, fmt.Sprintf("could not build analysis export: %v", err))
		return
	}
	if err := zw.Close(); err != nil {
		writeErr(w, 500, "could not finalize analysis export")
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		writeErr(w, 500, "could not read analysis export")
		return
	}
	filename := fmt.Sprintf("task-%d-analysis-%s.zip", id, time.Now().UTC().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	http.ServeContent(w, r, filename, time.Now(), file)
}

func writeTaskAnalysisTranscripts(ctx context.Context, dataDir string, expID int64, open func(string) (io.Writer, error)) (map[string]int64, error) {
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	counts := make(map[string]int64)
	prefix := fmt.Sprintf("exp%d-", expID)
	err = fs.WalkDir(root.FS(), "transcripts", func(name string, entry fs.DirEntry, walkErr error) error {
		if errors.Is(walkErr, fs.ErrNotExist) {
			return nil
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(name, "transcripts/")
		if !strings.HasPrefix(rel, prefix) || !strings.HasSuffix(name, ".jsonl") || !entry.Type().IsRegular() {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		source, err := root.Open(filepath.FromSlash(name))
		if err != nil {
			return err
		}
		destination := "transcripts/" + strings.TrimSuffix(rel, ".jsonl") + ".json"
		writer, err := open(destination)
		if err == nil {
			counts[destination], err = writeJSONLAsArray(ctx, writer, source)
		}
		return errors.Join(err, source.Close())
	})
	return counts, err
}

func writeJSONLAsArray(ctx context.Context, destination io.Writer, source io.Reader) (int64, error) {
	reader := bufio.NewReader(source)
	w := bufio.NewWriter(destination)
	if _, err := w.WriteString("[\n"); err != nil {
		return 0, err
	}
	var count int64
	for line := int64(1); ; line++ {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		raw, readErr := reader.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return 0, readErr
		}
		raw = []byte(strings.TrimSpace(string(raw)))
		if len(raw) > 0 {
			if count > 0 {
				if _, err := w.WriteString(",\n"); err != nil {
					return 0, err
				}
			}
			if !json.Valid(raw) {
				raw, _ = json.Marshal(map[string]any{"invalid_jsonl_line": line, "raw": string(raw)})
			}
			if _, err := w.Write(raw); err != nil {
				return 0, err
			}
			count++
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	if _, err := w.WriteString("\n]\n"); err != nil {
		return 0, err
	}
	return count, w.Flush()
}

func writeTaskAnalysisLogs(ctx context.Context, dataDir, taskID, ctfName string, expID int64, open func(string) (io.Writer, error)) (map[string]int64, error) {
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	workDir := db.TaskWorkspaceDir(dataDir, taskID, ctfName)
	if _, err := os.Stat(workDir); errors.Is(err, os.ErrNotExist) {
		return map[string]int64{}, nil
	} else if err != nil {
		return nil, err
	}
	work, err := filepath.Rel(dataDir, workDir)
	if err != nil {
		return nil, err
	}
	files, err := listTaskLogFiles(root.FS(), filepath.ToSlash(work), fmt.Sprintf("exp%d-", expID))
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int64)
	for index, entry := range files {
		if entry.Kind == "transcript" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		file, err := root.Open(filepath.FromSlash(entry.Path))
		if err != nil {
			return nil, err
		}
		content, readErr := io.ReadAll(file)
		closeErr := file.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return nil, err
		}
		name := fmt.Sprintf("logs/%05d-%s.json", index, path.Base(entry.Path))
		writer, err := open(name)
		if err != nil {
			return nil, err
		}
		record := map[string]any{"path": entry.Path, "kind": entry.Kind, "size": len(content), "modified_at": entry.ModifiedAt}
		if utf8.Valid(content) {
			record["text"] = string(content)
		} else {
			record["content_base64"] = base64.StdEncoding.EncodeToString(content)
		}
		if err := json.NewEncoder(writer).Encode(record); err != nil {
			return nil, err
		}
		counts[name] = 1
	}
	return counts, nil
}
