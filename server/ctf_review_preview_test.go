package server

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestChallengeArtifactPreviewPathAndTypes(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "task")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(root, "evidence.txt")
	outside := filepath.Join(base, "other.txt")
	for _, path := range []string{inside, outside} {
		if err := os.WriteFile(path, []byte("HTTP/1.1 200 OK\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := resolveChallengeArtifact(root, "evidence.txt"); err != nil || got != inside {
		t.Fatalf("task file: %q %v", got, err)
	}
	for _, path := range []string{"../other.txt", outside} {
		if _, err := resolveChallengeArtifact(root, path); !errors.Is(err, errChallengeArtifactOutside) {
			t.Fatalf("outside path %q: %v", path, err)
		}
	}
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(outside, link); err == nil {
		if _, err := resolveChallengeArtifact(root, link); !errors.Is(err, errChallengeArtifactOutside) {
			t.Fatalf("symlink escape: %v", err)
		}
	}
	for path, want := range map[string]string{
		"evidence.txt": "text/plain; charset=utf-8", "exploit.py": "text/plain; charset=utf-8",
		"voice.mp3": "audio/mpeg", "image.png": "image/png", "report.pdf": "application/pdf",
		"capture.pcap": "",
	} {
		if got := challengePreviewType(path); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

func TestUploadedFilesInDescription(t *testing.T) {
	root := filepath.Join(t.TempDir(), "drafts", "sample", "uploads")
	path := filepath.Join(root, "evidence one.img")
	description := "Recover the deleted file.\n\n" + uploadedFileMarker + " worker can open them by path:\n- " + path + " (12.0 MB)\n"
	paths := uploadedFilesInDescription(description)
	if len(paths) != 1 || paths[0] != path {
		t.Fatalf("uploaded files: %+v", paths)
	}
	if got := uploadedFilesInDescription("No uploaded files"); len(got) != 0 {
		t.Fatalf("unexpected files: %+v", got)
	}
}
