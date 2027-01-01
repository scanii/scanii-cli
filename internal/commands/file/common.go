package file

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
)

type resultRecord struct {
	path          string
	err           error
	contentType   string
	findings      []string
	checksum      string
	id            string
	sha256        string
	contentLength uint64
	// sized is set when contentLength is known
	sized        bool
	creationDate string
	metadata     map[string]string
	// pending is set on a file the API accepted but has not scanned yet, so that
	// having no findings is never read as being clean.
	pending bool
	// requestID identifies the API request that produced this record, and
	// timings is where its wall clock went.
	requestID string
	timings   client.Timings
}

// recordRequest carries the per-request diagnostics off the response. The
// request id is what support needs to look a request up on the server side, and
// it is logged for every request rather than only the ones that failed — but at
// debug level, since a directory run would otherwise log a line per file.
func (r *resultRecord) recordRequest(resp *client.Response) {
	r.requestID = resp.RequestID()
	r.timings = resp.Timings
	slog.Debug("processed file", "path", r.path, "status", resp.StatusCode, "request_id", r.requestID)
}

// setSize records the size of a file, when there is one to go by. Empty files
// are never sent, so zero stands for not known.
func (r *resultRecord) setSize(n int64) {
	if n > 0 {
		r.contentLength, r.sized = uint64(n), true
	}
}

// errNoID is a response that claims success without the id of the file, which
// leaves no way to ask for its result.
var errNoID = errors.New("the API did not return an ID for this file")

// errOutOfCredits is the API refusing a file because the account has no credits
// left, which every file after it would get too.
var errOutOfCredits = errors.New("this account is out of credits")

// fill copies what the API returned for a file into the record. A result only
// counts as scanned with both a checksum and a list of findings, an empty one
// when there is nothing to report: anything less is left pending, so that a
// missing field is never read as a clean file.
func (r *resultRecord) fill(pr *client.ProcessingResponse) {
	if pr == nil || pr.ID == nil || *pr.ID == "" {
		r.err = errNoID
		if pr != nil && pr.Error != nil && *pr.Error != "" {
			r.err = errors.New(*pr.Error)
		}
		return
	}
	r.id = *pr.ID
	if pr.ContentType != nil {
		r.contentType = *pr.ContentType
	}
	if pr.Checksum != nil {
		r.checksum = *pr.Checksum
	}
	if pr.Findings != nil {
		r.findings = *pr.Findings
	}
	if pr.ContentLength != nil && *pr.ContentLength >= 0 && *pr.ContentLength < 1<<63 {
		r.contentLength = uint64(*pr.ContentLength)
		r.sized = true
	}
	if pr.CreationDate != nil {
		r.creationDate = *pr.CreationDate
	}
	if pr.Metadata != nil {
		r.metadata = *pr.Metadata
	}
	if pr.Error != nil && *pr.Error != "" {
		r.err = errors.New(*pr.Error)
		return
	}
	r.pending = r.checksum == "" || pr.Findings == nil
}

// apiFailure is the API refusing a request about a file.
type apiFailure struct {
	reason    string
	requestID string
}

func (f *apiFailure) Error() string {
	if f.requestID == "" {
		return f.reason
	}
	return fmt.Sprintf("%s (request ID %s)", f.reason, f.requestID)
}

// apiError builds an error from a non-success API response, preferring the
// message the API returned over the bare status code: "File is too large" tells
// the caller what to do about it, "status 413" does not. The path is left out on
// purpose: every caller already knows which file it sent.
func apiError(status int, header http.Header, apiErr *client.ErrorResponse) error {
	reason := fmt.Sprintf("Scanii answered with an error, status %d", status)
	switch {
	case status == http.StatusUnauthorized:
		reason = "Scanii didn't accept this API key"
	case apiErr != nil && apiErr.Error != nil && *apiErr.Error != "":
		reason = *apiErr.Error
	}
	requestID := header.Get(client.RequestIDHeader)
	return &client.AnswerError{
		Err:       &apiFailure{reason: reason, requestID: requestID},
		Status:    status,
		RequestID: requestID,
		Reason:    reason,
	}
}

// extractMetadata parses the metadata string and returns a map of key/value pairs.
func extractMetadata(metadata string) map[string]string {
	result := make(map[string]string)
	if metadata == "" {
		return result
	}

	parts := strings.Split(metadata, ",")
	for _, p := range parts {
		kv := strings.Split(p, "=")
		if len(kv) != 2 {
			slog.Warn("invalid metadata entry", "entry", p)
			continue
		}
		result[strings.TrimSpace(kv[0])] = strings.TrimSpace(kv[1])
	}
	return result
}

// retrieveHint is the command that gets the result of a scan started with the
// named profile: the result is only there for the account that asked for it.
func retrieveHint(profileName, id string) string {
	return profile.CommandFor(profileName, "files retrieve "+id)
}

// statusError explains an answer with an unexpected status, and says what to do
// about a refused key or an account without credits.
func statusError(resp *client.Response, profileName string) error {
	if err := profile.SignInRefused(resp, profileName); err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.OutOfCredits() {
		return profile.CheckStatus(resp, http.StatusOK, profileName)
	}
	return apiError(resp.StatusCode, resp.Header, &client.ErrorResponse{Error: &resp.Reason})
}
