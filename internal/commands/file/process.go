package file

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// defaultConcurrency is how many requests a scan keeps in flight.
//
// This is a network-bound workload, so the figure is a property of the link and
// not of the machine: past the point where the uplink is full, more requests in
// flight buy nothing and cost a connection — and against a real endpoint a TLS
// handshake — each. Measured against a 60ms endpoint, wall clock stops
// improving at 16 on a 20Mbit/s link and at 16 for megabyte files on a
// 100Mbit/s one; only a fast link full of tiny files still gains past 32, and
// there 32 lands within a fifth of the best time while opening a sixth of the
// connections.
//
// It was 32 x NumCPU, which is a CPU heuristic applied to a problem that has
// nothing to do with CPUs: on a ten-core machine it meant 320 simultaneous
// uploads, and 320 handshakes, to hide one round trip. Raise it with
// --concurrency on a link that can take it.
const defaultConcurrency = 32

func processCommand(ctx context.Context, profile, metadata *string, perf *bool) *cobra.Command {
	concurrencyLimit := defaultConcurrency
	ignoreHidden := false
	var callback string
	archiveFlags := newArchiveFlags()

	cmd := &cobra.Command{
		Use:        "process [flags] [path]",
		Args:       cli.OneArg("file or folder", "invoice.pdf"),
		ArgAliases: []string{"file/directory"},
		Short:      "Scan a file or folder and wait for the results",
		Long: `Scan a file or folder and wait for the results.
A folder is scanned with everything in it, and only the files with findings or failures are listed.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			archive, err := archiveFlags.options(cmd)
			if err != nil {
				return err
			}
			parsedMetadata := extractMetadata(*metadata)
			return process(ctx, scanOptions{
				profileName:  *profile,
				path:         args[0],
				metadata:     parsedMetadata,
				concurrency:  concurrencyLimit,
				ignoreHidden: ignoreHidden,
				async:        false,
				callback:     callback,
				archive:      archive,
				perf:         *perf,
			})
		},
	}

	cmd.PersistentFlags().StringVar(&callback, "callback", "", "Callback URL to be invoked when processing is complete")
	cmd.PersistentFlags().IntVarP(&concurrencyLimit, "concurrency", "c", concurrencyLimit, "Number of concurrent requests to use")
	cmd.PersistentFlags().BoolVarP(&ignoreHidden, "ignore-hidden", "i", false, "Ignore hidden files")
	archiveFlags.register(cmd)

	return cli.WithJSON(cmd)
}

func asyncCommand(ctx context.Context, profile, metadata *string, perf *bool) *cobra.Command {
	concurrencyLimit := defaultConcurrency
	ignoreHidden := false
	var callback string
	archiveFlags := newArchiveFlags()

	cmd := &cobra.Command{
		Use:        "async [flags] [file]",
		Short:      "Send a file or folder and get the results later",
		Args:       cli.OneArg("file or folder", "invoice.pdf"),
		ArgAliases: []string{"file/directory"},
		RunE: func(cmd *cobra.Command, args []string) error {
			archive, err := archiveFlags.options(cmd)
			if err != nil {
				return err
			}
			parsedMetadata := extractMetadata(*metadata)
			return process(ctx, scanOptions{
				profileName:  *profile,
				path:         args[0],
				metadata:     parsedMetadata,
				concurrency:  concurrencyLimit,
				ignoreHidden: ignoreHidden,
				async:        true,
				callback:     callback,
				archive:      archive,
				perf:         *perf,
			})
		},
	}

	cmd.PersistentFlags().StringVar(&callback, "callback", "", "Callback URL to be invoked when processing is complete")
	cmd.PersistentFlags().IntVarP(&concurrencyLimit, "concurrency", "c", concurrencyLimit, "Number of concurrent requests to use")
	cmd.PersistentFlags().BoolVarP(&ignoreHidden, "ignore-hidden", "i", false, "Ignore hidden files")
	archiveFlags.register(cmd)

	return cli.WithJSON(cmd)
}

// archiveFlags holds the flags that scan inside encrypted ZIPs.
type archiveFlags struct {
	password string
	opts     archiveOptions
}

func newArchiveFlags() *archiveFlags {
	return &archiveFlags{opts: defaultArchiveOptions("")}
}

func (a *archiveFlags) register(cmd *cobra.Command) {
	flags := cmd.PersistentFlags()
	flags.StringVar(&a.password, "archive-password", "", "Open every ZIP found with this password and scan its entries, decrypted in memory only")
	flags.Int64Var(&a.opts.maxEntrySize, "max-entry-size", a.opts.maxEntrySize, "With --archive-password, the most bytes of one archive entry to read into memory; larger entries are reported as failures")
	flags.IntVar(&a.opts.maxEntries, "max-archive-entries", a.opts.maxEntries, "With --archive-password, the most entries one archive may hold; an archive with more is reported as a failure")
	flags.Int64Var(&a.opts.maxArchiveSize, "max-archive-size", a.opts.maxArchiveSize, "With --archive-password, the most decompressed bytes to read from one archive; an archive that expands to more is reported as a failure")
	flags.Int64Var(&a.opts.memory, "archive-memory", a.opts.memory, "With --archive-password, the bytes of decrypted entries to hold in memory at once")
}

// options validates the flags of a command run.
func (a *archiveFlags) options(cmd *cobra.Command) (archiveOptions, error) {
	limits := []string{"max-entry-size", "max-archive-entries", "max-archive-size", "archive-memory"}
	if a.password == "" {
		for _, name := range limits {
			if cmd.Flags().Changed(name) {
				return archiveOptions{}, fmt.Errorf("--%s only applies with --archive-password", name)
			}
		}
		return archiveOptions{}, nil
	}
	for name, v := range map[string]int64{
		"max-entry-size":      a.opts.maxEntrySize,
		"max-archive-entries": int64(a.opts.maxEntries),
		"max-archive-size":    a.opts.maxArchiveSize,
		"archive-memory":      a.opts.memory,
	} {
		if v <= 0 || v > flagLimit {
			return archiveOptions{}, fmt.Errorf("--%s must be between 1 and %d", name, int64(flagLimit))
		}
	}
	opts := a.opts
	opts.password = a.password
	return opts, nil
}

// scanOptions is what a process or async command was asked to do.
type scanOptions struct {
	profileName  string
	path         string
	metadata     map[string]string
	concurrency  int
	ignoreHidden bool
	async        bool
	callback     string
	archive      archiveOptions
	perf         bool
	// everyFile asks for a record of every file, when counts are not enough
	everyFile bool
}

// scanReport is what came of it. It knows nothing about how it is shown.
type scanReport struct {
	path        string
	profileName string
	async       bool
	// folder is set when the path was a directory
	folder bool
	// skipped says why a single file was not sent at all, "hidden" or "empty"
	skipped string

	withFindings []resultRecord
	failed       []resultRecord
	// sent files are not scanned yet
	sent []resultRecord
	// everyFile keeps a full record of every file, instead of only counting the
	// ones that a person would not look at
	everyFile bool
	// clean is only filled for a single path or with everyFile, cleanCount always
	clean      []resultRecord
	cleanCount uint64

	// notScanned is only complete with everyFile: the empty files, and the ones
	// left when the credits ran out. An archive that was not read to its end is
	// in it as a whole.
	notScanned []resultRecord

	emptyFiles uint64
	// outOfCredits is set when the API stopped accepting files because the
	// account has no credits left, creditsErr is its answer, and notSent is how
	// many files that left out
	outOfCredits bool
	creditsErr   error
	notSent      uint64
	// archives is set when archives are opened: how many files are in the ones
	// that were not reached is not known
	archives bool

	bytes   uint64
	elapsed time.Duration
	timings *perfReport
	// walkErr is a walk that gave up part way through and left files unvisited,
	// which is a failure of the run rather than of any one file
	walkErr error
}

// files is how many files were sent, or failed to be.
func (r *scanReport) files() uint64 {
	return uint64(len(r.withFindings)+len(r.failed)+len(r.sent)) + r.cleanCount
}

// err is the error the command ends with, after its report was shown.
func (r *scanReport) err() error {
	switch {
	case r.walkErr != nil:
		return r.walkFailure()
	case len(r.failed) > 0, r.outOfCredits:
		return terminal.ErrShown
	default:
		return nil
	}
}

func (r *scanReport) walkFailure() error {
	return terminal.NewMessage("stopped reading ", r.path, ", so some files were never sent: ", r.walkErr)
}

func process(ctx context.Context, opts scanOptions) error {
	p, err := profile.Load(opts.profileName)
	if err != nil {
		return err
	}
	terminal.AccountHeader(p.Endpoint, p.APIKey())

	opts.everyFile = terminal.IsJSON()
	report, err := scan(ctx, p, opts)
	if err != nil {
		return err
	}
	if terminal.IsJSON() {
		return writeScan(p, report, opts.perf)
	}
	printScan(report, opts.perf)
	return report.err()
}

// scan sends the files at a path to the API and collects the results.
func scan(ctx context.Context, p *profile.Profile, opts scanOptions) (*scanReport, error) {
	path := opts.path
	report := &scanReport{path: path, profileName: opts.profileName, async: opts.async, everyFile: opts.everyFile, archives: opts.archive.enabled(), timings: &perfReport{}}

	// support .
	if path == "." {
		var err error
		path, err = os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("failed to get working directory: %w", err)
		}
	}

	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, terminal.NewMessage("there's no file or folder at ", path, ". Check the path and try again.")
	}
	if err != nil {
		return nil, fmt.Errorf("can't read %s: %w", path, err)
	}

	filesTotal := uint64(1)
	if info.IsDir() {
		report.folder = true
		filesTotal = 0
		emptyFiles, err := fsWalker(path, opts.ignoreHidden, func(_ string, fi os.FileInfo) {
			report.bytes += uint64(fi.Size()) // #nosec G115 -- a walked file's size is never negative
			filesTotal++
		})
		if err != nil {
			return nil, fmt.Errorf("can't read everything in %s, so nothing was sent: %w", path, err)
		}
		report.emptyFiles = uint64(emptyFiles) // #nosec G115 -- a count
	} else {
		switch {
		case opts.ignoreHidden && strings.HasPrefix(filepath.Base(path), "."):
			report.skipped = "hidden"
		// the API rejects empty content with a 400, so there is nothing to learn
		// from sending it
		case info.Size() == 0:
			report.skipped = "empty"
		}
		if report.skipped != "" {
			// an empty file has a size, zero, and a hidden one can be empty too
			skipped := emptyRecord(opts.path)
			skipped.contentLength = uint64(info.Size()) // #nosec G115 -- never negative
			report.notScanned = append(report.notScanned, skipped)
			slog.Debug("skipping file", "path", path, "reason", report.skipped)
			return report, nil
		}
		report.bytes = uint64(info.Size()) // #nosec G115 -- a regular file's size is never negative
	}

	// Progress is measured in bytes handed to the transport rather than in files
	// completed, so that a single large file, or a directory of a few of them,
	// advances smoothly instead of flipping from 0 to 100%.
	tracker := newProgressTracker(ctx, report.folder, opts.async, filesTotal, report.bytes, filepath.Base(path))
	defer tracker.stop()

	// With --archive-password the totals above count the archives themselves: an
	// archive's size on disk is credited to the bar when it is opened, and the
	// files total grows by one for every entry past the first, since an archive
	// stands for as many files as it holds. The bytes of the entries are not
	// counted, they are only known once decrypted.
	fileChannel := make(chan workItem)
	// there is no use in reading files that will not be sent
	feedCtx, stopFeeding := context.WithCancel(ctx)
	defer stopFeeding()
	feed := newFeeder(feedCtx, opts.archive, fileChannel)
	feed.onExtraItem = func() { tracker.addFiles(1) }
	feed.onArchiveRead = tracker.addBytes
	// what the goroutine that reads the files finds. The folder can have changed
	// since it was counted, so only this walk knows which files there are.
	var notScanned []resultRecord
	var emptyFiles int
	walkCtx := feedCtx
	if opts.everyFile {
		feed.onEmptyEntry = func(name string) { notScanned = append(notScanned, emptyRecord(name)) }
		// without credits, the walk goes on to name the files that are left
		walkCtx = ctx
	}
	go func() {
		// closing the channel is what lets the reader below see walkErr,
		// notScanned and emptyFiles
		defer close(fileChannel)
		// sent is what is left of a file when it is not
		left := func(r resultRecord, sent bool) {
			if !sent && opts.everyFile {
				notScanned = append(notScanned, r)
			}
		}
		emptyFiles, report.walkErr = walkFiles(walkCtx, path, opts.ignoreHidden, walkHandlers{
			file: func(filePath string, fi os.FileInfo) {
				r := resultRecord{path: filePath}
				if fi.Mode().IsRegular() {
					r.setSize(fi.Size())
				}
				left(r, feedCtx.Err() == nil && feed.feed(filePath, int64(r.contentLength))) // #nosec G115 -- it was an int64
			},
			empty: func(filePath string) { left(emptyRecord(filePath), false) },
			// reported like any other file that can't be read
			unreadable: func(filePath string, err error) {
				left(resultRecord{path: filePath}, feedCtx.Err() == nil && feed.send(workItem{name: filePath, err: err}))
			},
		})
	}()

	svc, err := newService(p, opts.concurrency)
	if err != nil {
		return nil, fmt.Errorf("failed to create service: %w", err)
	}

	// results arrive from one goroutine per in-flight file
	var mu sync.Mutex
	start := time.Now()
	err = svc.process(ctx, fileChannel, processOptions{
		maxConcurrency: opts.concurrency,
		callback:       opts.callback,
		async:          opts.async,
		metadata:       opts.metadata,
		sha256:         opts.everyFile,
		onBytes:        tracker.addBytes,
	}, func(result resultRecord) {
		if opts.perf {
			report.timings.add(result.timings, result.requestID)
		}
		mu.Lock()
		defer mu.Unlock()
		report.add(&result)
		if report.outOfCredits {
			stopFeeding()
		}
		tracker.fileDone(report.files(), uint64(len(report.withFindings)), uint64(len(report.failed)))
	})
	if err != nil {
		return nil, err
	}
	tracker.stop()
	report.elapsed = time.Since(start)
	report.notScanned = append(report.notScanned, notScanned...)
	// without credits, the walk can have ended before it saw all of them
	if report.folder && (!report.outOfCredits || opts.everyFile) {
		report.emptyFiles = uint64(emptyFiles) // #nosec G115 -- a count
	}
	if total := tracker.files(); report.outOfCredits && total > report.files() {
		report.notSent = total - report.files()
	}
	report.sort()
	return report, nil
}

// add files a result under what came of it.
func (r *scanReport) add(result *resultRecord) {
	switch {
	case errors.Is(result.err, errOutOfCredits):
		r.outOfCredits = true
		// the files after the first one that was refused have no answer
		var answer *client.AnswerError
		if r.creditsErr == nil || errors.As(result.err, &answer) {
			r.creditsErr = result.err
		}
		if r.everyFile {
			r.notScanned = append(r.notScanned, *result)
		}
	case result.err != nil:
		slog.Debug("failed to process file", "file", result.path, "error", result.err)
		r.failed = append(r.failed, *result)
	case result.pending:
		if r.everyFile {
			r.sent = append(r.sent, *result)
		} else {
			r.sent = append(r.sent, resultRecord{id: result.id, path: result.path})
		}
	case len(result.findings) > 0:
		r.withFindings = append(r.withFindings, *result)
	default:
		r.cleanCount++
		// the clean files of a directory are only counted, there can be millions
		if !r.folder || r.everyFile {
			r.clean = append(r.clean, *result)
		}
	}
}

// sort orders the results by path, so that a run over the same tree prints the
// same report whatever order the files finished in.
func (r *scanReport) sort() {
	for _, list := range [][]resultRecord{r.withFindings, r.failed, r.sent, r.clean} {
		slices.SortFunc(list, func(a, b resultRecord) int { return cmp.Compare(a.path, b.path) })
	}
}

// emptyRecord is a file that was not sent because there is nothing in it.
func emptyRecord(path string) resultRecord { return resultRecord{path: path, sized: true} }

// fsWalker calls handler for every file under root that is worth sending for
// analysis, and reports how many empty files it skipped along the way. Empty
// content is rejected by the API with a 400, so uploading it only buys an error.
func fsWalker(root string, ignoreHidden bool, handler func(path string, info os.FileInfo)) (emptyFiles int, err error) {
	return walkFiles(context.Background(), root, ignoreHidden, walkHandlers{file: handler})
}

// walkHandlers is what a walk calls for the files it comes across. All but file
// can be nil.
type walkHandlers struct {
	file  func(path string, info os.FileInfo)
	empty func(path string)
	// unreadable gets the files that are in a folder but can't be looked at, for
	// example because they were deleted just then
	unreadable func(path string, err error)
}

// walkFiles is fsWalker for a walk that ends early when ctx is done.
func walkFiles(ctx context.Context, root string, ignoreHidden bool, handle walkHandlers) (emptyFiles int, err error) {
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err != nil {
			return err
		}
		if ignoreHidden && strings.HasPrefix(filepath.Base(path), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			slog.Debug("ignoring hidden file", "path", path)
			return nil
		}
		if d.IsDir() {
			return nil
		}

		// d.Info can be as old as the list of the folder, on Windows it always is
		info, err := os.Lstat(path)
		if err != nil {
			// a file we cannot stat is one we cannot size or open; the walk
			// carries on rather than failing the whole run over it
			slog.Debug("can't look at file", "path", path, "error", err)
			if handle.unreadable != nil {
				handle.unreadable(path, err)
			}
			return nil
		}
		if info.Size() == 0 {
			slog.Debug("ignoring empty file", "path", path)
			emptyFiles++
			if handle.empty != nil {
				handle.empty(path)
			}
			return nil
		}

		handle.file(path, info)
		return nil
	})
	return emptyFiles, err
}
