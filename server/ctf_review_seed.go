package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

const uploadedFileMarker = "[Uploaded Files (Absolute Paths)]"

// The task editor appends this manifest when files are staged before task
// creation. Keep the original staging files for existing worker references;
// copy each supplied artifact into the task workspace for scoped previews.
func uploadedFilesInDescription(description string) []string {
	_, manifest, ok := strings.Cut(description, uploadedFileMarker)
	if !ok {
		return nil
	}
	var paths []string
	for _, line := range strings.Split(manifest, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		body := strings.TrimSpace(strings.TrimPrefix(line, "- "))
		if index := strings.LastIndex(body, " ("); index > 0 && strings.HasSuffix(body, ")") {
			body = body[:index]
		}
		if filepath.IsAbs(body) {
			paths = append(paths, body)
		}
	}
	return paths
}

func pathInside(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func (s *Server) syncUploadedChallengeArtifacts(ctx context.Context, task *Task, taskID int64) {
	files := uploadedFilesInDescription(task.Description)
	if len(files) == 0 {
		return
	}
	previous, err := s.m.pg.ListCTFReview(ctx, taskID)
	if err != nil {
		return
	}
	seen := make(map[string]bool, len(previous))
	for _, record := range previous {
		if record.Kind == "artifact" {
			seen[record.Metadata.Source] = true
		}
	}
	drafts, err := filepath.EvalSymlinks(filepath.Join(s.m.dir, "drafts"))
	if err != nil {
		return
	}
	taskRoot := db.TaskWorkspaceDir(s.m.dir, task.ID, task.CTFName)
	for _, source := range files {
		label := "Uploaded file: " + source
		if seen[label] {
			continue
		}
		resolved, err := filepath.EvalSymlinks(source)
		if err != nil || !pathInside(drafts, resolved) {
			continue
		}
		rel, err := filepath.Rel(drafts, resolved)
		if err != nil {
			continue
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) != 3 || parts[1] != "uploads" {
			continue
		}
		input, err := os.Open(resolved)
		if err != nil {
			continue
		}
		info, err := input.Stat()
		if err != nil || !info.Mode().IsRegular() {
			input.Close()
			continue
		}
		if err := os.MkdirAll(filepath.Join(taskRoot, "uploads"), 0o755); err != nil {
			input.Close()
			continue
		}
		tmp, err := os.CreateTemp(filepath.Join(taskRoot, "uploads"), ".ctf-seed-*")
		if err != nil {
			input.Close()
			continue
		}
		hash := sha256.New()
		size, copyErr := io.Copy(io.MultiWriter(tmp, hash), input)
		closeErr := tmp.Close()
		input.Close()
		if copyErr != nil || closeErr != nil {
			os.Remove(tmp.Name())
			continue
		}
		digest := hex.EncodeToString(hash.Sum(nil))
		relTarget := filepath.Join("uploads", digest[:12], filepath.Base(resolved))
		destination := filepath.Join(taskRoot, relTarget)
		if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
			os.Remove(tmp.Name())
			continue
		}
		if _, err := os.Stat(destination); errors.Is(err, os.ErrNotExist) {
			if err := os.Rename(tmp.Name(), destination); err != nil {
				os.Remove(tmp.Name())
				continue
			}
		} else {
			os.Remove(tmp.Name())
		}
		_, err = s.m.pg.AddCTFReview(ctx, taskID, db.CTFReviewRecord{
			Kind: "artifact", Title: filepath.Base(resolved),
			Description: "Original file supplied with the challenge.",
			Metadata:    db.CTFReviewMetadata{Path: filepath.ToSlash(relTarget), SHA256: digest, Bytes: &size, Source: label},
		})
		if err != nil && !errors.Is(err, db.ErrCTFReviewInput) {
			log.Printf("[ctf] could not register supplied artifact for task %s: %v", strconv.FormatInt(taskID, 10), err)
		}
		seen[label] = true
	}
}
