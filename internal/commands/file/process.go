package file

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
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
		Use:        "process [flags] [path...]",
		Args:       cli.OneOrMoreArgs("file or folder", "invoice.pdf"),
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
				paths:        args,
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
		Use:        "async [flags] [path...]",
		Short:      "Send a file or folder and get the results later",
		Args:       cli.OneOrMoreArgs("file or folder", "invoice.pdf"),
		ArgAliases: []string{"file/directory"},
		RunE: func(cmd *cobra.Command, args []string) error {
			archive, err := archiveFlags.options(cmd)
			if err != nil {
				return err
			}
			parsedMetadata := extractMetadata(*metadata)
			return process(ctx, scanOptions{
				profileName:  *profile,
				paths:        args,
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
	paths        []string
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
	multi       bool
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

	emptyFiles  uint64
	symlinkDirs uint64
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
	walkErr  error
	walkRoot string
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
	root := r.walkRoot
	if root == "" {
		root = r.path
	}
	return terminal.NewMessage("stopped reading ", root, ", so some files were never sent: ", r.walkErr)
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

type scanRoot struct {
	path         string
	aliasPath    string
	walkPath     string
	info         os.FileInfo
	folder       bool
	preservePath bool
}

func (r scanRoot) displayPath(actual string) string {
	if !r.folder {
		return r.path
	}
	rel, err := filepath.Rel(r.walkPath, actual)
	if err != nil || rel == "." {
		return r.path
	}
	if !r.preservePath {
		return filepath.Join(r.path, rel)
	}
	if len(r.path) > 0 && os.IsPathSeparator(r.path[len(r.path)-1]) {
		return r.path + rel
	}
	return r.path + string(filepath.Separator) + rel
}

func (r scanRoot) hiddenAlias() bool {
	name := filepath.Base(r.aliasPath)
	return name != "." && name != ".." && strings.HasPrefix(name, ".")
}

func prepareScanRoot(input string) (scanRoot, error) {
	if input == "" {
		return scanRoot{}, missingPathError(".", "")
	}
	path, err := expandHomePath(input)
	if err != nil {
		return scanRoot{}, err
	}
	if path == "." {
		path, err = os.Getwd()
		if err != nil {
			return scanRoot{}, fmt.Errorf("failed to get working directory: %w", err)
		}
	}

	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return scanRoot{}, missingPathError(input, path)
	}
	if err != nil {
		return scanRoot{}, fmt.Errorf("can't read %s: %w", path, err)
	}
	walkPath, err := resolvePath(path)
	if err != nil {
		return scanRoot{}, fmt.Errorf("can't resolve %s: %w", path, err)
	}
	resolvedInfo, err := os.Stat(walkPath)
	if err != nil {
		return scanRoot{}, fmt.Errorf("can't inspect resolved path %s: %w", walkPath, err)
	}
	if !os.SameFile(info, resolvedInfo) {
		return scanRoot{}, fmt.Errorf("resolved path %s does not identify %s", walkPath, path)
	}
	preservePath := false
	if info.IsDir() {
		cleanedInfo, err := os.Stat(filepath.Clean(path))
		preservePath = err != nil || !os.SameFile(info, cleanedInfo)
	}
	return scanRoot{path: path, aliasPath: input, walkPath: walkPath, info: info, folder: info.IsDir(), preservePath: preservePath}, nil
}

func resolvePath(path string) (string, error) {
	if path != "" && filepath.Separator == '\\' {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		path = absolute
	} else if path != "" && !filepath.IsAbs(path) {
		cwd, err := physicalWorkingDirectory()
		if err != nil {
			return "", err
		}
		path = appendPathPreservingComponents(cwd, path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

func hasWindowsRootWithoutVolume(path, volume string) bool {
	return filepath.Separator == '\\' &&
		volume == "" &&
		len(path) > 0 &&
		os.IsPathSeparator(path[0]) &&
		(len(path) == 1 || !os.IsPathSeparator(path[1]))
}

func physicalWorkingDirectory() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(cwd)
}

func volumeRoot(path string) string {
	return filepath.VolumeName(path) + string(filepath.Separator)
}

func appendPathPreservingComponents(base, path string) string {
	if os.IsPathSeparator(base[len(base)-1]) {
		return base + path
	}
	return base + string(filepath.Separator) + path
}

func validateReadableFile(path string, info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(path) // #nosec G304 -- a file the user explicitly selected to scan
	if err != nil {
		return fmt.Errorf("can't read %s: %w", path, err)
	}
	var probe [1]byte
	_, readErr := file.Read(probe[:])
	closeErr := file.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return fmt.Errorf("can't read %s: %w", path, readErr)
	}
	if closeErr != nil {
		return fmt.Errorf("can't close %s: %w", path, closeErr)
	}
	return nil
}

func expandHomePath(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") && !strings.HasPrefix(path, "~"+string(filepath.Separator)) {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("failed to get home directory: %w", err)
	}
	if path == "~" {
		return home, nil
	}
	rest := path[2:]
	for len(rest) > 0 && os.IsPathSeparator(rest[0]) {
		rest = rest[1:]
	}
	if rest == "" {
		return home, nil
	}
	rest = filepath.FromSlash(rest)
	if strings.HasSuffix(home, "/") || strings.HasSuffix(home, `\`) {
		return home + rest, nil
	}
	return home + string(filepath.Separator) + rest, nil
}

func missingPathError(input, expanded string) error {
	display := input
	if display == "" {
		display = "."
	}
	if suggestion := caseSuggestion(expanded); suggestion != "" {
		if strings.HasPrefix(input, "~") {
			suggestion = homeRelativePath(suggestion)
		}
		return terminal.NewMessage("there's no file or folder at ", display, ". Did you mean ", suggestion, "?")
	}
	punctuation := "."
	if display == "." {
		punctuation = ""
	}
	return terminal.NewMessage("there's no file or folder at ", display, punctuation, " Check the path and try again.")
}

func caseSuggestion(path string) string {
	windows := filepath.Separator == '\\'
	relativeOutput := false
	relativeBase := ""
	if windows {
		path = strings.ReplaceAll(path, "/", `\`)
		volume := filepath.VolumeName(path)
		relativeOutput = !filepath.IsAbs(path) && volume == "" && !hasWindowsRootWithoutVolume(path, volume)
		if relativeOutput {
			var err error
			relativeBase, err = filepath.Abs(".")
			if err != nil {
				return ""
			}
		}
		var err error
		path, err = filepath.Abs(path)
		if err != nil {
			return ""
		}
	}
	volume := filepath.VolumeName(path)
	rest := strings.TrimPrefix(path, volume)
	absolute := filepath.IsAbs(path)
	rootedWithoutVolume := hasWindowsRootWithoutVolume(path, volume)
	current := ""
	if rootedWithoutVolume {
		cwd, err := physicalWorkingDirectory()
		if err != nil {
			return ""
		}
		current = volumeRoot(cwd)
		rest = strings.TrimLeft(rest, string(filepath.Separator))
		absolute = true
	}
	switch {
	case rootedWithoutVolume:
	case absolute:
		current = volume + string(filepath.Separator)
		rest = strings.TrimLeft(rest, string(filepath.Separator))
	case volume != "":
		cwd, err := os.Getwd()
		if err != nil {
			return ""
		}
		if volume == filepath.VolumeName(cwd) {
			current = cwd
		} else {
			current, err = filepath.Abs(volume + ".")
			if err != nil {
				return ""
			}
		}
		current, err = filepath.EvalSymlinks(current)
		if err != nil {
			return ""
		}
	default:
		base, err := physicalWorkingDirectory()
		if err != nil {
			return ""
		}
		relativeBase = base
		current = relativeBase
		relativeOutput = true
	}

	changed := false
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			resolved, err := filepath.EvalSymlinks(current)
			if err != nil {
				return ""
			}
			current = filepath.Dir(resolved)
			continue
		}

		entries, err := os.ReadDir(current)
		if err != nil {
			return ""
		}
		match := ""
		exact := false
		for _, entry := range entries {
			if entry.Name() == part {
				match, exact = entry.Name(), true
				break
			}
			if strings.EqualFold(entry.Name(), part) {
				if match != "" {
					return ""
				}
				match = entry.Name()
			}
		}
		if match == "" {
			return ""
		}
		if !exact {
			changed = true
		}
		current = filepath.Join(current, match)
	}
	if changed {
		if relativeOutput {
			suggestion, err := filepath.Rel(relativeBase, current)
			if err != nil {
				return ""
			}
			if strings.HasPrefix(suggestion, "~") {
				suggestion = "." + string(filepath.Separator) + suggestion
			}
			return suggestion
		}
		return filepath.Clean(current)
	}
	return ""
}

func homeRelativePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	rel, err := filepath.Rel(home, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	if rel == "." {
		return "~"
	}
	return filepath.Join("~", rel)
}

func canonicalPath(path string) string {
	if resolved, err := resolvePath(path); err == nil {
		return filepath.Clean(resolved)
	}
	absolute, err := filepath.Abs(path)
	if err == nil {
		path = absolute
	}
	return filepath.Clean(path)
}

type fileFingerprint struct {
	size    int64
	modTime int64
	mode    os.FileMode
}

type fileSet struct {
	paths map[string]struct{}
	files map[fileFingerprint][]os.FileInfo
}

func newFileSet() *fileSet {
	return &fileSet{
		paths: make(map[string]struct{}),
		files: make(map[fileFingerprint][]os.FileInfo),
	}
}

func (s *fileSet) add(path string, info os.FileInfo) bool {
	key := canonicalPath(path)
	if _, ok := s.paths[key]; ok {
		return false
	}
	if info == nil {
		info, _ = os.Stat(path)
	}
	if info != nil {
		fingerprint := fileFingerprint{size: info.Size(), modTime: info.ModTime().UnixNano(), mode: info.Mode()}
		for _, seen := range s.files[fingerprint] {
			if os.SameFile(info, seen) {
				s.paths[key] = struct{}{}
				return false
			}
		}
		s.files[fingerprint] = append(s.files[fingerprint], info)
	}
	s.paths[key] = struct{}{}
	return true
}

func markSeenIfNeeded(seen *fileSet, path string, info os.FileInfo, needed bool) bool {
	return !needed || seen.add(path, info)
}

func markLinkSeen(seen map[string]struct{}, path string) bool {
	absolute, err := filepath.Abs(path)
	if err == nil {
		path = absolute
	}
	key := filepath.Clean(path)
	if _, ok := seen[key]; ok {
		return false
	}
	seen[key] = struct{}{}
	return true
}

func markLinkSeenIfNeeded(seen map[string]struct{}, path string, needed bool) bool {
	return !needed || markLinkSeen(seen, path)
}

// scan sends the files at a path to the API and collects the results.
func scan(ctx context.Context, p *profile.Profile, opts scanOptions) (*scanReport, error) {
	paths := opts.paths
	if len(paths) == 0 {
		paths = []string{opts.path}
	}
	report := &scanReport{
		path:        paths[0],
		profileName: opts.profileName,
		async:       opts.async,
		multi:       len(paths) > 1,
		folder:      len(paths) > 1,
		everyFile:   opts.everyFile,
		archives:    opts.archive.enabled(),
		timings:     &perfReport{},
	}

	roots := make([]scanRoot, 0, len(paths))
	for _, path := range paths {
		root, err := prepareScanRoot(path)
		if err != nil {
			return nil, err
		}
		roots = append(roots, root)
		if root.folder {
			report.folder = true
		}
	}
	report.path = roots[0].path
	for _, root := range roots {
		if root.folder || opts.ignoreHidden && root.hiddenAlias() {
			continue
		}
		if err := validateReadableFile(root.walkPath, root.info); err != nil {
			return nil, err
		}
	}

	var seen *fileSet
	var seenLinks map[string]struct{}
	if report.multi {
		seen = newFileSet()
		seenLinks = make(map[string]struct{})
	}
	var filesTotal uint64
	var directEmptyFiles uint64
	for _, root := range roots {
		if !root.folder {
			switch {
			case opts.ignoreHidden && root.hiddenAlias():
				if len(roots) == 1 {
					report.skipped = "hidden"
				}
				continue
			case root.info.Size() == 0:
				if len(roots) == 1 {
					report.skipped = "empty"
				} else if markSeenIfNeeded(seen, root.walkPath, root.info, report.multi) {
					directEmptyFiles++
				}
				continue
			}
			if markSeenIfNeeded(seen, root.walkPath, root.info, report.multi) {
				filesTotal++
				report.bytes += uint64(root.info.Size()) // #nosec G115 -- a file's size is never negative
			}
			continue
		}

		uniqueEmptyFiles := uint64(0)
		_, err := walkScanRoot(context.Background(), root, opts.ignoreHidden, walkHandlers{
			file: func(path string, fi os.FileInfo) {
				if markSeenIfNeeded(seen, path, fi, report.multi) {
					report.bytes += uint64(fi.Size()) // #nosec G115 -- a file's size is never negative
					filesTotal++
				}
			},
			validate: validateReadableFile,
			empty: func(path string, info os.FileInfo) {
				if markSeenIfNeeded(seen, path, info, report.multi) {
					uniqueEmptyFiles++
				}
			},
			symlinkDir: func(path string) {
				if markLinkSeenIfNeeded(seenLinks, path, report.multi) {
					report.symlinkDirs++
				}
			},
		})
		if err != nil {
			return nil, fmt.Errorf("can't read everything in %s, so nothing was sent: %w", root.path, err)
		}
		report.emptyFiles += uniqueEmptyFiles
	}
	report.emptyFiles += directEmptyFiles

	if report.skipped != "" {
		skipped := notScannedRecord(roots[0].path, roots[0].info.Size())
		report.notScanned = append([]resultRecord{skipped}, report.notScanned...)
		slog.Debug("skipping file", "path", roots[0].path, "reason", report.skipped)
		return report, nil
	}
	if !report.folder && len(roots) == 1 && filesTotal == 0 {
		return report, nil
	}

	// Progress is measured in bytes handed to the transport rather than in files
	// completed, so that a single large file, or a directory of a few of them,
	// advances smoothly instead of flipping from 0 to 100%.
	name := filepath.Base(report.path)
	if report.multi {
		name = "paths"
	}
	tracker := newProgressTracker(ctx, report.folder, opts.async, filesTotal, report.bytes, name)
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
	var emptyFiles uint64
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
		var seenFeed, seenSkipped *fileSet
		if report.multi {
			seenFeed = newFileSet()
			seenSkipped = newFileSet()
		}
		for _, root := range roots {
			if !root.folder {
				if opts.ignoreHidden && root.hiddenAlias() {
					if opts.everyFile && markSeenIfNeeded(seenSkipped, root.walkPath, root.info, report.multi) {
						notScanned = append(notScanned, notScannedRecord(root.path, root.info.Size()))
					}
					continue
				}
				if root.info.Size() == 0 {
					if markSeenIfNeeded(seenFeed, root.walkPath, root.info, report.multi) {
						emptyFiles++
						if opts.everyFile {
							notScanned = append(notScanned, notScannedRecord(root.path, root.info.Size()))
						}
					}
					continue
				}
				if !markSeenIfNeeded(seenFeed, root.walkPath, root.info, report.multi) {
					continue
				}
				r := resultRecord{path: root.path}
				if root.info.Mode().IsRegular() {
					r.setSize(root.info.Size())
				}
				left(r, feedCtx.Err() == nil && feed.feedNamed(root.walkPath, root.path, int64(r.contentLength))) // #nosec G115 -- it was an int64
				continue
			}

			_, err := walkScanRoot(walkCtx, root, opts.ignoreHidden, walkHandlers{
				file: func(filePath string, fi os.FileInfo) {
					if !markSeenIfNeeded(seenFeed, filePath, fi, report.multi) {
						return
					}
					displayPath := root.displayPath(filePath)
					r := resultRecord{path: displayPath}
					if fi.Mode().IsRegular() {
						r.setSize(fi.Size())
					}
					left(r, feedCtx.Err() == nil && feed.feedNamed(filePath, displayPath, int64(r.contentLength))) // #nosec G115 -- it was an int64
				},
				empty: func(filePath string, info os.FileInfo) {
					if markSeenIfNeeded(seenFeed, filePath, info, report.multi) {
						emptyFiles++
						left(emptyRecord(root.displayPath(filePath)), false)
					}
				},
				// reported like any other file that can't be read
				unreadable: func(filePath string, readErr error) {
					if markSeenIfNeeded(seenFeed, filePath, nil, report.multi) {
						displayPath := root.displayPath(filePath)
						left(resultRecord{path: displayPath}, feedCtx.Err() == nil && feed.send(workItem{name: displayPath, path: filePath, err: readErr}))
					}
				},
			})
			if err != nil {
				report.walkRoot = root.path
				report.walkErr = fmt.Errorf("%s: %w", root.path, err)
				break
			}
		}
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
		report.emptyFiles = emptyFiles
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

func notScannedRecord(path string, size int64) resultRecord {
	r := emptyRecord(path)
	if size > 0 {
		r.contentLength = uint64(size) // #nosec G115 -- file sizes are never negative
	}
	return r
}

// fsWalker calls handler for every file under root that is worth sending for
// analysis, and reports how many empty files it skipped along the way. Empty
// content is rejected by the API with a 400, so uploading it only buys an error.
func fsWalker(root string, ignoreHidden bool, handler func(path string, info os.FileInfo)) (emptyFiles int, err error) {
	return walkFiles(context.Background(), root, ignoreHidden, walkHandlers{file: handler})
}

func walkScanRoot(ctx context.Context, root scanRoot, ignoreHidden bool, handle walkHandlers) (int, error) {
	if ignoreHidden && root.hiddenAlias() {
		return 0, nil
	}
	return walkFilesInternal(ctx, root.walkPath, ignoreHidden, false, handle)
}

// walkHandlers is what a walk calls for the files it comes across. All but file
// can be nil.
type walkHandlers struct {
	file       func(path string, info os.FileInfo)
	validate   func(path string, info os.FileInfo) error
	empty      func(path string, info os.FileInfo)
	symlinkDir func(path string)
	// unreadable gets the files that are in a folder but can't be looked at, for
	// example because they were deleted just then
	unreadable func(path string, err error)
}

// walkFiles is fsWalker for a walk that ends early when ctx is done.
func walkFiles(ctx context.Context, root string, ignoreHidden bool, handle walkHandlers) (emptyFiles int, err error) {
	return walkFilesInternal(ctx, root, ignoreHidden, true, handle)
}

func walkFilesInternal(ctx context.Context, root string, ignoreHidden, ignoreHiddenRoot bool, handle walkHandlers) (emptyFiles int, err error) {
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err != nil {
			return err
		}
		if ignoreHidden && (ignoreHiddenRoot || path != root) && strings.HasPrefix(filepath.Base(path), ".") {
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
			if handle.validate != nil {
				return fmt.Errorf("can't inspect %s: %w", path, err)
			}
			// a file we cannot stat is one we cannot size or open; the walk
			// carries on rather than failing the whole run over it
			slog.Debug("can't look at file", "path", path, "error", err)
			if handle.unreadable != nil {
				handle.unreadable(path, err)
			}
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			targetInfo, err := os.Stat(path)
			if err == nil && targetInfo.IsDir() {
				if handle.symlinkDir != nil {
					handle.symlinkDir(path)
				}
				return nil
			}
			if err != nil {
				if handle.validate != nil {
					return fmt.Errorf("can't follow file link %s: %w", path, err)
				}
				slog.Debug("can't follow file link", "path", path, "error", err)
				if handle.unreadable != nil {
					handle.unreadable(path, err)
				}
				return nil
			}
			info = targetInfo
		}
		if info.Size() == 0 {
			slog.Debug("ignoring empty file", "path", path)
			emptyFiles++
			if handle.empty != nil {
				handle.empty(path, info)
			}
			return nil
		}
		if handle.validate != nil {
			if err := handle.validate(path, info); err != nil {
				return err
			}
		}

		handle.file(path, info)
		return nil
	})
	return emptyFiles, err
}
