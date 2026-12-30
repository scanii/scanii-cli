package file

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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

func TestExpandHomePathPreservesUnixBackslashFilename(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("backslashes are path separators on Windows")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	got, err := expandHomePath("~/" + `\leading`)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, `\leading`)
	if got != want {
		t.Fatalf("expanded a valid leading backslash away: got %q, want %q", got, want)
	}
}

func TestExpandHomePreservesSymlinkParentComponents(t *testing.T) {
	base := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", base)
		drive := filepath.VolumeName(base)
		t.Setenv("HOMEDRIVE", drive)
		t.Setenv("HOMEPATH", strings.TrimPrefix(base, drive))
	} else {
		t.Setenv("HOME", base)
	}

	target := filepath.Join(base, "real", "sub")
	actual := filepath.Join(base, "real", "folder")
	decoy := filepath.Join(base, "folder")
	for _, dir := range []string{target, actual, decoy} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(actual, "file.txt"), []byte("right-content"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(decoy, "file.txt"), []byte("wrong-content"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(base, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	sep := string(filepath.Separator)
	input := "~" + sep + "link" + sep + ".." + sep + "folder"
	wantExpanded := base + sep + "link" + sep + ".." + sep + "folder"
	expanded, err := expandHomePath(input)
	if err != nil {
		t.Fatal(err)
	}
	if expanded != wantExpanded {
		t.Fatalf("expanded %q to %q, want the uncleaned path %q", input, expanded, wantExpanded)
	}
	resolved, err := resolvePath(expanded)
	if err != nil {
		t.Fatal(err)
	}
	resolvedInfo, err := os.Stat(resolved)
	if err != nil {
		t.Fatal(err)
	}
	actualInfo, err := os.Stat(actual)
	if err != nil {
		t.Fatal(err)
	}
	decoyInfo, err := os.Stat(decoy)
	if err != nil {
		t.Fatal(err)
	}
	nativeInfo, err := os.Stat(expanded)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(nativeInfo, actualInfo) && !os.SameFile(nativeInfo, decoyInfo) {
		t.Fatalf("native path %q identified neither target nor decoy", expanded)
	}
	if !os.SameFile(resolvedInfo, nativeInfo) {
		t.Fatalf("resolved %q to a different file than native path semantics", expanded)
	}

	var body bytes.Buffer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(&body, r.Body)
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"abc"}`)
	}))
	defer server.Close()
	p := &profile.Profile{Endpoint: strings.TrimPrefix(server.URL, "http://"), Credentials: "key:secret"}
	if _, err := scan(context.Background(), p, scanOptions{paths: []string{input}, concurrency: 1, async: true}); err != nil {
		t.Fatal(err)
	}
	wantContent, wrongContent := "right-content", "wrong-content"
	if os.SameFile(nativeInfo, decoyInfo) {
		wantContent, wrongContent = wrongContent, wantContent
	}
	if !bytes.Contains(body.Bytes(), []byte(wantContent)) || bytes.Contains(body.Bytes(), []byte(wrongContent)) {
		t.Fatalf("upload did not follow native path semantics for %q: %q", expanded, body.String())
	}
}

func TestWindowsDriveRootedPathUsesNativeVolume(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows path semantics")
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tempDir := t.TempDir()
	if filepath.VolumeName(tempDir) != filepath.VolumeName(cwd) {
		t.Skip("temporary directory is on a different drive from the current directory")
	}
	file := filepath.Join(tempDir, "report.pdf")
	if err := os.WriteFile(file, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	driveRoot := filepath.VolumeName(cwd) + string(filepath.Separator)
	relative, err := filepath.Rel(driveRoot, file)
	if err != nil {
		t.Fatal(err)
	}
	rooted := string(filepath.Separator) + relative

	root, err := prepareScanRoot(rooted)
	if err != nil {
		t.Fatal(err)
	}
	originalInfo, err := os.Stat(rooted)
	if err != nil {
		t.Fatal(err)
	}
	resolvedInfo, err := os.Stat(root.walkPath)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(originalInfo, resolvedInfo) {
		t.Fatalf("resolved drive-rooted path %q to a different file", rooted)
	}
}

func TestWindowsDriveRelativePathUsesNativeVolume(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows path semantics")
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tempDir := t.TempDir()
	if filepath.VolumeName(tempDir) != filepath.VolumeName(cwd) {
		t.Skip("temporary directory is on a different drive from the current directory")
	}
	t.Chdir(tempDir)
	t.Setenv("PWD", tempDir)

	file := filepath.Join(tempDir, "report.pdf")
	if err := os.WriteFile(file, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	driveRelative := filepath.VolumeName(tempDir) + "report.pdf"
	root, err := prepareScanRoot(driveRelative)
	if err != nil {
		t.Fatal(err)
	}
	originalInfo, err := os.Stat(driveRelative)
	if err != nil {
		t.Fatal(err)
	}
	resolvedInfo, err := os.Stat(root.walkPath)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(originalInfo, resolvedInfo) {
		t.Fatalf("resolved drive-relative path %q to a different file", driveRelative)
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

func TestMissingPathErrorPreservesLiteralTildeDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tilde expansion is a Unix shell behavior")
	}
	base := t.TempDir()
	cwd := filepath.Join(base, "work")
	home := filepath.Join(base, "home")
	localDir := filepath.Join(cwd, "~", "Downloads")
	homeDir := filepath.Join(home, "Downloads")
	for _, dir := range []string{localDir, homeDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	localFile := filepath.Join(localDir, "File.txt")
	homeFile := filepath.Join(homeDir, "File.txt")
	for _, file := range []string{localFile, homeFile} {
		if err := os.WriteFile(file, []byte(file), 0600); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("HOME", home)
	t.Chdir(cwd)
	t.Setenv("PWD", cwd)
	sep := string(filepath.Separator)
	input := strings.Join([]string{".", "~", "downloads", "file.txt"}, sep)
	if _, err := os.Stat(input); err == nil {
		t.Skip("filesystem is case-insensitive")
	}
	_, err := prepareScanRoot(input)
	if err == nil {
		t.Fatal("expected a missing path error")
	}
	const marker = "Did you mean "
	message := err.Error()
	start := strings.LastIndex(message, marker)
	if start < 0 {
		t.Fatalf("case suggestion missing from %q", message)
	}
	suggestion := strings.TrimSuffix(message[start+len(marker):], "?")
	if !strings.HasPrefix(suggestion, "."+sep+"~"+sep) {
		t.Fatalf("literal tilde suggestion lost its ./ prefix: %q", suggestion)
	}

	shellPath := suggestion
	if strings.HasPrefix(shellPath, "~"+sep) {
		shellPath = filepath.Join(home, strings.TrimPrefix(shellPath, "~"+sep))
	}
	suggestedInfo, err := os.Stat(shellPath)
	if err != nil {
		t.Fatalf("suggestion %q does not resolve: %v", suggestion, err)
	}
	localInfo, err := os.Stat(localFile)
	if err != nil {
		t.Fatal(err)
	}
	homeInfo, err := os.Stat(homeFile)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(suggestedInfo, localInfo) || os.SameFile(suggestedInfo, homeInfo) {
		t.Fatalf("suggestion %q resolves to the home target instead of the local literal-tilde target", suggestion)
	}
}

func TestCaseSuggestionPreservesSymlinkParentSemantics(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "real", "sub")
	actualDir := filepath.Join(base, "real", "Downloads")
	decoyDir := filepath.Join(base, "Downloads")
	for _, dir := range []string{target, actualDir, decoyDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	actualFile := filepath.Join(actualDir, "File.txt")
	decoyFile := filepath.Join(decoyDir, "File.txt")
	for _, file := range []string{actualFile, decoyFile} {
		if err := os.WriteFile(file, []byte(file), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, filepath.Join(base, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	input := base + string(filepath.Separator) + "link" + string(filepath.Separator) + ".." + string(filepath.Separator) + "downloads" + string(filepath.Separator) + "file.txt"
	if _, err := os.Stat(input); err == nil {
		t.Skip("filesystem is case-insensitive")
	}

	suggestion := caseSuggestion(input)
	if suggestion == "" {
		t.Fatal("expected a case-correction suggestion")
	}
	suggestedInfo, err := os.Stat(suggestion)
	if err != nil {
		t.Fatalf("suggestion %q is not an existing path: %v", suggestion, err)
	}
	actualInfo, err := os.Stat(actualFile)
	if err != nil {
		t.Fatal(err)
	}
	decoyInfo, err := os.Stat(decoyFile)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(suggestedInfo, actualInfo) || os.SameFile(suggestedInfo, decoyInfo) {
		t.Fatalf("suggestion %q does not identify the path reached through the symlink", suggestion)
	}
}

func TestCaseSuggestionPreservesParentRelativePaths(t *testing.T) {
	for _, levels := range []int{1, 2} {
		t.Run(fmt.Sprintf("levels=%d", levels), func(t *testing.T) {
			base := t.TempDir()
			cwd := filepath.Join(base, "work", "current")
			if err := os.MkdirAll(cwd, 0700); err != nil {
				t.Fatal(err)
			}
			actualParent := filepath.Join(base, "work")
			if levels == 2 {
				actualParent = base
			}
			actualDir := filepath.Join(actualParent, "Downloads")
			decoyDir := filepath.Join(cwd, "Downloads")
			for _, dir := range []string{actualDir, decoyDir} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			actualFile := filepath.Join(actualDir, "File.txt")
			decoyFile := filepath.Join(decoyDir, "File.txt")
			for _, file := range []string{actualFile, decoyFile} {
				if err := os.WriteFile(file, []byte(file), 0600); err != nil {
					t.Fatal(err)
				}
			}

			t.Chdir(cwd)
			t.Setenv("PWD", cwd)
			sep := string(filepath.Separator)
			input := strings.Repeat(".."+sep, levels) + "downloads" + sep + "file.txt"
			if _, err := os.Stat(input); err == nil {
				t.Skip("filesystem is case-insensitive")
			}
			suggestion := caseSuggestion(input)
			if suggestion == "" {
				t.Fatal("expected a case-correction suggestion")
			}
			suggestedInfo, err := os.Stat(suggestion)
			if err != nil {
				t.Fatalf("suggestion %q is not an existing path: %v", suggestion, err)
			}
			actualInfo, err := os.Stat(actualFile)
			if err != nil {
				t.Fatal(err)
			}
			decoyInfo, err := os.Stat(decoyFile)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(suggestedInfo, actualInfo) || os.SameFile(suggestedInfo, decoyInfo) {
				t.Fatalf("suggestion %q does not identify the %d-level parent-relative target", suggestion, levels)
			}
		})
	}
}

func TestCaseSuggestionResolvesRelativeSymlinkBeforeParentComponents(t *testing.T) {
	base := t.TempDir()
	cwd := filepath.Join(base, "levels", "one", "two")
	actualDir := filepath.Join(base, "Downloads")
	decoyDir := filepath.Join(base, "levels", "one", "Downloads")
	for _, dir := range []string{cwd, actualDir, decoyDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	actualFile := filepath.Join(actualDir, "File.txt")
	decoyFile := filepath.Join(decoyDir, "File.txt")
	for _, file := range []string{actualFile, decoyFile} {
		if err := os.WriteFile(file, []byte(file), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("..", filepath.Join(cwd, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	t.Chdir(cwd)
	t.Setenv("PWD", cwd)
	input := strings.Join([]string{"link", "..", "..", "downloads", "file.txt"}, string(filepath.Separator))
	if _, err := os.Stat(input); err == nil {
		t.Skip("filesystem is case-insensitive")
	}
	suggestion := caseSuggestion(input)
	if suggestion == "" {
		t.Fatal("expected a case-correction suggestion")
	}
	suggestedInfo, err := os.Stat(suggestion)
	if err != nil {
		t.Fatalf("suggestion %q is not an existing path: %v", suggestion, err)
	}
	actualInfo, err := os.Stat(actualFile)
	if err != nil {
		t.Fatal(err)
	}
	decoyInfo, err := os.Stat(decoyFile)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(suggestedInfo, actualInfo) || os.SameFile(suggestedInfo, decoyInfo) {
		t.Fatalf("suggestion %q does not identify the path reached through the relative symlink", suggestion)
	}
}

func TestPrepareScanRootRelativePathFromSymlinkedWorkingDirectory(t *testing.T) {
	base := t.TempDir()
	physicalCwd := filepath.Join(base, "physical", "work", "sub")
	logicalDir := filepath.Join(base, "logical")
	logicalCwd := filepath.Join(logicalDir, "cwd")
	for _, dir := range []string{physicalCwd, logicalDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(physicalCwd, logicalCwd); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	actualFile := filepath.Join(base, "physical", "work", "target.txt")
	decoyFile := filepath.Join(logicalDir, "target.txt")
	for _, file := range []string{actualFile, decoyFile} {
		if err := os.WriteFile(file, []byte(file), 0600); err != nil {
			t.Fatal(err)
		}
	}

	t.Chdir(logicalCwd)
	t.Setenv("PWD", logicalCwd)
	input := filepath.Join("..", "target.txt")
	nativeInfo, err := os.Stat(input)
	if err != nil {
		t.Fatal(err)
	}
	root, err := prepareScanRoot(input)
	if err != nil {
		t.Fatalf("valid parent-relative path was rejected: %v", err)
	}
	resolvedInfo, err := os.Stat(root.walkPath)
	if err != nil {
		t.Fatal(err)
	}
	actualInfo, err := os.Stat(actualFile)
	if err != nil {
		t.Fatal(err)
	}
	decoyInfo, err := os.Stat(decoyFile)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(nativeInfo, actualInfo) && !os.SameFile(nativeInfo, decoyInfo) {
		t.Fatalf("native path %q identified neither expected file", input)
	}
	if !os.SameFile(resolvedInfo, nativeInfo) {
		t.Fatalf("resolved parent-relative path to %q instead of native path target %q", root.walkPath, input)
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
	hardlink := filepath.Join(dir, "first-hardlink.txt")
	if err := os.Link(first, hardlink); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	paths := []string{first, dir, alias, hardlink, second}
	caseVariant := filepath.Join(dir, strings.ToUpper(filepath.Base(first)))
	if variantInfo, err := os.Stat(caseVariant); err == nil {
		if firstInfo, err := os.Stat(first); err == nil && os.SameFile(variantInfo, firstInfo) {
			paths = append(paths, caseVariant)
		}
	}

	report, err := scan(context.Background(), p, scanOptions{
		paths:       paths,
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

func TestScanPreflightsBrokenAndCyclicLinks(t *testing.T) {
	for _, linkKind := range []string{"broken", "cyclic"} {
		for _, async := range []bool{false, true} {
			for _, withArchivePassword := range []bool{false, true} {
				name := fmt.Sprintf("%s/async=%t/archive-password=%t", linkKind, async, withArchivePassword)
				t.Run(name, func(t *testing.T) {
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
					writeZip(t, filepath.Join(dir, "valid.zip"), zipEntry{name: "entry.txt", content: []byte("valid"), method: zip.AES256Encryption})
					link := filepath.Join(dir, linkKind+"-link")
					target := filepath.Join(dir, "does-not-exist")
					if linkKind == "cyclic" {
						target = link
					}
					if err := os.Symlink(target, link); err != nil {
						t.Skipf("symlinks unavailable: %v", err)
					}

					opts := scanOptions{path: dir, concurrency: 1, async: async}
					if withArchivePassword {
						opts.archive = testArchiveOptions()
					}
					_, err := scan(context.Background(), p, opts)
					if err == nil {
						t.Fatal("expected preflight to reject the unreadable symbolic link")
					}
					if got := requests.Load(); got != 0 {
						t.Fatalf("sent %d requests before preflight rejected the link", got)
					}
				})
			}
		}
	}
}

func TestScanPreflightsUnreadableFiles(t *testing.T) {
	for _, async := range []bool{false, true} {
		for _, withArchivePassword := range []bool{false, true} {
			name := fmt.Sprintf("async=%t/archive-password=%t", async, withArchivePassword)
			t.Run(name, func(t *testing.T) {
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
				writeZip(t, filepath.Join(dir, "valid.zip"), zipEntry{name: "entry.txt", content: []byte("valid"), method: zip.AES256Encryption})
				unreadable := filepath.Join(dir, "unreadable.txt")
				if err := os.WriteFile(unreadable, []byte("unreadable"), 0000); err != nil {
					t.Fatal(err)
				}
				file, err := os.Open(unreadable)
				if err == nil {
					_ = file.Close()
					t.Skip("the current user can read mode-000 files")
				}

				opts := scanOptions{path: dir, concurrency: 1, async: async}
				if withArchivePassword {
					opts.archive = testArchiveOptions()
				}
				_, err = scan(context.Background(), p, opts)
				if err == nil {
					t.Fatal("expected preflight to reject the unreadable file")
				}
				if got := requests.Load(); got != 0 {
					t.Fatalf("sent %d requests before preflight rejected the file", got)
				}
			})
		}
	}
}

func TestScanResolvesSymlinkBeforeParentComponent(t *testing.T) {
	var body bytes.Buffer
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(&body, r.Body)
		requests.Add(1)
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"abc"}`)
	}))
	defer server.Close()
	p := &profile.Profile{Endpoint: strings.TrimPrefix(server.URL, "http://"), Credentials: "key:secret"}

	base := t.TempDir()
	target := filepath.Join(base, "real", "sub")
	actual := filepath.Join(base, "real", "folder")
	decoy := filepath.Join(base, "folder")
	for _, dir := range []string{target, actual, decoy} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(actual, "file.txt"), []byte("right-content"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(decoy, "file.txt"), []byte("wrong-content"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	input := base + string(filepath.Separator) + "link" + string(filepath.Separator) + ".." + string(filepath.Separator) + "folder"

	resolved, err := resolvePath(input)
	if err != nil {
		t.Fatal(err)
	}
	resolvedInfo, err := os.Stat(resolved)
	if err != nil {
		t.Fatal(err)
	}
	actualRootInfo, err := os.Stat(actual)
	if err != nil {
		t.Fatal(err)
	}
	decoyRootInfo, err := os.Stat(decoy)
	if err != nil {
		t.Fatal(err)
	}
	nativeInfo, err := os.Stat(input)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(nativeInfo, actualRootInfo) && !os.SameFile(nativeInfo, decoyRootInfo) {
		t.Fatalf("native path %q identified neither directory", input)
	}
	expectedRoot := actual
	if os.SameFile(nativeInfo, decoyRootInfo) {
		expectedRoot = decoy
	}
	if !os.SameFile(resolvedInfo, nativeInfo) {
		t.Fatalf("resolved %q to a different directory than native path semantics", input)
	}
	root, err := prepareScanRoot(input)
	if err != nil {
		t.Fatal(err)
	}
	resolvedInfo, err = os.Stat(root.walkPath)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(nativeInfo, resolvedInfo) {
		t.Fatalf("resolved scan root %q does not identify native path %q", root.walkPath, input)
	}
	report, err := scan(context.Background(), p, scanOptions{paths: []string{input}, concurrency: 1, async: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("sent %d requests, want 1", got)
	}
	wantContent, wrongContent := "right-content", "wrong-content"
	if expectedRoot == decoy {
		wantContent, wrongContent = wrongContent, wantContent
	}
	if !bytes.Contains(body.Bytes(), []byte(wantContent)) || bytes.Contains(body.Bytes(), []byte(wrongContent)) {
		t.Fatalf("upload did not follow native path semantics for %q: %q", input, body.String())
	}
	displayRoot := input
	if runtime.GOOS == "windows" {
		displayRoot = filepath.Clean(input)
	}
	wantPath := displayRoot + string(filepath.Separator) + "file.txt"
	if len(report.sent) != 1 || report.sent[0].path != wantPath {
		t.Fatalf("reported paths %+v, want the path identifying the uploaded file %q", report.sent, wantPath)
	}
	reportedInfo, err := os.Stat(report.sent[0].path)
	if err != nil {
		t.Fatal(err)
	}
	uploadedInfo, err := os.Stat(filepath.Join(expectedRoot, "file.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(reportedInfo, uploadedInfo) {
		t.Fatalf("reported path %q identifies a different file than the uploaded file", report.sent[0].path)
	}
	jsonRecord := newFileJSON(&report.sent[0], outcomePending)
	if jsonRecord.Path == nil || *jsonRecord.Path != wantPath {
		t.Fatalf("JSON path is %+v, want %q", jsonRecord.Path, wantPath)
	}
}

func TestScanPreservesDirectFileSymlinkUploadName(t *testing.T) {
	var body bytes.Buffer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(&body, r.Body)
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"abc"}`)
	}))
	defer server.Close()
	p := &profile.Profile{Endpoint: strings.TrimPrefix(server.URL, "http://"), Credentials: "key:secret"}

	dir := t.TempDir()
	target := filepath.Join(dir, "original-name.dat")
	alias := filepath.Join(dir, "requested-name.txt")
	if err := os.WriteFile(target, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := scan(context.Background(), p, scanOptions{path: alias, concurrency: 1, async: true}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(body.Bytes(), []byte(`filename="requested-name.txt"`)) {
		t.Fatalf("multipart upload did not preserve the requested symlink name: %q", body.String())
	}
}

func TestScanIgnoresUnreadableHiddenInput(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses a Linux procfs file")
	}
	target := "/proc/1/mem"
	if _, err := os.Stat(target); err != nil {
		t.Skipf("procfs unreadable-file fixture unavailable: %v", err)
	}
	file, err := os.Open(target)
	if err == nil {
		var probe [1]byte
		_, readErr := file.Read(probe[:])
		_ = file.Close()
		if readErr == nil || errors.Is(readErr, io.EOF) {
			t.Skip("the current user can read /proc/1/mem")
		}
	}

	dir := t.TempDir()
	hidden := filepath.Join(dir, ".hidden")
	if err := os.Symlink(target, hidden); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	report, err := scan(context.Background(), &profile.Profile{Endpoint: "localhost:1", Credentials: "key:secret"}, scanOptions{
		path:         hidden,
		concurrency:  1,
		async:        true,
		ignoreHidden: true,
		everyFile:    true,
	})
	if err != nil {
		t.Fatalf("ignored hidden file blocked the scan: %v", err)
	}
	if len(report.notScanned) != 1 || report.notScanned[0].path != hidden {
		t.Fatalf("hidden file result was not preserved: %+v", report.notScanned)
	}
}

func TestScanPreservesLegacySingleDirectoryJSONPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"abc"}`)
	}))
	defer server.Close()
	p := &profile.Profile{Endpoint: strings.TrimPrefix(server.URL, "http://"), Credentials: "key:secret"}

	base := t.TempDir()
	dir := filepath.Join(base, "uploads")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	input := base + string(filepath.Separator) + "." + string(filepath.Separator) + "uploads"

	report, err := scan(context.Background(), p, scanOptions{paths: []string{input}, concurrency: 1, async: true})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(input, "file.txt")
	if len(report.sent) != 1 || report.sent[0].path != want {
		t.Fatalf("reported paths %+v, want legacy path %q", report.sent, want)
	}
}

func TestScanArchiveLabelIdentifiesUploadedArchive(t *testing.T) {
	var body bytes.Buffer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(&body, r.Body)
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"abc"}`)
	}))
	defer server.Close()
	p := &profile.Profile{Endpoint: strings.TrimPrefix(server.URL, "http://"), Credentials: "key:secret"}

	base := t.TempDir()
	actual := filepath.Join(base, "real", "folder")
	decoy := filepath.Join(base, "folder")
	if err := os.MkdirAll(filepath.Join(base, "real", "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(actual, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(decoy, 0700); err != nil {
		t.Fatal(err)
	}
	actualArchive := filepath.Join(actual, "sample.zip")
	decoyArchive := filepath.Join(decoy, "sample.zip")
	writeZip(t, actualArchive, zipEntry{name: "entry.txt", content: []byte("actual-archive"), method: zip.AES256Encryption})
	writeZip(t, decoyArchive, zipEntry{name: "entry.txt", content: []byte("decoy-archive"), method: zip.AES256Encryption})
	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(base, "real", "sub"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	input := base + string(filepath.Separator) + "link" + string(filepath.Separator) + ".." + string(filepath.Separator) + "folder"
	nativeArchivePath := input + string(filepath.Separator) + "sample.zip"
	nativeArchiveInfo, err := os.Stat(nativeArchivePath)
	if err != nil {
		t.Fatal(err)
	}
	actualArchiveInfo, err := os.Stat(actualArchive)
	if err != nil {
		t.Fatal(err)
	}
	decoyArchiveInfo, err := os.Stat(decoyArchive)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(nativeArchiveInfo, actualArchiveInfo) && !os.SameFile(nativeArchiveInfo, decoyArchiveInfo) {
		t.Fatalf("native archive path %q identified neither archive", nativeArchivePath)
	}
	expectedArchiveInfo := actualArchiveInfo
	wantEntryContent, wrongEntryContent := "actual-archive", "decoy-archive"
	if os.SameFile(nativeArchiveInfo, decoyArchiveInfo) {
		expectedArchiveInfo = decoyArchiveInfo
		wantEntryContent, wrongEntryContent = wrongEntryContent, wantEntryContent
	}

	report, err := scan(context.Background(), p, scanOptions{
		paths:       []string{input},
		concurrency: 1,
		async:       true,
		archive:     testArchiveOptions(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(body.Bytes(), []byte(wantEntryContent)) || bytes.Contains(body.Bytes(), []byte(wrongEntryContent)) {
		t.Fatalf("archive upload did not follow native path semantics: %q", body.String())
	}
	displayRoot := input
	if runtime.GOOS == "windows" {
		displayRoot = filepath.Clean(input)
	}
	wantPath := displayRoot + string(filepath.Separator) + "sample.zip!entry.txt"
	if len(report.sent) != 1 || report.sent[0].path != wantPath {
		t.Fatalf("archive result paths %+v, want %q", report.sent, wantPath)
	}
	reportedInfo, err := os.Stat(report.sent[0].path[:strings.Index(report.sent[0].path, "!")])
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(reportedInfo, nativeArchiveInfo) || !os.SameFile(reportedInfo, expectedArchiveInfo) {
		t.Fatalf("archive label %q does not identify the archive selected by native path semantics", report.sent[0].path)
	}
}

func TestScanIgnoreHiddenUsesDirectoryAlias(t *testing.T) {
	var body bytes.Buffer
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(&body, r.Body)
		requests.Add(1)
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"abc"}`)
	}))
	defer server.Close()
	p := &profile.Profile{Endpoint: strings.TrimPrefix(server.URL, "http://"), Credentials: "key:secret"}

	base := t.TempDir()
	visibleTarget := filepath.Join(base, "visible-target")
	hiddenTarget := filepath.Join(base, ".hidden-target")
	for _, dir := range []string{visibleTarget, hiddenTarget} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(visibleTarget, "file.txt"), []byte("hidden-alias"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hiddenTarget, "file.txt"), []byte("visible-alias"), 0600); err != nil {
		t.Fatal(err)
	}
	hiddenAlias := filepath.Join(base, ".hidden-alias")
	visibleAlias := filepath.Join(base, "visible-alias")
	if err := os.Symlink(visibleTarget, hiddenAlias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(hiddenTarget, visibleAlias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	report, err := scan(context.Background(), p, scanOptions{
		paths:        []string{hiddenAlias},
		concurrency:  1,
		async:        true,
		ignoreHidden: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 0 || len(report.sent) != 0 {
		t.Fatalf("hidden directory alias was scanned: requests=%d results=%+v", requests.Load(), report.sent)
	}

	body.Reset()
	report, err = scan(context.Background(), p, scanOptions{
		paths:        []string{visibleAlias},
		concurrency:  1,
		async:        true,
		ignoreHidden: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 || len(report.sent) != 1 {
		t.Fatalf("visible directory alias was skipped: requests=%d results=%+v", requests.Load(), report.sent)
	}
	if !bytes.Contains(body.Bytes(), []byte("visible-alias")) || bytes.Contains(body.Bytes(), []byte("hidden-alias")) {
		t.Fatalf("scanned the wrong alias target: %q", body.String())
	}
	wantPath := filepath.Join(visibleAlias, "file.txt")
	if report.sent[0].path != wantPath {
		t.Fatalf("reported path %q, want alias path %q", report.sent[0].path, wantPath)
	}
}

func TestScanIgnoreHiddenDoesNotHideDotPathAliases(t *testing.T) {
	base := t.TempDir()
	working := filepath.Join(base, "working")
	if err := os.Mkdir(working, 0700); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(working, "inside.txt")
	parent := filepath.Join(base, "parent.txt")
	if err := os.WriteFile(inside, []byte("inside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(parent, []byte("parent"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(working)

	var body bytes.Buffer
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(&body, r.Body)
		requests.Add(1)
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"abc"}`)
	}))
	defer server.Close()
	p := &profile.Profile{Endpoint: strings.TrimPrefix(server.URL, "http://"), Credentials: "key:secret"}

	report, err := scan(context.Background(), p, scanOptions{path: ".", concurrency: 1, async: true, ignoreHidden: true})
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 || len(report.sent) != 1 || !bytes.Contains(body.Bytes(), []byte("inside")) {
		t.Fatalf("input . was ignored: requests=%d results=%+v body=%q", requests.Load(), report.sent, body.String())
	}

	requests.Store(0)
	body.Reset()
	report, err = scan(context.Background(), p, scanOptions{path: "..", concurrency: 1, async: true, ignoreHidden: true})
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 || len(report.sent) != 2 {
		t.Fatalf("input .. was ignored: requests=%d results=%+v", requests.Load(), report.sent)
	}
	if !bytes.Contains(body.Bytes(), []byte("inside")) || !bytes.Contains(body.Bytes(), []byte("parent")) {
		t.Fatalf("input .. did not scan the parent contents: %q", body.String())
	}
}

func TestScanDeduplicatesOverlappingSkippedInputs(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.txt")
	hidden := filepath.Join(dir, ".hidden")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hidden, []byte("hidden content"), 0600); err != nil {
		t.Fatal(err)
	}

	report, err := scan(context.Background(), &profile.Profile{Endpoint: "localhost:1", Credentials: "key:secret"}, scanOptions{
		paths:        []string{empty, dir, empty, hidden, hidden},
		concurrency:  1,
		async:        true,
		ignoreHidden: true,
		everyFile:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.notScanned) != 2 {
		t.Fatalf("got %d skipped records, want one empty and one hidden file: %+v", len(report.notScanned), report.notScanned)
	}
	var sawEmpty, sawHidden bool
	for _, skipped := range report.notScanned {
		switch skipped.path {
		case empty:
			sawEmpty = skipped.contentLength == 0
		case hidden:
			sawHidden = skipped.contentLength == uint64(len("hidden content"))
		}
	}
	if !sawEmpty || !sawHidden {
		t.Fatalf("empty or hidden file size was incorrect: %+v", report.notScanned)
	}
	if report.emptyFiles != 1 {
		t.Fatalf("counted %d empty files, want one", report.emptyFiles)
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
