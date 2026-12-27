package server

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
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

const taskLogPreviewLimit = 512 << 10

var liveAgentServerStarted = time.Now()

func (s *Server) taskLiveAgents(w http.ResponseWriter, r *http.Request) {
	id, ok := canonicalTaskID(r.PathValue("id"))
	if !ok {
		writeErr(w, 400, "invalid task id")
		return
	}
	t := s.m.ResolveTask(id)
	if t == nil {
		writeErr(w, 404, "task not found")
		return
	}
	agents, err := t.Store.LiveAgents(r.Context(), liveAgentServerStarted)
	if err != nil {
		writeErr(w, 500, "could not load agent activity")
		return
	}
	out := map[string]any{"agents": agents}
	if taskID, err := strconv.ParseInt(id, 10, 64); err == nil && taskID > 0 && s.m.pg != nil {
		if p, err := s.m.pg.LatestPlannerRound(r.Context(), taskID); err == nil && p != nil {
			out["round"] = map[string]any{
				"plan_id":                p.ID,
				"plan_revision":          p.Revision,
				"status":                 p.Status,
				"is_current":             p.IsCurrent,
				"graph_revision":         p.GraphRevision,
				"node_count":             p.NodeCount,
				"edge_count":             p.EdgeCount,
				"input_bytes":            p.InputBytes,
				"input_tokens_estimated": p.InputTokensEst,
				"provider_input_tokens":  p.ProviderInput,
				"provider_output_tokens": p.ProviderOutput,
				"unresolved":             p.Unresolved,
				"hold_reasons":           p.HoldReasons,
				"error":                  p.Error,
				"updated_at":             p.CreatedAt,
			}
		}
	}
	writeJSON(w, 200, out)
}

type taskLogFile struct {
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	Size       int64  `json:"size"`
	ModifiedAt int64  `json:"modified_at"`
}

func (s *Server) taskLogFiles(w http.ResponseWriter, r *http.Request) {
	id, ok := canonicalTaskID(r.PathValue("id"))
	if !ok {
		writeErr(w, 400, "invalid task id")
		return
	}
	t := s.m.ResolveTask(id)
	if t == nil {
		writeErr(w, 404, "task not found")
		return
	}
	root, err := os.OpenRoot(s.m.dir)
	if err != nil {
		writeErr(w, 500, "could not open workspace")
		return
	}
	defer root.Close()
	work, err := filepath.Rel(s.m.dir, db.TaskWorkspaceDir(s.m.dir, t.ID, t.CTFName))
	if err != nil {
		writeErr(w, 500, "could not resolve task workspace")
		return
	}
	files, err := listTaskLogFiles(root.FS(), filepath.ToSlash(work), fmt.Sprintf("exp%d-", t.ExpID))
	if err != nil {
		writeErr(w, 500, "could not list task log files")
		return
	}
	requested := r.URL.Query().Get("path")
	if requested == "" {
		writeJSON(w, 200, map[string]any{"files": files})
		return
	}
	for _, entry := range files {
		if entry.Path == requested {
			serveTaskLogFile(w, r, root, entry)
			return
		}
	}
	writeErr(w, 404, "task log file not found")
}

func listTaskLogFiles(tree fs.FS, work, prefix string) ([]taskLogFile, error) {
	files := make([]taskLogFile, 0)
	add := func(file, kind string, entry fs.DirEntry) error {
		if kind == "" || !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		files = append(files, taskLogFile{
			Path: file, Kind: kind, Size: info.Size(), ModifiedAt: info.ModTime().UnixMilli(),
		})
		return nil
	}
	walk := func(dir string, classify func(string) string) error {
		return fs.WalkDir(tree, dir, func(file string, entry fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			return add(file, classify(file), entry)
		})
	}
	transcriptKind := func(file string) string {
		if strings.HasSuffix(file, ".jsonl") {
			return "transcript"
		}
		return ""
	}
	entries, err := fs.ReadDir(tree, "transcripts")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		file := path.Join("transcripts", entry.Name())
		if entry.IsDir() {
			err = walk(file, transcriptKind)
		} else {
			err = add(file, transcriptKind(file), entry)
		}
		if err != nil {
			return nil, err
		}
	}
	err = walk(work, func(file string) string {
		relative := strings.TrimPrefix(file, work+"/")
		if strings.Contains("/"+relative, "/cmd-output/") {
			return "command"
		}
		name := strings.ToLower(path.Base(file))
		if strings.HasSuffix(name, ".log") || name == "log.md" || name == "journal.md" ||
			strings.HasSuffix(name, "-log.md") || strings.HasPrefix(name, "log.") {
			return "journal"
		}
		return ""
	})
	return files, err
}

func serveTaskLogFile(w http.ResponseWriter, r *http.Request, root *os.Root, entry taskLogFile) {
	f, err := root.Open(filepath.FromSlash(entry.Path))
	if err != nil {
		writeErr(w, 404, "task log file not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeErr(w, 404, "task log file not found")
		return
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(entry.Path)}))
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, path.Base(entry.Path), info.ModTime(), f)
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, taskLogPreviewLimit+1))
	if err != nil {
		writeErr(w, 500, "could not read task log file")
		return
	}
	truncated := len(data) > taskLogPreviewLimit
	if truncated {
		data = data[:taskLogPreviewLimit]
		for len(data) > 0 {
			_, n := utf8.DecodeLastRune(data)
			if n > 1 || data[len(data)-1] < utf8.RuneSelf {
				break
			}
			data = data[:len(data)-1]
		}
	}
	binary := bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)
	content := ""
	if !binary {
		content = string(data)
	}
	writeJSON(w, 200, map[string]any{"content": content, "truncated": truncated, "binary": binary})
}
