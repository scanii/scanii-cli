package file

import (
	"bytes"
	"context"
	sha1hash "crypto/sha1" //nolint:gosec
	sha256hash "crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"sync/atomic"

	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"golang.org/x/sync/errgroup"
)

type service struct {
	client *client.Client
	// profile is the name of the profile, for what to do about a refusal
	profile string
}

// refused is why the API didn't take a file.
func (s *service) refused(resp *client.Response, apiErr *client.ErrorResponse) error {
	if err := profile.SignInRefused(resp, s.profile); err != nil {
		return err
	}
	return apiError(resp.StatusCode, resp.Header, apiErr)
}

// newService returns a service whose client pools enough connections for
// maxConcurrency requests in flight at once.
func newService(p *profile.Profile, maxConcurrency int) (*service, error) {

	c, err := p.Client(profile.WithMaxConcurrency(maxConcurrency))
	if err != nil {
		return nil, err
	}
	return &service{client: c, profile: p.Name()}, nil
}

type consumer func(record resultRecord)

// processOptions carries the per-run settings for service.process.
type processOptions struct {
	maxConcurrency int
	callback       string
	async          bool
	metadata       map[string]string
	// sha256 asks for the SHA-256 of every file, which the API does not return
	sha256 bool
	// onBytes, when set, is called with the number of file bytes handed to the
	// HTTP transport. It is called from one goroutine per in-flight file.
	onBytes func(n uint64)
}

// progressReader reports bytes as they are read. The request body is an io.Pipe
// drained by the HTTP transport, so a read only advances once the previous chunk
// has been written to the wire — which makes this an upload progress signal
// rather than a read-ahead count.
type progressReader struct {
	reader  io.Reader
	onBytes func(n uint64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.reader.Read(b)
	if n > 0 {
		p.onBytes(uint64(n)) //nolint:gosec
	}
	return n, err
}

func (s *service) retrieve(ctx context.Context, id string) (*resultRecord, error) {
	resp, err := s.client.RetrieveFile(ctx, id)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, nil
	}

	r := &resultRecord{}
	r.fill(resp.Result)
	return r, nil
}

// process is the main function that processes the files in the stream
// Once the API says that the account is out of credits, no other file is sent: the ones already on their way are waited for,
// and the rest of the stream is only reported to the consumer, with errOutOfCredits.
// an error is returned only in catastrophic situations, individual file errors are recorded in the resultRecord and passed to the consumer for handling
func (s *service) process(ctx context.Context, stream chan workItem, opts processOptions, consumer consumer) error {

	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(opts.maxConcurrency)
	pace := newPace(opts.maxConcurrency)
	var outOfCredits atomic.Bool

	for item := range stream {
		g.Go(func() error {
			defer item.finish()

			path := item.name
			r := resultRecord{path: path}
			r.setSize(item.size)

			if outOfCredits.Load() {
				r.err = errOutOfCredits
				consumer(r)
				return nil
			}

			// an item that already failed upstream, an archive that would not open,
			// has nothing to upload; it is reported like any other failed file
			if item.err != nil {
				slog.Debug("could not prepare file", "path", path, "error", item.err.Error())
				r.err = item.err
				consumer(r)
				return nil
			}

			opts := opts
			onBytes := countOnce(opts.onBytes)
			for attempt := 1; ; attempt++ {
				if err := pace.start(ctx); err != nil {
					r.err = err
					break
				}
				if outOfCredits.Load() {
					pace.end(false)
					r.err = errOutOfCredits
					break
				}
				opts.onBytes = onBytes()
				sent, limited := s.send(ctx, item, r, opts)
				if errors.Is(sent.err, errOutOfCredits) {
					outOfCredits.Store(true) // before another file gets its turn
				}
				if limited == nil {
					pace.end(sent.err == nil)
				} else if pace.refused(limited, attempt) {
					slog.Debug("too many requests, trying again", "path", path)
					continue
				}
				r = sent
				break
			}
			consumer(r)
			return nil
		})

	}
	err := g.Wait()
	if err != nil {
		return err
	}
	return nil
}

// send uploads one file. The answer is there too when it was that there are too
// many requests, so that the file can be sent again.
func (s *service) send(ctx context.Context, item workItem, r resultRecord, opts processOptions) (_ resultRecord, limited *client.Response) {
	path := item.name
	var src io.ReadCloser
	if item.path != "" {
		fd, err := os.Open(item.path) // #nosec G304 -- a file the user asked sc to scan
		if err != nil {
			slog.Debug("could not open file", "path", path, "error", err.Error())
			r.err = err
			return r, nil
		}
		src = fd
		// the walk does not follow links, opening does
		if st, err := fd.Stat(); err == nil && st.Mode().IsRegular() {
			r.setSize(st.Size())
		}
	} else {
		src = io.NopCloser(bytes.NewReader(item.data))
	}

	metadata := item.mergeMetadata(opts.metadata)
	r.metadata = metadata

	type writerResult struct {
		sha1   string
		sha256 string
		err    error
	}

	pipeReader, pipeWriter := io.Pipe()
	mpb := multipart.NewWriter(pipeWriter)
	contentType := mpb.FormDataContentType()
	writeDone := make(chan writerResult, 1)

	go func() {
		defer close(writeDone)
		defer func() { _ = src.Close() }()

		sha1 := sha1hash.New() //nolint:gosec
		sha256 := sha256hash.New()
		fdAndShaReader := io.TeeReader(src, sha1)
		if opts.sha256 {
			fdAndShaReader = io.TeeReader(fdAndShaReader, sha256)
		}
		// bytes held in memory were counted when their archive was opened
		if opts.onBytes != nil && item.path != "" {
			fdAndShaReader = &progressReader{reader: fdAndShaReader, onBytes: opts.onBytes}
		}

		sendErr := func(prefix string, err error) {
			_ = pipeWriter.CloseWithError(err)
			writeDone <- writerResult{err: fmt.Errorf("%s: %w", prefix, err)}
		}

		filePartWriter, err := mpb.CreateFormFile("file", item.uploadName())
		if err != nil {
			sendErr("create form file", err)
			return
		}

		if _, err = io.Copy(filePartWriter, fdAndShaReader); err != nil {
			sendErr("copy file", err)
			return
		}

		for k, v := range metadata {
			if err = mpb.WriteField(fmt.Sprintf("metadata[%s]", k), v); err != nil {
				sendErr("write metadata", err)
				return
			}
		}

		if opts.callback != "" {
			if err = mpb.WriteField("callback", opts.callback); err != nil {
				sendErr("write callback", err)
				return
			}
		}

		if err = mpb.Close(); err != nil {
			sendErr("close multipart writer", err)
			return
		}

		if err = pipeWriter.Close(); err != nil {
			writeDone <- writerResult{err: fmt.Errorf("close pipe writer: %w", err)}
			return
		}

		res := writerResult{sha1: fmt.Sprintf("%x", sha1.Sum(nil))}
		if opts.sha256 {
			res.sha256 = fmt.Sprintf("%x", sha256.Sum(nil))
		}
		writeDone <- res
	}()

	waitForWriter := func() writerResult {
		res, ok := <-writeDone
		if !ok {
			return writerResult{}
		}
		return res
	}

	handleWriterError := func(res writerResult) bool {
		if res.err == nil {
			return false
		}
		slog.Debug("could not build multipart payload", "path", path, "error", res.err.Error())
		r.err = res.err
		return true
	}

	if opts.async {
		result, err := s.client.ProcessFileAsync(ctx, contentType, pipeReader)
		if err != nil {
			_ = pipeWriter.CloseWithError(err)
			// a request that fails closes the pipe: only a file that
			// could not be read is a reason of its own
			writeRes := waitForWriter()
			if !errors.Is(writeRes.err, io.ErrClosedPipe) && !errors.Is(writeRes.err, err) && handleWriterError(writeRes) {
				return r, nil
			}
			slog.Debug("could not process file", "path", path, "error", err.Error())
			r.err = profile.Unreachable(err)
			return r, nil
		}

		// the API can refuse a file before all of it was sent, and then
		// its answer is the reason and not the upload it cut short
		writeRes := waitForWriter()
		if result.StatusCode == http.StatusAccepted && handleWriterError(writeRes) {
			return r, nil
		}

		r.recordRequest(&result.Response)
		if result.StatusCode == http.StatusTooManyRequests {
			limited = &result.Response
		}

		if result.OutOfCredits() {
			r.err = result.Explain(errOutOfCredits, "")
		} else if result.StatusCode != http.StatusAccepted {
			r.err = s.refused(&result.Response, result.Error)
			slog.Debug("api error processing file", "path", path, "status", result.StatusCode, "error", r.err.Error())
		} else if result.Pending == nil || result.Pending.ID == nil || *result.Pending.ID == "" {
			r.err = errNoID
		} else {
			r.id = *result.Pending.ID
			r.pending = true
			r.sha256 = writeRes.sha256
		}

	} else {
		result, localErr := s.client.ProcessFile(ctx, contentType, pipeReader)
		if localErr != nil {
			_ = pipeWriter.CloseWithError(localErr)
			// a request that fails closes the pipe: only a file that
			// could not be read is a reason of its own
			writeRes := waitForWriter()
			if !errors.Is(writeRes.err, io.ErrClosedPipe) && !errors.Is(writeRes.err, localErr) && handleWriterError(writeRes) {
				return r, nil
			}
			slog.Debug("could not process file", "path", path, "error", localErr.Error())
			r.err = profile.Unreachable(localErr)
			return r, nil
		}

		// as above, the answer to a refused file is the reason
		writeRes := waitForWriter()
		if result.StatusCode == http.StatusCreated && handleWriterError(writeRes) {
			return r, nil
		}

		r.recordRequest(&result.Response)
		if result.StatusCode == http.StatusTooManyRequests {
			limited = &result.Response
		}

		calculatedSha1 := writeRes.sha1
		slog.Debug("calculated sha1", "sha1", calculatedSha1)

		slog.Debug("response", "status", result.StatusCode)

		if result.OutOfCredits() {
			r.err = result.Explain(errOutOfCredits, "")
		} else if result.StatusCode != http.StatusCreated {
			// there is no result to check the checksum against, and the
			// error the API returned is the one worth reporting
			r.err = s.refused(&result.Response, result.Error)
			slog.Debug("api error processing file", "path", path, "status", result.StatusCode, "error", r.err.Error())
			slog.Debug("skipping checksum verification, the api returned an error", "path", path)
		} else {
			r.fill(result.Result)
			if r.pending {
				// a synchronous scan has nothing left to wait for
				r.pending = false
				r.err = errors.New("the API did not return a scan result for this file")
			}
			if r.err != nil {
				return r, nil
			}

			switch {
			case calculatedSha1 == "":
				slog.Warn("no locally calculated checksum, skipping verification", "path", path)
			case r.checksum != calculatedSha1:
				slog.Debug("checksum mismatch", "path", path, "expected", calculatedSha1, "actual", r.checksum)
				r.err = fmt.Errorf("checksum mismatch, expected %s, actual %s", calculatedSha1, r.checksum)
			default:
				slog.Debug("checksum verified", "expected", calculatedSha1, "actual", r.checksum)
			}
			if r.err == nil {
				r.sha256 = writeRes.sha256
			}
		}

	}
	return r, limited
}
