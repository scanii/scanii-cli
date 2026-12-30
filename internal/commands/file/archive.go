package file

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/uvasoftware/scanii-cli/internal/terminal"
	"github.com/yeka/zip"
	"golang.org/x/sync/semaphore"
)

const (
	// defaultMaxEntrySize bounds how much of one archive entry is held in memory.
	defaultMaxEntrySize = 128 << 20
	// defaultMaxArchiveEntries bounds the entries of one archive.
	defaultMaxArchiveEntries = 10000
	// defaultMaxArchiveSize bounds the decompressed bytes read from one archive.
	defaultMaxArchiveSize = 4 << 30
	// defaultArchiveMemory bounds the decrypted bytes held in memory at once.
	defaultArchiveMemory = 1 << 30

	// entryMemOverhead is what an entry holds in memory beyond its bytes, and
	// the slack of the buffer it is read into.
	entryMemOverhead = 4 << 10
	// entryOverhead is the slack for what encryption and incompressible data add
	// to an entry's compressed size.
	entryOverhead = 1024
	// maxEntryMetadata bounds the entry name sent as metadata.
	maxEntryMetadata = 512
	// flagLimit keeps the arithmetic on user supplied limits clear of overflow.
	flagLimit = math.MaxInt64 / 2
)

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
	// maxEntries is the most entries one archive may hold.
	maxEntries int
	// maxArchiveSize is the most decompressed bytes read from one archive.
	maxArchiveSize int64
	// memory is the budget for decrypted bytes held at once, across every
	// archive and entry in flight.
	memory int64
}

func (o archiveOptions) enabled() bool { return o.password != "" }

// defaultArchiveOptions returns the options with every limit at its default.
func defaultArchiveOptions(password string) archiveOptions {
	return archiveOptions{
		password:       password,
		maxEntrySize:   defaultMaxEntrySize,
		maxEntries:     defaultMaxArchiveEntries,
		maxArchiveSize: defaultMaxArchiveSize,
		memory:         defaultArchiveMemory,
	}
}

// workItem is one thing for service.process to upload: a file on disk, or the
// bytes of an archive entry that exist only in memory.
type workItem struct {
	// name is what the item is reported as. It is the path for a file on disk and
	// "<archive>!<entry>" for an entry.
	name string
	// path is the file to open. Empty for an entry, whose content is data.
	path string
	data []byte
	// size is what is known of the size before the item is opened, zero when
	// nothing is.
	size int64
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
	ctx     context.Context
	archive archiveOptions
	out     chan<- workItem
	// budget bounds the bytes of entries held in memory: an entry takes its
	// weight before it is read and gives it back when its upload is over.
	budget *semaphore.Weighted

	// optional hooks for the progress bookkeeping of the caller
	onExtraItem   func()
	onArchiveRead func(size uint64)
	onEmptyEntry  func(name string)

	// cut is set when the run ended before everything in a file was sent
	cut bool
}

func newFeeder(ctx context.Context, archive archiveOptions, out chan<- workItem) *feeder {
	f := &feeder{ctx: ctx, archive: archive, out: out}
	if archive.enabled() {
		f.budget = semaphore.NewWeighted(archive.memory)
	}
	return f
}

// send hands an item to the uploads, and reports false when the run was
// cancelled first.
func (f *feeder) send(it workItem) bool {
	select {
	case f.out <- it:
		return true
	case <-f.ctx.Done():
		f.cut = true
		it.finish()
		return false
	}
}

// feed sends what a walked file turns into, and reports false when the run
// ended before all of it was sent. A size of zero is one that is not known.
func (f *feeder) feed(p string, size int64) bool {
	return f.feedNamed(p, p, size)
}

func (f *feeder) feedNamed(p, name string, size int64) bool {
	f.cut = false
	if f.archive.enabled() {
		isZip, err := hasZipMagic(p)
		if err != nil {
			// the upload reports the file it cannot open
			slog.Debug("could not read file header", "path", p, "error", err)
		}
		if isZip {
			f.expandNamed(p, name, size)
			return !f.cut
		}
	}
	item := pathItem(p)
	item.name = name
	item.filename = filepath.Base(name)
	item.size = size
	return f.send(item)
}

// guard runs a call into the ZIP library, which panics on some malformed
// archives, and turns a panic into an error.
func guard(fn func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("malformed archive: %v", p)
		}
	}()
	return fn()
}

// entryInfo is what the loop needs of an archive entry.
type entryInfo struct {
	name       string
	skip       bool
	encrypted  bool
	compressed uint64
	declared   uint64
}

func inspect(zf *zip.File) (info entryInfo, err error) {
	err = guard(func() error {
		info = entryInfo{
			name:       zf.Name,
			encrypted:  zf.IsEncrypted(),
			compressed: zf.CompressedSize64,
			declared:   zf.UncompressedSize64,
		}
		// only a directory with no data is skipped; an entry that claims to be
		// one, or a link or a device, and still carries bytes is scanned
		isDir := strings.HasSuffix(zf.Name, "/") || zf.FileInfo().IsDir()
		info.skip = isDir && zf.CompressedSize64 == 0
		return nil
	})
	return info, err
}

// expand sends one item for each file in the archive, or one failure for
// the archive itself when it cannot be opened with the password or exceeds a limit.
func (f *feeder) expand(archivePath string, size int64) {
	f.expandNamed(archivePath, archivePath, size)
}

func (f *feeder) expandNamed(archivePath, displayPath string, size int64) {
	count := 0
	emit := func(it workItem) bool {
		if count > 0 && f.onExtraItem != nil {
			f.onExtraItem()
		}
		count++
		return f.send(it)
	}
	fail := func(name string, err error) { emit(workItem{name: name, err: err}) }

	fd, err := os.Open(archivePath) // #nosec G304 -- a file the user asked sc to scan
	if err != nil {
		fail(displayPath, fmt.Errorf("could not open archive: %w", err))
		return
	}
	defer func() { _ = fd.Close() }()
	if st, err := fd.Stat(); err == nil {
		size = st.Size()
	}

	var zr *zip.Reader
	if err := guard(func() (err error) {
		zr, err = zip.NewReader(fd, size)
		return err
	}); err != nil {
		fail(displayPath, fmt.Errorf("could not open archive: %w", err))
		return
	}
	if f.onArchiveRead != nil {
		f.onArchiveRead(uint64(max(size, 0))) // #nosec G115 -- clamped at zero
	}
	if len(zr.File) > f.archive.maxEntries {
		fail(displayPath, fmt.Errorf("archive has %d entries, more than --max-archive-entries (%d)", len(zr.File), f.archive.maxEntries))
		return
	}

	archiveName := filepath.Base(displayPath)
	var archiveBytes int64
	for _, zf := range zr.File {
		if f.ctx.Err() != nil {
			f.cut = true
			return
		}
		info, err := inspect(zf)
		if err != nil {
			fail(displayPath, err)
			continue
		}
		if info.skip {
			continue
		}
		name := displayPath + "!" + terminal.Clean(info.name)

		held := f.weigh(info.declared)
		if f.budget.Acquire(f.ctx, held) != nil {
			f.cut = true
			return
		}

		data, consumed, err := readEntry(zf, f.archive, size, int(held-entryMemOverhead)) // #nosec G115 -- bounded by the memory budget
		archiveBytes += consumed
		switch {
		case errors.Is(err, zip.ErrPassword):
			// the password is wrong for the whole archive, one failure says it all
			f.budget.Release(held)
			fail(displayPath, fmt.Errorf("could not decrypt archive, wrong password or corrupt archive: %w", err))
			return
		case err != nil:
			f.budget.Release(held)
			fail(name, err)
		case len(data) == 0:
			// the API rejects empty content with a 400, as for an empty file on disk
			f.budget.Release(held)
			slog.Debug("ignoring empty archive entry", "path", name)
			if f.onEmptyEntry != nil {
				f.onEmptyEntry(name)
			}
		case archiveBytes > f.archive.maxArchiveSize:
			f.budget.Release(held)
			fail(displayPath, fmt.Errorf("archive expands to more than --max-archive-size (%d bytes)", f.archive.maxArchiveSize))
			return
		default:
			real := min(int64(len(data))+entryMemOverhead, f.archive.memory)
			if real < held {
				f.budget.Release(held - real)
			} else if real > held && f.budget.Acquire(f.ctx, real-held) != nil {
				f.cut = true
				f.budget.Release(held)
				return
			}
			if !emit(workItem{
				name:     name,
				data:     data,
				size:     int64(len(data)),
				filename: entryFilename(info.name),
				metadata: map[string]string{"archive": archiveName, "entry": truncate(terminal.Clean(info.name), maxEntryMetadata)},
				release:  func() { f.budget.Release(real) },
			}) {
				return
			}
			continue
		}
		if archiveBytes > f.archive.maxArchiveSize {
			fail(displayPath, fmt.Errorf("archive expands to more than --max-archive-size (%d bytes)", f.archive.maxArchiveSize))
			return
		}
	}

	if count == 0 {
		fail(displayPath, errors.New("archive has no files to scan"))
	}
}

// weigh is what an entry is expected to cost in memory. An entry bigger than
// the whole budget weighs all of it, so that it is read alone rather than never.
func (f *feeder) weigh(declared uint64) int64 {
	n := min(declared, uint64(f.archive.maxEntrySize), uint64(f.archive.memory)) // #nosec G115 -- both validated as positive
	return min(int64(n)+entryMemOverhead, f.archive.memory)                      // #nosec G115 -- n is at most the memory budget
}

// errEntryTooLarge is the failure of an entry that decrypts to more than the
// limit.
var errEntryTooLarge = errors.New("entry is larger than --max-entry-size")

// readEntry decrypts and decompresses one entry into memory, and reports how
// many bytes it read. The sizes the archive declares are not trusted: an entry
// is read through a limit, so a small archive that inflates into a lot of bytes
// cannot take the process with it. hint only presizes the buffer.
func readEntry(zf *zip.File, opts archiveOptions, archiveSize int64, hint int) (data []byte, read int64, err error) {
	// The library sizes a buffer from the declared compressed size when it opens
	// a ZipCrypto entry, before any limit applies, so a header that lies would
	// cost gigabytes or panic. Nothing real is larger than the archive that
	// holds it, or than the limit plus the few bytes of encryption overhead.
	if declared := zf.CompressedSize64; (archiveSize > 0 && declared > uint64(archiveSize)) || declared > uint64(opts.maxEntrySize)+entryOverhead { // #nosec G115 -- both are non-negative
		return nil, 0, fmt.Errorf("%w (declared size %d bytes)", errEntryTooLarge, declared)
	}
	err = guard(func() error {
		if zf.IsEncrypted() {
			zf.SetPassword(opts.password)
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		defer func() { _ = rc.Close() }()

		var buf bytes.Buffer
		// room for ReadFrom's final probe for EOF, so an entry of exactly hint
		// bytes does not double the buffer behind the budget's back
		buf.Grow(max(hint, 0) + bytes.MinRead)
		n, err := buf.ReadFrom(io.LimitReader(rc, opts.maxEntrySize+1))
		read = n
		if err != nil {
			return err
		}
		if n > opts.maxEntrySize {
			return fmt.Errorf("%w (%d bytes)", errEntryTooLarge, opts.maxEntrySize)
		}
		data = buf.Bytes()
		return nil
	})
	if err != nil {
		return nil, read, err
	}
	return data, read, nil
}

// entryFilename is the name the API is given for an entry: its base name, with
// either kind of separator, since archives made on Windows use backslashes.
func entryFilename(name string) string {
	base := path.Base(strings.ReplaceAll(terminal.Clean(name), `\`, "/"))
	if base == "." || base == "/" || base == "" {
		return "entry"
	}
	return base
}

// truncate cuts s to at most n bytes without splitting a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
