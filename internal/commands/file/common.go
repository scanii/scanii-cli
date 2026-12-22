package file

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

type resultRecord struct {
	path          string
	err           error
	contentType   string
	findings      []string
	checksum      string
	id            string
	location      string
	contentLength uint64
	creationDate  string
	metadata      map[string]string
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

// errNoID is a response that claims success without the id of the file, which
// leaves no way to ask for its result.
var errNoID = errors.New("the API did not return an id for this file")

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
	if pr.ContentLength != nil {
		r.contentLength = uint64(*pr.ContentLength)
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

// apiError builds an error from a non-success API response, preferring the
// message the API returned over the bare status code — "status 413: File is too
// large" tells the caller what to do about it, "status code 413" does not. The
// path is left out on purpose: every caller already knows which file it sent.
func apiError(status int, header http.Header, apiErr *client.ErrorResponse) error {
	msg := fmt.Sprintf("status %d", status)
	if apiErr != nil && apiErr.Error != nil && *apiErr.Error != "" {
		msg = fmt.Sprintf("%s: %s", msg, *apiErr.Error)
	}
	if id := header.Get(client.RequestIDHeader); id != "" {
		msg = fmt.Sprintf("%s (request id %s)", msg, id)
	}
	return errors.New(msg)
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
	if profileName == profile.DefaultProfileName {
		return "sc files retrieve " + id
	}
	return fmt.Sprintf("sc -p %s files retrieve %s", profileName, id)
}

func printFileResult(result *resultRecord) {
	if result.path != "" {
		terminal.Title(fmt.Sprintf("%s:", result.path))
	}

	if result.err != nil {
		terminal.KeyValue("error:", result.err.Error())
		return
	}

	terminal.KeyValue("id:", result.id)

	if result.checksum != "" {
		terminal.KeyValue("checksum/sha1:", result.checksum)
	}

	if result.location != "" {
		terminal.KeyValue("location:", result.location)
	}

	if result.contentType != "" {
		terminal.KeyValue("content type:", result.contentType)
	}

	if result.contentLength != 0 {
		terminal.KeyValueW("content length:", terminal.FormatBytes(result.contentLength), 16)
	}

	if result.creationDate != "" {
		terminal.KeyValueW("creation date:", terminal.FormatTime(result.creationDate), 16)
	}

	switch {
	case result.pending:
		terminal.KeyValue("status:", "waiting for the scan to finish")
	case len(result.findings) > 0:
		terminal.KeyValue("findings:", strings.Join(result.findings, ","))
	default:
		terminal.KeyValue("findings:", "none")
	}

	if len(result.metadata) > 0 {
		fmt.Println("  metadata:")
		for k, v := range result.metadata {
			fmt.Printf("    %s → %s\n", k, v)
		}
	} else {
		terminal.KeyValue("metadata:", "none")
	}
}
