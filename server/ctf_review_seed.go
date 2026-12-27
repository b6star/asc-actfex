package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
const uploadedBundleSource = "Task upload manifest"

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
		log.Printf("[ctf] could not read supplied artifacts for task %d: %v", taskID, err)
		return
	}
	// Preserve old per-file artifacts and their stable IDs. New tasks use one
	// bundle node whose members are recorded in metadata.
	for _, record := range previous {
		if record.Kind == "artifact" && (record.Metadata.Source == uploadedBundleSource ||
			strings.HasPrefix(record.Metadata.Source, "Uploaded file: ")) {
			return
		}
	}
	drafts, err := filepath.EvalSymlinks(filepath.Join(s.m.dir, "drafts"))
	if err != nil {
		log.Printf("[ctf] could not resolve drafts directory for task %d: %v", taskID, err)
		return
	}
	taskRoot := db.TaskWorkspaceDir(s.m.dir, task.ID, task.CTFName)
	members := make([]db.CTFArtifactMember, 0, len(files))
	seen := make(map[string]bool, len(files))
	for _, source := range files {
		if seen[source] {
			continue
		}
		seen[source] = true
		resolved, err := filepath.EvalSymlinks(source)
		if err != nil || !pathInside(drafts, resolved) {
			log.Printf("[ctf] supplied file unavailable or outside drafts for task %d", taskID)
			return
		}
		rel, err := filepath.Rel(drafts, resolved)
		if err != nil {
			return
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) != 3 || parts[1] != "uploads" {
			log.Printf("[ctf] invalid supplied-file location for task %d", taskID)
			return
		}
		input, err := os.Open(resolved)
		if err != nil {
			return
		}
		info, err := input.Stat()
		if err != nil || !info.Mode().IsRegular() {
			input.Close()
			return
		}
		if err := os.MkdirAll(filepath.Join(taskRoot, "uploads"), 0o755); err != nil {
			input.Close()
			return
		}
		tmp, err := os.CreateTemp(filepath.Join(taskRoot, "uploads"), ".ctf-seed-*")
		if err != nil {
			input.Close()
			return
		}
		hash := sha256.New()
		size, copyErr := io.Copy(io.MultiWriter(tmp, hash), input)
		closeErr := tmp.Close()
		input.Close()
		if copyErr != nil || closeErr != nil {
			os.Remove(tmp.Name())
			return
		}
		digest := hex.EncodeToString(hash.Sum(nil))
		relTarget := filepath.Join("uploads", digest[:12], filepath.Base(resolved))
		destination := filepath.Join(taskRoot, relTarget)
		if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
			os.Remove(tmp.Name())
			return
		}
		if _, err := os.Stat(destination); errors.Is(err, os.ErrNotExist) {
			if err := os.Rename(tmp.Name(), destination); err != nil {
				os.Remove(tmp.Name())
				return
			}
		} else {
			os.Remove(tmp.Name())
		}
		members = append(members, db.CTFArtifactMember{
			Name: filepath.Base(resolved), Path: filepath.ToSlash(relTarget), SHA256: digest,
			Bytes: size, Source: source,
		})
	}
	if len(members) == 0 {
		return
	}
	// The manifest itself is the bundle's previewable file. Its content hash
	// gives retries the same record identity without renumbering any old nodes.
	manifest, err := json.MarshalIndent(members, "", "  ")
	if err != nil {
		return
	}
	manifest = append(manifest, '\n')
	digest := sha256.Sum256(manifest)
	hash := hex.EncodeToString(digest[:])
	relManifest := filepath.Join("uploads", "bundles", hash[:12]+".json")
	manifestPath := filepath.Join(taskRoot, relManifest)
	if err := os.MkdirAll(filepath.Dir(manifestPath), 0o755); err != nil {
		return
	}
	if err := os.WriteFile(manifestPath, manifest, 0o600); err != nil {
		return
	}
	size := int64(len(manifest))
	_, err = s.m.pg.AddCTFReview(ctx, taskID, db.CTFReviewRecord{
		Kind: "artifact", Title: "Supplied files (" + strconv.Itoa(len(members)) + ")",
		Description: "Original files supplied with the challenge.",
		Metadata: db.CTFReviewMetadata{Path: filepath.ToSlash(relManifest), SHA256: hash,
			Bytes: &size, Source: uploadedBundleSource, Members: members},
	})
	if err != nil && !errors.Is(err, db.ErrCTFReviewInput) {
		log.Printf("[ctf] could not register supplied artifact for task %d: %v", taskID, err)
	}
}
