package file

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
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
	feed := newFeeder(archive, concurrency, stream)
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

func testArchiveOptions() archiveOptions {
	return archiveOptions{password: testArchivePassword, maxEntrySize: defaultMaxEntrySize}
}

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

// TestArchiveHoldsAtMostConcurrencyEntries checks the slots: with N of them and
// uploads held back, the feeder must stop after N entries instead of reading on.
func TestArchiveHoldsAtMostConcurrencyEntries(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	var entries []zipEntry
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		entries = append(entries, zipEntry{name: n + ".txt", content: []byte("entry " + n), method: zip.AES256Encryption})
	}
	writeZip(t, archive, entries...)

	const concurrency = 2
	stream := make(chan workItem, 10) // roomy, so only the slots can hold the feeder back
	feed := newFeeder(testArchiveOptions(), concurrency, stream)
	done := make(chan struct{})
	go func() {
		defer close(done)
		feed.expand(archive, 0)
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

	// releasing one slot lets exactly the next entry through
	first.finish()
	select {
	case <-stream:
	case <-time.After(5 * time.Second):
		t.Fatal("releasing a slot did not let the next entry through")
	}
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

func TestDisplayNameDropsControlCharacters(t *testing.T) {
	if got := displayName("a\x1b[31mred\nb.txt"); got != "a?[31mred?b.txt" {
		t.Fatalf("unexpected display name %q", got)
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
	newCmd := func(args ...string) *cobra.Command {
		var password string
		size := int64(defaultMaxEntrySize)
		cmd := &cobra.Command{Use: "x", RunE: func(*cobra.Command, []string) error { return nil }}
		addArchiveFlags(cmd, &password, &size)
		if err := cmd.ParseFlags(args); err != nil {
			t.Fatal(err)
		}
		return cmd
	}
	archive := func(cmd *cobra.Command) (archiveOptions, error) {
		pw, _ := cmd.Flags().GetString("archive-password")
		size, _ := cmd.Flags().GetInt64("max-entry-size")
		return archiveFlags(cmd, pw, size)
	}

	if got, err := archive(newCmd()); err != nil || got.enabled() {
		t.Fatalf("no flags should leave archives alone, got %+v, %v", got, err)
	}
	if got, err := archive(newCmd("--archive-password", "infected")); err != nil || got.maxEntrySize != defaultMaxEntrySize || !got.enabled() {
		t.Fatalf("expected the default max entry size, got %+v, %v", got, err)
	}
	if _, err := archive(newCmd("--max-entry-size", "10")); err == nil {
		t.Fatal("--max-entry-size without a password should be rejected")
	}
	if _, err := archive(newCmd("--archive-password", "infected", "--max-entry-size", "0")); err == nil {
		t.Fatal("a zero --max-entry-size should be rejected")
	}
}

// TestArchiveLyingHeaderIsBounded patches the compressed size of a ZipCrypto
// entry to a huge value; the entry must fail without being allocated.
func TestArchiveLyingHeaderIsBounded(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	writeZip(t, archive, zipEntry{name: "x.txt", content: []byte("harmless"), method: zip.StandardEncryption})

	raw, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	// the compressed size sits at offset 18 of the local header and 20 of the central one
	for _, off := range []int{18, bytes.Index(raw, []byte("PK\x01\x02")) + 20} {
		raw[off], raw[off+1], raw[off+2], raw[off+3] = 0, 0, 0, 0x40 // 1 GiB
	}
	if err := os.WriteFile(archive, raw, 0600); err != nil {
		t.Fatal(err)
	}

	results := runWalk(t, dir, testArchiveOptions(), 1, false)
	if len(results) != 1 || results[0].err == nil {
		t.Fatalf("expected the lying entry to fail, got %+v", results)
	}
}
