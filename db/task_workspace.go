package db

import (
	"database/sql"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
)

var ctfPathSeparators = regexp.MustCompile(`[^\pL\pN]+`)
var windowsDeviceName = regexp.MustCompile(`^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³])$`)

func TaskWorkspaceDir(base, taskID string, ctfName ...string) string {
	if len(ctfName) == 0 || strings.TrimSpace(ctfName[0]) == "" {
		return filepath.Join(base, "tasks", taskID)
	}
	slug := strings.Trim(ctfPathSeparators.ReplaceAllString(strings.ToLower(ctfName[0]), "-"), "-")
	slug = strings.TrimSuffix(slug, "-ctf")
	if slug == "" {
		slug = "ctf"
	}
	if windowsDeviceName.MatchString(slug) {
		slug = "ctf-" + slug
	}
	return filepath.Join(base, "ctf", slug, taskID)
}

// TaskCTFName reads the workspace label for an exploration's owning task.
func (s *ExplorationStore) TaskCTFName() (string, error) {
	var name string
	err := s.db.QueryRow("SELECT ctf_name FROM tasks WHERE exploration_id=$1", s.expID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

// TaskFlagFormat reads the operator-provided flag format for this exploration.
func (s *ExplorationStore) TaskFlagFormat() (string, error) {
	var format string
	err := s.db.QueryRow("SELECT flag_format FROM tasks WHERE exploration_id=$1", s.expID).Scan(&format)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return format, err
}
