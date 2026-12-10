package file

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/yeka/zip"
)

// defaultMaxEntrySize bounds how much of one archive entry is held in memory.
const defaultMaxEntrySize = 256 << 20

// zipMagic is the signature of a ZIP local file header. An archive that starts
// with anything else, including an empty one, is uploaded as the plain file it is.
var zipMagic = []byte("PK\x03\x04")

// archiveOptions configures the expansion of encrypted ZIP archives. The zero
// value leaves every file alone.
type archiveOptions struct {
	// password opens the archives met on the walk. Empty disables expansion.
	password string
	// maxEntrySize is the most decrypted bytes read for one entry.
	maxEntrySize int64
}

func (o archiveOptions) enabled() bool { return o.password != "" }

// workItem is one thing for service.process to upload: a file on disk, or the
// bytes of an archive entry that exist only in memory.
type workItem struct {
	// name is what the item is reported as. It is the path for a file on disk and
	// "<archive>!<entry>" for an entry.
	name string
	// path is the file to open. Empty for an entry, whose content is data.
	path string
	data []byte
	// filename is what the API is told the file is called. It defaults to the
	// base name of path.
	filename string
	// metadata is sent in addition to the run's own, and wins on a clash.
	metadata map[string]string
	// err marks an item that failed before it could be uploaded.
	err error
	// release, when set, is called once the item has been dealt with.
	release func()
}

func pathItem(p string) workItem { return workItem{name: p, path: p} }

func (w workItem) uploadName() string {
	if w.filename != "" {
		return w.filename
	}
	return filepath.Base(w.path)
}

// mergeMetadata returns the run's metadata with the item's added, without
// touching the map every item shares.
func (w workItem) mergeMetadata(base map[string]string) map[string]string {
	if len(w.metadata) == 0 {
		return base
	}
	merged := make(map[string]string, len(base)+len(w.metadata))
	maps.Copy(merged, base)
	maps.Copy(merged, w.metadata)
	return merged
}

func (w workItem) finish() {
	if w.release != nil {
		w.release()
	}
}

// hasZipMagic reports whether the file starts with a ZIP local file header.
func hasZipMagic(p string) (bool, error) {
	fd, err := os.Open(p) // #nosec G304 -- a file the user asked sc to scan
	if err != nil {
		return false, err
	}
	defer func() { _ = fd.Close() }()

	head := make([]byte, len(zipMagic))
	if _, err := io.ReadFull(fd, head); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return false, nil
		}
		return false, err
	}
	return bytes.Equal(head, zipMagic), nil
}

// feeder turns walked files into work items. A ZIP is replaced by its entries,
// decrypted into memory one at a time; nothing it reads is ever written to disk.
type feeder struct {
	archive archiveOptions
	out     chan<- workItem
	// slots bounds the entries held in memory: one is taken before an entry is
	// read and given back when its upload is over, so with as many slots as there
	// are uploads in flight, memory is bounded by concurrency x maxEntrySize.
	slots chan struct{}

	// optional hooks for the progress bookkeeping of the caller
	onItem        func()
	onExtraItem   func()
	onArchiveRead func(size uint64)
}

func newFeeder(archive archiveOptions, concurrency int, out chan<- workItem) *feeder {
	return &feeder{archive: archive, out: out, slots: make(chan struct{}, max(concurrency, 1))}
}

func (f *feeder) send(it workItem) {
	if f.onItem != nil {
		f.onItem()
	}
	f.out <- it
}

// feed sends what a walked file turns into.
func (f *feeder) feed(p string, size int64) {
	if f.archive.enabled() {
		isZip, err := hasZipMagic(p)
		if err != nil {
			// the upload reports the file it cannot open
			slog.Debug("could not read file header", "path", p, "error", err)
		}
		if isZip {
			f.expand(p, size)
			return
		}
	}
	f.send(pathItem(p))
}

// expand sends one item for each file in the archive, or one failure for
// the archive itself when it cannot be opened with the password.
func (f *feeder) expand(archivePath string, size int64) {
	count := 0
	emit := func(it workItem) {
		if count > 0 && f.onExtraItem != nil {
			f.onExtraItem()
		}
		count++
		f.send(it)
	}
	fail := func(name string, err error) { emit(workItem{name: name, err: err}) }

	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		fail(archivePath, fmt.Errorf("could not open archive: %w", err))
		return
	}
	defer func() { _ = zr.Close() }()
	if f.onArchiveRead != nil {
		f.onArchiveRead(uint64(max(size, 0))) // #nosec G115 -- clamped at zero
	}

	archiveName := filepath.Base(archivePath)
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() || !zf.Mode().IsRegular() {
			continue
		}
		name := archivePath + "!" + displayName(zf.Name)

		f.slots <- struct{}{}
		release := func() { <-f.slots }

		data, err := readEntry(zf, f.archive, size)
		switch {
		case errors.Is(err, zip.ErrPassword), errors.Is(err, zip.ErrAuthentication), errors.Is(err, zip.ErrDecryption):
			// the next entry would fail the same way, one failure says it all
			release()
			fail(archivePath, fmt.Errorf("could not decrypt archive, wrong password or corrupt archive: %w", err))
			return
		case err != nil:
			release()
			fail(name, err)
			continue
		case len(data) == 0:
			// the API rejects empty content with a 400, as for an empty file on disk
			release()
			slog.Debug("ignoring empty archive entry", "path", name)
			continue
		}

		emit(workItem{
			name:     name,
			data:     data,
			filename: entryFilename(zf.Name),
			metadata: map[string]string{"archive": archiveName, "entry": displayName(zf.Name)},
			release:  release,
		})
	}

	if count == 0 {
		fail(archivePath, errors.New("archive has no files to scan"))
	}
}

// entryOverhead is the slack for what encryption and incompressible data add to
// an entry's compressed size.
const entryOverhead = 1024

// errEntryTooLarge is the failure of an entry that decrypts to more than the
// limit.
var errEntryTooLarge = errors.New("entry is larger than --max-entry-size")

// readEntry decrypts and decompresses one entry into memory. The sizes the
// archive declares are not trusted: an entry is read through a limit, so a
// small archive that inflates into a lot of bytes cannot take the process with it.
func readEntry(zf *zip.File, opts archiveOptions, archiveSize int64) (data []byte, err error) {
	// The library sizes a buffer from the declared compressed size when it opens
	// a ZipCrypto entry, before any limit applies, so a header that lies would
	// cost gigabytes or panic. Nothing real is larger than the archive that
	// holds it, or than the limit plus the few bytes of encryption overhead.
	if declared := zf.CompressedSize64; (archiveSize > 0 && declared > uint64(archiveSize)) || declared > uint64(opts.maxEntrySize)+entryOverhead { // #nosec G115 -- both are non-negative
		return nil, fmt.Errorf("%w (declared size %d bytes)", errEntryTooLarge, declared)
	}
	defer func() {
		if p := recover(); p != nil {
			data, err = nil, fmt.Errorf("could not read entry: %v", p)
		}
	}()
	if zf.IsEncrypted() {
		zf.SetPassword(opts.password)
	}
	rc, err := zf.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()

	data, err = io.ReadAll(io.LimitReader(rc, opts.maxEntrySize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > opts.maxEntrySize {
		return nil, fmt.Errorf("%w (%d bytes)", errEntryTooLarge, opts.maxEntrySize)
	}
	return data, nil
}

// entryFilename is the name the API is given for an entry: its base name, with
// either kind of separator, since archives made on Windows use backslashes.
func entryFilename(name string) string {
	base := path.Base(strings.ReplaceAll(name, `\`, "/"))
	if base == "." || base == "/" || base == "" {
		return "entry"
	}
	return base
}

// displayName makes an entry name safe to print: an archive from an untrusted
// source can put terminal escape sequences in it.
func displayName(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, name)
}
