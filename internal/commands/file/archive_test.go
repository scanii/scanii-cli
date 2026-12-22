package file

import (
	stdzip "archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
	"github.com/yeka/zip"
)

const testArchivePassword = "infected"

// zipEntry is one file of a test archive.
type zipEntry struct {
	name    string
	content []byte
	// method encrypts the entry with the test password; zero leaves it in the clear
	method zip.EncryptionMethod
}

// writeZip builds an archive with the library's own writer, from harmless text.
func writeZip(t *testing.T, path string, entries ...zipEntry) {
	t.Helper()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		var err error
		var w interface{ Write([]byte) (int, error) }
		switch {
		case strings.HasSuffix(e.name, "/"):
			w, err = zw.Create(e.name)
		case e.method != 0:
			w, err = zw.Encrypt(e.name, testArchivePassword, e.method)
		default:
			w, err = zw.Create(e.name)
		}
		if err != nil {
			t.Fatalf("failed to add %s: %s", e.name, err)
		}
		if _, err = w.Write(e.content); err != nil {
			t.Fatalf("failed to write %s: %s", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("failed to close archive: %s", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatalf("failed to write archive: %s", err)
	}
}

// runWalk does what process does with a directory, minus the profile and the
// terminal: walk, feed, upload to the mock server.
func runWalk(t *testing.T, root string, archive archiveOptions, concurrency int, async bool) []resultRecord {
	t.Helper()

	svc, err := newService(ts.Profile, concurrency)
	if err != nil {
		t.Fatalf("failed to create service: %s", err)
	}

	stream := make(chan workItem)
	feed := newFeeder(context.Background(), archive, stream)
	go func() {
		defer close(stream)
		if _, err := fsWalker(root, false, func(p string, fi os.FileInfo) { feed.feed(p, fi.Size()) }); err != nil {
			t.Errorf("walk failed: %s", err)
		}
	}()

	var results []resultRecord
	var mu sync.Mutex
	err = svc.process(context.Background(), stream, processOptions{
		maxConcurrency: concurrency,
		async:          async,
		metadata:       map[string]string{"m1": "v1"},
	}, func(r resultRecord) {
		mu.Lock()
		results = append(results, r)
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("process failed: %s", err)
	}
	slices.SortFunc(results, func(a, b resultRecord) int { return strings.Compare(a.path, b.path) })
	return results
}

func testArchiveOptions() archiveOptions { return defaultArchiveOptions(testArchivePassword) }

func TestArchiveEntriesAreSubmitted(t *testing.T) {
	for name, method := range map[string]zip.EncryptionMethod{
		"AES256":    zip.AES256Encryption,
		"AES128":    zip.AES128Encryption,
		"ZipCrypto": zip.StandardEncryption,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "a.zip")
			writeZip(t, archive,
				zipEntry{name: "x.txt", content: []byte("first harmless line"), method: method},
				zipEntry{name: "sub/", content: nil},
				zipEntry{name: "sub/y.txt", content: []byte("second harmless line"), method: method},
				zipEntry{name: "plain.txt", content: []byte("not encrypted at all")},
			)

			for _, async := range []bool{false, true} {
				results := runWalk(t, dir, testArchiveOptions(), 2, async)

				want := []string{archive + "!plain.txt", archive + "!sub/y.txt", archive + "!x.txt"}
				var got []string
				for _, r := range results {
					got = append(got, r.path)
					if r.err != nil {
						t.Fatalf("%s: expected no error, got %s", r.path, r.err)
					}
					if r.id == "" {
						t.Fatalf("%s: expected an id", r.path)
					}
				}
				if !slices.Equal(got, want) {
					t.Fatalf("expected results %v, got %v", want, got)
				}

				if async {
					continue
				}
				for _, r := range results {
					entry := strings.TrimPrefix(r.path, archive+"!")
					if r.metadata["archive"] != "a.zip" || r.metadata["entry"] != entry {
						t.Fatalf("%s: unexpected archive/entry metadata %v", r.path, r.metadata)
					}
					if r.metadata["m1"] != "v1" {
						t.Fatalf("%s: --metadata was lost: %v", r.path, r.metadata)
					}
				}
			}
		})
	}
}

func TestArchiveWrongPasswordIsOneFailure(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	writeZip(t, archive,
		zipEntry{name: "x.txt", content: []byte("one"), method: zip.AES256Encryption},
		zipEntry{name: "y.txt", content: []byte("two"), method: zip.AES256Encryption},
	)

	opts := testArchiveOptions()
	opts.password = "not-the-password"
	results := runWalk(t, dir, opts, 2, false)

	if len(results) != 1 {
		t.Fatalf("expected a single failure for the archive, got %d results: %+v", len(results), results)
	}
	if results[0].path != archive || results[0].err == nil {
		t.Fatalf("expected the archive to fail, got %+v", results[0])
	}
}

func TestArchiveCorruptIsOneFailure(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	// a local header and then nothing a reader can make sense of
	if err := os.WriteFile(archive, append([]byte("PK\x03\x04"), bytes.Repeat([]byte{0xff}, 64)...), 0600); err != nil {
		t.Fatal(err)
	}

	results := runWalk(t, dir, testArchiveOptions(), 2, false)
	if len(results) != 1 || results[0].path != archive || results[0].err == nil {
		t.Fatalf("expected the corrupt archive to fail once, got %+v", results)
	}
}

func TestArchiveEntryOverMaxSizeFails(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	writeZip(t, archive,
		zipEntry{name: "fits.txt", content: bytes.Repeat([]byte("a"), 64), method: zip.AES256Encryption},
		zipEntry{name: "exceeds.txt", content: bytes.Repeat([]byte("a"), 65), method: zip.AES256Encryption},
		// 4 MiB of one byte deflates to a few KiB, so the header and the archive both look harmless
		zipEntry{name: "inflates.txt", content: bytes.Repeat([]byte("z"), 4<<20), method: zip.StandardEncryption},
	)

	opts := testArchiveOptions()
	opts.maxEntrySize = 64
	results := runWalk(t, dir, opts, 2, false)

	byPath := map[string]resultRecord{}
	for _, r := range results {
		byPath[r.path] = r
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %+v", results)
	}
	if r := byPath[archive+"!fits.txt"]; r.err != nil {
		t.Fatalf("an entry of exactly the limit should upload, got %s", r.err)
	}
	for _, name := range []string{"exceeds.txt", "inflates.txt"} {
		r := byPath[archive+"!"+name]
		if r.err == nil || !strings.Contains(r.err.Error(), "--max-entry-size") {
			t.Fatalf("%s: expected a max size failure, got %v", name, r.err)
		}
		if r.id != "" {
			t.Fatalf("%s: an oversized entry must not be submitted", name)
		}
	}
}

func TestArchiveWithNothingToScanFails(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	writeZip(t, archive, zipEntry{name: "only-a-dir/"})

	results := runWalk(t, dir, testArchiveOptions(), 1, false)
	if len(results) != 1 || results[0].path != archive || results[0].err == nil {
		t.Fatalf("expected a failure for the empty archive, got %+v", results)
	}
}

func TestArchiveLeavesOtherFilesAlone(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	writeZip(t, archive, zipEntry{name: "x.txt", content: []byte("inside"), method: zip.AES256Encryption})
	plain := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(plain, []byte("just text"), 0600); err != nil {
		t.Fatal(err)
	}
	// starts like a ZIP end record, not a local header, so it is no archive
	other := filepath.Join(dir, "PK.bin")
	if err := os.WriteFile(other, []byte("PK\x05\x06 not an archive"), 0600); err != nil {
		t.Fatal(err)
	}

	results := runWalk(t, dir, testArchiveOptions(), 2, false)

	var got []string
	for _, r := range results {
		got = append(got, r.path)
		if r.err != nil {
			t.Fatalf("%s: expected no error, got %s", r.path, r.err)
		}
	}
	want := []string{other, plain, archive + "!x.txt"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for _, r := range results {
		if r.path == plain && len(r.metadata) != 1 {
			t.Fatalf("a plain file must not gain archive metadata, got %v", r.metadata)
		}
	}
}

func TestArchiveWithoutPasswordIsAPlainFile(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	writeZip(t, archive, zipEntry{name: "x.txt", content: []byte("inside"), method: zip.AES256Encryption})

	results := runWalk(t, dir, archiveOptions{}, 2, false)
	if len(results) != 1 || results[0].path != archive || results[0].err != nil {
		t.Fatalf("expected the zip uploaded as one plain file, got %+v", results)
	}
	if _, ok := results[0].metadata["archive"]; ok {
		t.Fatalf("a plain file must not carry archive metadata, got %v", results[0].metadata)
	}
}

// TestArchiveMemoryBudgetHoldsTheFeederBack checks the budget: with room for
// two entries and uploads held back, the feeder must stop after two entries
// instead of reading on, and a release lets exactly the next one through.
func TestArchiveMemoryBudgetHoldsTheFeederBack(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	var entries []zipEntry
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		entries = append(entries, zipEntry{name: n + ".txt", content: []byte("entry " + n), method: zip.AES256Encryption})
	}
	writeZip(t, archive, entries...)

	opts := testArchiveOptions()
	opts.memory = 2 * (7 + entryMemOverhead) // an entry weighs its bytes plus the overhead
	stream := make(chan workItem, 10)        // roomy, so only the budget can hold the feeder back
	ctx, cancel := context.WithCancel(t.Context())
	feed := newFeeder(ctx, opts, stream)
	done := make(chan struct{})
	go func() {
		defer close(done)
		feed.expand(archive, 0)
	}()
	// the feeder must let go of the archive before TempDir's cleanup removes it,
	// which Windows refuses while the file is open
	defer func() {
		cancel()
		for {
			select {
			case it := <-stream:
				it.finish()
			case <-done:
				return
			}
		}
	}()

	first := <-stream
	<-stream
	select {
	case it := <-stream:
		t.Fatalf("a third entry (%s) was read while two were still in flight", it.name)
	case <-done:
		t.Fatal("the feeder finished while entries were still in flight")
	case <-time.After(200 * time.Millisecond):
	}

	first.finish()
	select {
	case <-stream:
	case <-time.After(5 * time.Second):
		t.Fatal("releasing an entry did not let the next one through")
	}
}

func TestArchiveEntryBiggerThanTheBudgetStillWorks(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	content := make([]byte, 10<<10)
	for i := range content {
		content[i] = byte(i*7 + i/251)
	}
	writeZip(t, archive, zipEntry{name: "big.bin", content: content, method: zip.AES256Encryption})

	opts := testArchiveOptions()
	opts.memory = entryMemOverhead + 100
	results := runWalk(t, dir, opts, 1, false)
	if len(results) != 1 || results[0].err != nil || results[0].contentLength != uint64(len(content)) {
		t.Fatalf("expected the entry to upload alone, got %+v", results)
	}
}

// TestServiceReleasesItemsOnUploadError guards the budget against leaking: an
// item that fails must still give its memory back.
func TestServiceReleasesItemsOnUploadError(t *testing.T) {
	for _, async := range []bool{false, true} {
		svc := newTestServiceWithBadCredentials(t)
		released := 0
		var mu sync.Mutex
		release := func() { mu.Lock(); released++; mu.Unlock() }

		stream := make(chan workItem, 3)
		stream <- workItem{name: "a.zip!x.txt", data: []byte("rejected by the api"), filename: "x.txt", release: release}
		stream <- workItem{name: "gone", path: "testdata/does_not_exist.txt", release: release}
		stream <- workItem{name: "a.zip", err: errors.New("could not open archive"), release: release}
		close(stream)

		var failed int
		err := svc.process(context.Background(), stream, processOptions{maxConcurrency: 1, async: async}, func(r resultRecord) {
			mu.Lock()
			defer mu.Unlock()
			if r.err != nil {
				failed++
			}
		})
		if err != nil {
			t.Fatalf("process failed: %s", err)
		}
		if released != 3 || failed != 3 {
			t.Fatalf("async=%v: expected 3 failures and 3 releases, got %d and %d", async, failed, released)
		}
	}
}

func TestArchiveStopsWhenCancelled(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	writeZip(t, archive,
		zipEntry{name: "1.txt", content: []byte("one"), method: zip.AES256Encryption},
		zipEntry{name: "2.txt", content: []byte("two"), method: zip.AES256Encryption},
	)

	ctx, cancel := context.WithCancel(context.Background())
	stream := make(chan workItem) // nobody reads it
	feed := newFeeder(ctx, testArchiveOptions(), stream)
	done := make(chan struct{})
	go func() {
		defer close(done)
		feed.expand(archive, 0)
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the feeder kept going after the run was cancelled")
	}
}

func TestArchiveLimits(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	writeZip(t, archive,
		zipEntry{name: "1.txt", content: []byte("0123456789"), method: zip.AES256Encryption},
		zipEntry{name: "2.txt", content: []byte("0123456789"), method: zip.AES256Encryption},
		zipEntry{name: "3.txt", content: []byte("0123456789"), method: zip.AES256Encryption},
	)

	t.Run("entries", func(t *testing.T) {
		opts := testArchiveOptions()
		opts.maxEntries = 2
		results := runWalk(t, dir, opts, 2, false)
		if len(results) != 1 || results[0].path != archive || results[0].err == nil || !strings.Contains(results[0].err.Error(), "--max-archive-entries") {
			t.Fatalf("expected one failure for the archive, got %+v", results)
		}
	})

	t.Run("size", func(t *testing.T) {
		opts := testArchiveOptions()
		opts.maxArchiveSize = 20
		results := runWalk(t, dir, opts, 2, false)
		if len(results) != 3 {
			t.Fatalf("expected two entries and one failure for the archive, got %+v", results)
		}
		if r := results[0]; r.path != archive || r.err == nil || !strings.Contains(r.err.Error(), "--max-archive-size") {
			t.Fatalf("expected the archive to fail, got %+v", r)
		}
		for _, r := range results[1:] {
			if r.err != nil {
				t.Fatalf("%s: expected the entries before the limit to upload, got %s", r.path, r.err)
			}
		}
	})
}

// TestArchiveMalformedHeadersDoNotCrash covers what the library panics on: a
// WinZip AES extra field that stops short.
func TestArchiveMalformedHeadersDoNotCrash(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")

	var buf bytes.Buffer
	zw := stdzip.NewWriter(&buf)
	w, err := zw.CreateHeader(&stdzip.FileHeader{Name: "x", Method: stdzip.Store, Extra: []byte{0x01, 0x99, 0x00, 0x00}})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("hi"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	results := runWalk(t, dir, testArchiveOptions(), 2, false)
	if len(results) != 1 || results[0].path != archive || results[0].err == nil {
		t.Fatalf("expected one failure for the malformed archive, got %+v", results)
	}
}

func TestGuardTurnsPanicsIntoErrors(t *testing.T) {
	if err := guard(func() error { var s []int; _ = s[3]; return nil }); err == nil {
		t.Fatal("expected the panic to become an error")
	}
}

func TestArchiveCorruptAESEntryIsOneEntryFailure(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	writeZip(t, archive,
		zipEntry{name: "x.txt", content: []byte("one"), method: zip.AES256Encryption},
		zipEntry{name: "y.txt", content: []byte("two"), method: zip.AES256Encryption},
	)
	raw, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	// local header, name, the AES extra field, salt and password verifier, then the data
	raw[30+len("x.txt")+11+16+2] ^= 0xff
	if err := os.WriteFile(archive, raw, 0600); err != nil {
		t.Fatal(err)
	}

	results := runWalk(t, dir, testArchiveOptions(), 2, false)
	if len(results) != 2 || results[0].path != archive+"!x.txt" || results[0].err == nil || results[1].err != nil {
		t.Fatalf("expected x.txt to fail and y.txt to upload, got %+v", results)
	}
}

// TestArchiveZipCryptoWrongPassword pins what a wrong password does to
// ZipCrypto: the library does not check the password, so there is no single
// failure for the archive, and every entry fails on its own while decoding.
func TestArchiveZipCryptoWrongPassword(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	writeZip(t, archive,
		zipEntry{name: "x.txt", content: bytes.Repeat([]byte("one "), 50), method: zip.StandardEncryption},
		zipEntry{name: "y.txt", content: bytes.Repeat([]byte("two "), 50), method: zip.StandardEncryption},
		zipEntry{name: "z.txt", content: bytes.Repeat([]byte("three "), 50), method: zip.StandardEncryption},
	)

	opts := testArchiveOptions()
	opts.password = "not-the-password"
	results := runWalk(t, dir, opts, 2, false)
	if len(results) != 3 {
		t.Fatalf("expected a failure per entry, got %+v", results)
	}
	for _, r := range results {
		if r.err == nil || r.id != "" || !strings.HasPrefix(r.path, archive+"!") {
			t.Fatalf("expected %s to fail without being submitted, got %+v", r.path, r)
		}
	}
}

func TestArchiveNonRegularEntriesWithDataAreScanned(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	link := &zip.FileHeader{Name: "link", Method: zip.Store}
	link.SetMode(os.ModeSymlink | 0777)
	w, err := zw.CreateHeader(link)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("target"))
	dirWithData, err := zw.Create("folder/")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = dirWithData.Write([]byte("bytes in a directory"))
	if _, err := zw.Create("empty-folder/"); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	results := runWalk(t, dir, testArchiveOptions(), 2, false)
	var got []string
	for _, r := range results {
		got = append(got, strings.TrimPrefix(r.path, archive+"!"))
	}
	if !slices.Equal(got, []string{"folder/", "link"}) {
		t.Fatalf("expected the link and the directory with data to be scanned, got %v (%+v)", got, results)
	}
}

// patchCompressedSize sets the compressed size the first local header and the
// first central header of an archive declare.
func patchCompressedSize(raw []byte, size uint32) {
	for _, off := range []int{18, bytes.Index(raw, []byte("PK\x01\x02")) + 20} {
		binary.LittleEndian.PutUint32(raw[off:], size)
	}
}

// TestArchiveLyingHeaderIsBounded gives a ZipCrypto entry a header that
// declares a huge compressed size, which the library would allocate before any
// limit applied. It must fail as too large, both when the size exceeds the
// archive and when it only exceeds the entry limit.
func TestArchiveLyingHeaderIsBounded(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	writeZip(t, archive, zipEntry{name: "x.txt", content: []byte("harmless"), method: zip.StandardEncryption})

	raw, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	patchCompressedSize(raw, 1<<30)

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	opts := testArchiveOptions()

	t.Run("larger than the archive", func(t *testing.T) {
		if _, _, err := readEntry(zr.File[0], opts, int64(len(raw)), 0); !errors.Is(err, errEntryTooLarge) {
			t.Fatalf("expected errEntryTooLarge, got %v", err)
		}
	})

	t.Run("larger than the entry limit", func(t *testing.T) {
		// the archive is claimed to be huge, so only the entry limit can object
		opts.maxEntrySize = 64
		if _, _, err := readEntry(zr.File[0], opts, 1<<40, 0); !errors.Is(err, errEntryTooLarge) {
			t.Fatalf("expected errEntryTooLarge, got %v", err)
		}
	})

	t.Run("through the feeder", func(t *testing.T) {
		if err := os.WriteFile(archive, raw, 0600); err != nil {
			t.Fatal(err)
		}
		results := runWalk(t, dir, testArchiveOptions(), 1, false)
		if len(results) != 1 || !errors.Is(results[0].err, errEntryTooLarge) {
			t.Fatalf("expected the lying entry to fail as too large, got %+v", results)
		}
	})
}

func TestEntryFilename(t *testing.T) {
	for in, want := range map[string]string{
		"x.txt":         "x.txt",
		"a/b/x.txt":     "x.txt",
		`a\b\x.txt`:     "x.txt",
		"../../etc/pwd": "pwd",
		"/":             "entry",
	} {
		if got := entryFilename(in); got != want {
			t.Errorf("entryFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEntryNamesDropControlCharacters(t *testing.T) {
	if got := terminal.Clean("a\x1b[31mred\nb.txt"); got != "a?[31mred?b.txt" {
		t.Fatalf("unexpected display name %q", got)
	}
	// a right-to-left override makes "exe.txt" read as "txt.exe"
	if got := terminal.Clean("evil\u202etxt.exe"); got != "evil?txt.exe" {
		t.Fatalf("unexpected display name %q", got)
	}
	if got := entryFilename("dir/evil\u202etxt.exe"); got != "evil?txt.exe" {
		t.Fatalf("unexpected filename %q", got)
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("héllo", 2); got != "h" {
		t.Fatalf("expected a cut before the split character, got %q", got)
	}
	if got := truncate("short", 10); got != "short" {
		t.Fatalf("unexpected %q", got)
	}
}

func TestHasZipMagic(t *testing.T) {
	dir := t.TempDir()
	for content, want := range map[string]bool{"PK\x03\x04rest": true, "PK\x03": false, "": false, "plain text": false} {
		p := filepath.Join(dir, "f")
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := hasZipMagic(p)
		if err != nil || got != want {
			t.Errorf("hasZipMagic(%q) = %v, %v; want %v", content, got, err, want)
		}
	}
}

func TestArchiveFlags(t *testing.T) {
	parse := func(args ...string) (archiveOptions, error) {
		flags := newArchiveFlags()
		cmd := &cobra.Command{Use: "x", RunE: func(*cobra.Command, []string) error { return nil }}
		flags.register(cmd)
		if err := cmd.ParseFlags(args); err != nil {
			t.Fatal(err)
		}
		return flags.options(cmd)
	}

	if got, err := parse(); err != nil || got.enabled() {
		t.Fatalf("no flags should leave archives alone, got %+v, %v", got, err)
	}
	got, err := parse("--archive-password", "infected")
	if err != nil || !got.enabled() || got != defaultArchiveOptions("infected") {
		t.Fatalf("expected the defaults, got %+v, %v", got, err)
	}
	if got.maxEntrySize != 128<<20 || got.memory != 1<<30 || got.maxEntries != 10000 || got.maxArchiveSize != 4<<30 {
		t.Fatalf("unexpected defaults %+v", got)
	}
	for _, name := range []string{"max-entry-size", "max-archive-entries", "max-archive-size", "archive-memory"} {
		if _, err := parse("--"+name, "10"); err == nil {
			t.Fatalf("--%s without a password should be rejected", name)
		}
		if _, err := parse("--archive-password", "infected", "--"+name, "0"); err == nil {
			t.Fatalf("a zero --%s should be rejected", name)
		}
	}
}

// Entries that were not read when the credits ran out are not counted one by
// one: their archive stands for them.
func TestArchiveStopsWhenOutOfCredits(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if requests.Add(1) > 2 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"Please accept our apologies but this account is out of credits"}`))
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"abc"}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	entries := make([]zipEntry, 0, 50)
	for i := range 50 {
		entries = append(entries, zipEntry{name: fmt.Sprintf("e%02d.txt", i), content: []byte("hello"), method: zip.AES256Encryption})
	}
	writeZip(t, filepath.Join(dir, "a.zip"), entries...)
	writeZip(t, filepath.Join(dir, "b.zip"), entries...)

	p := &profile.Profile{Endpoint: strings.TrimPrefix(srv.URL, "http://"), Credentials: "key:secret"}
	report, err := scan(t.Context(), p, scanOptions{path: dir, concurrency: 1, async: true, archive: testArchiveOptions()})
	if err != nil {
		t.Fatal(err)
	}
	if !report.outOfCredits || len(report.sent) != 2 || len(report.failed) != 0 {
		t.Errorf("got out of credits %v, %d sent, %d failed", report.outOfCredits, len(report.sent), len(report.failed))
	}
	// the refused entry, at most two read ahead of it, and b.zip
	if report.notSent < 2 || report.notSent > 4 {
		t.Errorf("got %d not sent, want 2 to 4", report.notSent)
	}
	if got := requests.Load(); got != 3 {
		t.Errorf("sent %d requests, want 3", got)
	}
}
