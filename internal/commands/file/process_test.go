package file

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/yeka/zip"
)

func TestFsWalkerSingleFile(t *testing.T) {
	var visited []string
	_, err := fsWalker(fakeMalwareSample, false, func(path string, d os.FileInfo) {
		visited = append(visited, d.Name())
	})
	if err != nil {
		t.Fatalf("fsWalker failed: %s", err)
	}
	if len(visited) != 1 {
		t.Fatalf("expected 1 file, got %d", len(visited))
	}
	if visited[0] != "sample" {
		t.Fatalf("expected sample, got %s", visited[0])
	}
}

func TestFsWalkerDirectory(t *testing.T) {
	dir := t.TempDir()
	// create some files
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("test"), 0600); err != nil {
			t.Fatalf("failed to create file: %s", err)
		}
	}
	// create a subdirectory with a file
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatalf("failed to create dir: %s", err)
	}
	if err := os.WriteFile(filepath.Join(sub, "d.txt"), []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}

	var visited []string
	_, err := fsWalker(dir, false, func(path string, d os.FileInfo) {
		visited = append(visited, d.Name())
	})
	if err != nil {
		t.Fatalf("fsWalker failed: %s", err)
	}
	if len(visited) != 4 {
		t.Fatalf("expected 4 files, got %d: %v", len(visited), visited)
	}
}

func TestFsWalkerSkipsDirectories(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0755); err != nil {
		t.Fatalf("failed to create dir: %s", err)
	}

	var visited []string
	_, err := fsWalker(dir, false, func(path string, d os.FileInfo) {
		visited = append(visited, d.Name())
		if d.IsDir() {
			t.Fatalf("handler should not be called with directory, got %s", d.Name())
		}
	})
	if err != nil {
		t.Fatalf("fsWalker failed: %s", err)
	}
	if len(visited) != 1 {
		t.Fatalf("expected 1 file, got %d", len(visited))
	}
}

func TestFsWalkerNonExistentPath(t *testing.T) {
	_, err := fsWalker("/tmp/does_not_exist_at_all", false, func(path string, d os.FileInfo) {
		t.Fatal("should not be called")
	})
	if err == nil {
		t.Fatal("expected error for non-existent path")
	}
}

func TestFsWalkerPassesFilePath(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatalf("failed to create dir: %s", err)
	}
	if err := os.WriteFile(filepath.Join(sub, "deep.txt"), []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}

	var paths []string
	_, err := fsWalker(dir, false, func(path string, d os.FileInfo) {
		paths = append(paths, path)
	})
	if err != nil {
		t.Fatalf("fsWalker failed: %s", err)
	}
	if len(paths) != 1 {
		t.Fatalf("expected 1 path, got %d: %v", len(paths), paths)
	}
	expected := filepath.Join(sub, "deep.txt")
	if paths[0] != expected {
		t.Fatalf("expected path %q, got %q", expected, paths[0])
	}
}

func TestFsWalkerIgnoreHidden(t *testing.T) {
	dir := t.TempDir()
	// visible file
	if err := os.WriteFile(filepath.Join(dir, "visible.txt"), []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}
	// hidden file
	if err := os.WriteFile(filepath.Join(dir, ".hidden"), []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}
	// hidden directory with a file inside
	hiddenDir := filepath.Join(dir, ".hiddendir")
	if err := os.Mkdir(hiddenDir, 0755); err != nil {
		t.Fatalf("failed to create dir: %s", err)
	}
	if err := os.WriteFile(filepath.Join(hiddenDir, "inside.txt"), []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}

	var visited []string
	_, err := fsWalker(dir, true, func(path string, d os.FileInfo) {
		visited = append(visited, d.Name())
	})
	if err != nil {
		t.Fatalf("fsWalker failed: %s", err)
	}
	if len(visited) != 1 {
		t.Fatalf("expected 1 file (only visible.txt), got %d: %v", len(visited), visited)
	}
	if visited[0] != "visible.txt" {
		t.Fatalf("expected visible.txt, got %s", visited[0])
	}
}

func TestFsWalkerIgnoreHiddenDotfiles(t *testing.T) {
	dir := t.TempDir()
	// create common dotfiles that should be ignored
	for _, name := range []string{".gitignore", ".env", ".dockerignore"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("test"), 0600); err != nil {
			t.Fatalf("failed to create file: %s", err)
		}
	}
	// create a visible file
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}
	// create nested dotfile inside a subdirectory
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatalf("failed to create dir: %s", err)
	}
	if err := os.WriteFile(filepath.Join(sub, ".gitignore"), []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}
	if err := os.WriteFile(filepath.Join(sub, "readme.md"), []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}

	var visited []string
	_, err := fsWalker(dir, true, func(path string, d os.FileInfo) {
		visited = append(visited, d.Name())
	})
	if err != nil {
		t.Fatalf("fsWalker failed: %s", err)
	}
	sort.Strings(visited)
	if len(visited) != 2 {
		t.Fatalf("expected 2 files (main.go, readme.md), got %d: %v", len(visited), visited)
	}
	if visited[0] != "main.go" || visited[1] != "readme.md" {
		t.Fatalf("expected [main.go, readme.md], got %v", visited)
	}
}

func TestFsWalkerIgnoreHiddenSingleFile(t *testing.T) {
	dir := t.TempDir()
	hiddenFile := filepath.Join(dir, ".gitignore")
	if err := os.WriteFile(hiddenFile, []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}

	var visited []string
	_, err := fsWalker(hiddenFile, true, func(path string, d os.FileInfo) {
		visited = append(visited, d.Name())
	})
	if err != nil {
		t.Fatalf("fsWalker failed: %s", err)
	}
	if len(visited) != 0 {
		t.Fatalf("expected 0 files when ignoring hidden single file, got %d: %v", len(visited), visited)
	}
}

func TestFsWalkerIncludeHidden(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "visible.txt"), []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden"), []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}

	var visited []string
	_, err := fsWalker(dir, false, func(path string, d os.FileInfo) {
		visited = append(visited, d.Name())
	})
	if err != nil {
		t.Fatalf("fsWalker failed: %s", err)
	}
	sort.Strings(visited)
	if len(visited) != 2 {
		t.Fatalf("expected 2 files, got %d: %v", len(visited), visited)
	}
}

func TestFsWalkerSkipsEmptyFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "content.txt"), []byte("test"), 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}
	for _, name := range []string{"empty1.txt", "empty2.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatalf("failed to create file: %s", err)
		}
	}

	var visited []string
	emptyFiles, err := fsWalker(dir, false, func(path string, d os.FileInfo) {
		visited = append(visited, d.Name())
	})
	if err != nil {
		t.Fatalf("fsWalker failed: %s", err)
	}

	// empty content is rejected by the API, so it never leaves the machine
	if len(visited) != 1 || visited[0] != "content.txt" {
		t.Fatalf("expected only content.txt, got %v", visited)
	}
	if emptyFiles != 2 {
		t.Fatalf("expected 2 empty files reported, got %d", emptyFiles)
	}
}

func TestFsWalkerSkipsEmptySingleFile(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatalf("failed to create file: %s", err)
	}

	var visited []string
	emptyFiles, err := fsWalker(empty, false, func(path string, d os.FileInfo) {
		visited = append(visited, d.Name())
	})
	if err != nil {
		t.Fatalf("fsWalker failed: %s", err)
	}
	if len(visited) != 0 {
		t.Fatalf("expected no files, got %v", visited)
	}
	if emptyFiles != 1 {
		t.Fatalf("expected 1 empty file reported, got %d", emptyFiles)
	}
}

func TestExpandHomePath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	for input, want := range map[string]string{
		"~":           home,
		"~/downloads": filepath.Join(home, "downloads"),
		"$HOME/file":  "$HOME/file",
		"./~":         "./~",
	} {
		got, err := expandHomePath(input)
		if err != nil {
			t.Fatalf("expandHomePath(%q): %v", input, err)
		}
		if got != want {
			t.Errorf("expandHomePath(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestPrepareScanRootSuggestsCaseCorrection(t *testing.T) {
	dir := t.TempDir()
	actual := filepath.Join(dir, "Downloads")
	if err := os.Mkdir(actual, 0700); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "downloads")
	if _, err := os.Stat(input); err == nil {
		t.Skip("filesystem is case-insensitive")
	}
	_, err := prepareScanRoot(input)
	if err == nil {
		t.Fatal("expected a missing path error")
	}
	if !strings.Contains(err.Error(), "Did you mean "+actual+"?") {
		t.Fatalf("case suggestion missing from %q", err)
	}
}

func TestPrepareScanRootEmptyPath(t *testing.T) {
	_, err := prepareScanRoot("")
	if err == nil {
		t.Fatal("expected an empty path error")
	}
	if want := "there's no file or folder at . Check the path and try again."; err.Error() != want {
		t.Fatalf("got %q, want %q", err, want)
	}
}

func TestProcessAndAsyncAcceptMultiplePaths(t *testing.T) {
	profileName, metadata := "default", ""
	perf := false
	commands := []*cobra.Command{
		processCommand(context.Background(), &profileName, &metadata, &perf),
		asyncCommand(context.Background(), &profileName, &metadata, &perf),
	}
	for _, cmd := range commands {
		if err := cmd.Args(cmd, []string{"first.txt", "second.txt"}); err != nil {
			t.Errorf("%s rejected multiple paths: %v", cmd.Name(), err)
		}
		if err := cmd.Args(cmd, nil); err == nil {
			t.Errorf("%s accepted no path", cmd.Name())
		}
	}
}

func TestScanMultiplePathsDeduplicatesAndPreflights(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		requests.Add(1)
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"abc"}`)
	}))
	defer server.Close()
	p := &profile.Profile{Endpoint: strings.TrimPrefix(server.URL, "http://"), Credentials: "key:secret"}

	dir := t.TempDir()
	first := filepath.Join(dir, "first.txt")
	second := filepath.Join(dir, "second.txt")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(dir, "first-link.txt")
	if err := os.Symlink(first, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	report, err := scan(context.Background(), p, scanOptions{
		paths:       []string{first, dir, alias, second},
		concurrency: 1,
		async:       true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("sent %d requests, want one per distinct file", got)
	}
	if got := len(report.sent); got != 2 {
		t.Fatalf("reported %d submitted files, want 2", got)
	}

	missing := filepath.Join(dir, "missing.txt")
	requests.Store(0)
	_, err = scan(context.Background(), p, scanOptions{
		paths:       []string{first, missing},
		concurrency: 1,
		async:       true,
	})
	if err == nil || !errors.Is(err, os.ErrNotExist) && !strings.Contains(err.Error(), "there's no file or folder") {
		t.Fatalf("expected a missing path error, got %v", err)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("sent %d requests before rejecting the missing path", got)
	}
}

func TestScanDirectorySymlinks(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		requests.Add(1)
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"abc"}`)
	}))
	defer server.Close()
	p := &profile.Profile{Endpoint: strings.TrimPrefix(server.URL, "http://"), Credentials: "key:secret"}

	base := t.TempDir()
	root := filepath.Join(base, "root")
	target := filepath.Join(base, "linked")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "inside.txt")
	if err := os.WriteFile(file, []byte("inside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "outside.txt"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "linked-directory")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	linkedRoot := filepath.Join(base, "root-link")
	if err := os.Symlink(root, linkedRoot); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}

	report, err := scan(context.Background(), p, scanOptions{
		paths:       []string{root},
		concurrency: 1,
		async:       true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("scanned %d files, want only the file in the selected directory", got)
	}
	if report.symlinkDirs != 1 {
		t.Fatalf("reported %d skipped linked directories, want 1", report.symlinkDirs)
	}

	report, err = scan(context.Background(), p, scanOptions{
		paths:       []string{linkedRoot},
		concurrency: 1,
		async:       true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("scanned %d total files through the directory link, want one additional file", got)
	}
	if len(report.sent) != 1 || report.sent[0].path != filepath.Join(linkedRoot, "inside.txt") {
		t.Fatalf("directory-link scan reported unexpected paths: %+v", report.sent)
	}
}

func TestScanDuplicateArchivesWithPassword(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		requests.Add(1)
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"abc"}`)
	}))
	defer server.Close()
	p := &profile.Profile{Endpoint: strings.TrimPrefix(server.URL, "http://"), Credentials: "key:secret"}

	archive := filepath.Join(t.TempDir(), "sample.zip")
	writeZip(t, archive, zipEntry{name: "inside.txt", content: []byte("content"), method: zip.AES256Encryption})
	report, err := scan(context.Background(), p, scanOptions{
		paths:       []string{archive, archive},
		concurrency: 1,
		async:       true,
		archive:     testArchiveOptions(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 1 || len(report.sent) != 1 {
		t.Fatalf("archive duplicate produced %d requests and %d results, want 1 each", got, len(report.sent))
	}
}
