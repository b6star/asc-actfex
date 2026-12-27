package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

func (s *Server) ctfReview(w http.ResponseWriter, r *http.Request) {
	task, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "task not found")
		return
	}
	taskID, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "invalid stored task ID")
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		s.syncUploadedChallengeArtifacts(ctx, task, taskID)
		records, err := s.m.pg.ListCTFReview(ctx, taskID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "could not load challenge records")
			return
		}
		writeJSON(w, http.StatusOK, records)
		return
	}
	var input db.CTFReviewRecord
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil || dec.Decode(new(any)) != io.EOF {
		writeErr(w, http.StatusBadRequest, "invalid challenge record JSON")
		return
	}
	record, err := s.m.pg.AddCTFReview(ctx, taskID, input)
	switch {
	case errors.Is(err, db.ErrCTFReviewInput):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, sql.ErrNoRows):
		writeErr(w, http.StatusNotFound, "task not found")
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "could not save challenge record")
	default:
		writeJSON(w, http.StatusCreated, record)
	}
}

func (s *Server) challengeRecordRequest(w http.ResponseWriter, r *http.Request) (*Task, db.CTFReviewRecord, bool) {
	task, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return nil, db.CTFReviewRecord{}, false
	}
	taskID, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		writeErr(w, 500, "invalid stored task ID")
		return nil, db.CTFReviewRecord{}, false
	}
	recordID, err := strconv.ParseInt(r.PathValue("record"), 10, 64)
	if err != nil || recordID <= 0 {
		writeErr(w, 400, "invalid record ID")
		return nil, db.CTFReviewRecord{}, false
	}
	record, err := s.m.pg.GetCTFReview(r.Context(), taskID, recordID)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, 404, "record not found")
		return nil, db.CTFReviewRecord{}, false
	}
	if err != nil {
		writeErr(w, 500, "could not load challenge record")
		return nil, db.CTFReviewRecord{}, false
	}
	return task, record, true
}

func (s *Server) ctfReviewActivity(w http.ResponseWriter, r *http.Request) {
	task, record, ok := s.challengeRecordRequest(w, r)
	if !ok {
		return
	}
	if record.Metadata.ActivityID == nil {
		writeErr(w, 404, "no linked execution entry")
		return
	}
	entries, err := s.m.pg.Exploration(task.ExpID).ActivityByIDs([]int64{*record.Metadata.ActivityID})
	if err != nil {
		writeErr(w, 500, "could not load execution entry")
		return
	}
	if len(entries) != 1 {
		writeErr(w, 404, "execution entry not found")
		return
	}
	a := entries[0]
	writeJSON(w, 200, map[string]any{"id": a.ID, "kind": a.Kind, "tool": a.Tool, "summary": a.Summary, "detail": a.Detail, "created_at": a.CreatedAt})
}

func challengePreviewType(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	case ".bmp":
		return "image/bmp"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".ogg":
		return "audio/ogg"
	case ".m4a":
		return "audio/mp4"
	case ".flac":
		return "audio/flac"
	case ".webm":
		return "video/webm"
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".pdf":
		return "application/pdf"
	case ".txt", ".md", ".log", ".json", ".jsonl", ".xml", ".html", ".css", ".js", ".jsx", ".ts", ".tsx", ".py", ".go", ".rs", ".c", ".h", ".cpp", ".java", ".sh", ".sql", ".yaml", ".yml", ".toml", ".ini", ".csv", ".svg":
		return "text/plain; charset=utf-8"
	default:
		return ""
	}
}

var errChallengeArtifactOutside = errors.New("artifact outside task workspace")

func resolveChallengeArtifact(rootDir, recordedPath string) (string, error) {
	root, err := filepath.EvalSymlinks(rootDir)
	if err != nil {
		return "", err
	}
	path := filepath.FromSlash(strings.TrimSpace(recordedPath))
	if path == "" {
		return "", os.ErrNotExist
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", errChallengeArtifactOutside
	}
	return resolved, nil
}

func (s *Server) ctfReviewPreview(w http.ResponseWriter, r *http.Request) {
	task, record, ok := s.challengeRecordRequest(w, r)
	if !ok {
		return
	}
	if record.Kind != "artifact" {
		writeErr(w, 400, "record is not a file artifact")
		return
	}
	recordedPath := record.Metadata.Path
	if member := r.URL.Query().Get("member"); member != "" {
		index, err := strconv.Atoi(member)
		if err != nil || index < 0 || index >= len(record.Metadata.Members) {
			writeErr(w, 400, "invalid artifact member")
			return
		}
		recordedPath = record.Metadata.Members[index].Path
	}
	resolved, err := resolveChallengeArtifact(db.TaskWorkspaceDir(s.m.dir, task.ID, task.CTFName), recordedPath)
	if errors.Is(err, errChallengeArtifactOutside) {
		writeErr(w, 403, "artifact file is outside this task workspace")
		return
	}
	if err != nil {
		writeErr(w, 404, "artifact file not found")
		return
	}
	file, err := os.Open(resolved)
	if err != nil {
		writeErr(w, 404, "artifact file not found")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		writeErr(w, 404, "artifact file not found")
		return
	}
	mediaType := challengePreviewType(resolved)
	download := r.URL.Query().Get("download") == "1"
	if r.URL.Query().Get("head") == "1" {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(200)
		_, _ = io.CopyN(w, file, 64<<10)
		return
	}
	if !download && mediaType == "" {
		writeErr(w, 415, "preview unavailable for this file type")
		return
	}
	if !download && strings.HasPrefix(mediaType, "text/") && info.Size() > 4<<20 {
		writeErr(w, 413, "text preview exceeds 4 MiB; download the file instead")
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	if download {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
	} else {
		w.Header().Set("Content-Type", mediaType)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	http.ServeContent(w, r, filepath.Base(resolved), info.ModTime(), file)
}
