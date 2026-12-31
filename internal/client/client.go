package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
)

// RequestEditorFn is a callback for modifying requests before sending.
type RequestEditorFn func(ctx context.Context, req *http.Request) error

// ClientOption allows setting custom parameters during construction.
type ClientOption func(*Client) error

// Client is a hand-written HTTP client for the Scanii v2.2 API.
type Client struct {
	baseURL    string
	httpClient *http.Client
	editors    []RequestEditorFn
	signedInTo string
	answered   func(*Response)
}

// New creates a new Client with the given base URL and options.
func New(baseURL string, opts ...ClientOption) (*Client, error) {
	c := &Client{
		baseURL:    strings.TrimSuffix(baseURL, "/"),
		httpClient: &http.Client{},
	}
	for _, o := range opts {
		if err := o(c); err != nil {
			return nil, err
		}
	}
	hc := *c.httpClient // the caller's own client keeps its policy
	if hc.CheckRedirect == nil {
		hc.CheckRedirect = readsOnly
	}
	if c.signedInTo != "" {
		hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	c.httpClient = &hc
	return c, nil
}

// WithHTTPClient sets a custom *http.Client.
func WithHTTPClient(hc *http.Client) ClientOption {
	return func(c *Client) error {
		c.httpClient = hc
		return nil
	}
}

// WithRequestEditorFn adds a request editor callback.
func WithRequestEditorFn(fn RequestEditorFn) ClientOption {
	return func(c *Client) error {
		c.editors = append(c.editors, fn)
		return nil
	}
}

// WithSignIn is for requests with the token of a sign-in to an account, which
// only ever goes to the address the client was made for. Each answer goes to
// answered, from any goroutine.
func WithSignIn(account string, answered func(*Response)) ClientOption {
	return func(c *Client) error {
		c.signedInTo, c.answered = account, answered
		return nil
	}
}

// RequestIDHeader carries the API's identifier for a single request, which is
// what support needs to look one up on the server side.
const RequestIDHeader = "X-Scanii-Request-Id"

// Response is the base response containing HTTP metadata.
type Response struct {
	StatusCode int
	Header     http.Header
	// Timings is the wall-clock breakdown of the exchange that produced this
	// response.
	Timings Timings
	// Reason is why the API refused the request, in its own words, or empty when
	// it did not say.
	Reason string
	// Code is why the API refused a sign-in, for programs.
	Code string
	// SignedInTo is the account of the sign-in the request was made with, or empty
	// for one with an API key.
	SignedInTo string
}

// OutOfCredits reports whether the API refused the request because the account
// has no credits left. An inactive key gets the same status, so only the text
// tells them apart.
func (r *Response) OutOfCredits() bool {
	return r.StatusCode == http.StatusForbidden && strings.Contains(strings.ToLower(r.Reason), "out of credits")
}

// SignInEnded reports whether the API said that the sign-in is over. No other
// refusal means that, and neither does an answer from something in between.
func (r *Response) SignInEnded() bool {
	return r.SignedInTo != "" && (r.StatusCode == http.StatusUnauthorized && (r.Code == "unknown_token" || r.Code == "invalid_token") ||
		r.StatusCode == http.StatusForbidden && r.Code == "signed_out")
}

// RequestID returns the API's identifier for the request, or an empty string if
// the response carried none.
func (r *Response) RequestID() string {
	return r.Header.Get(RequestIDHeader)
}

// AnswerError is an error that comes from an answer of the API. It keeps the
// status and the request ID, for output that sets them apart from the reason.
type AnswerError struct {
	Err       error
	Status    int
	RequestID string
	// Reason is Err without the status and the request ID, or empty when Err
	// does not repeat them.
	Reason string
}

func (e *AnswerError) Error() string { return e.Err.Error() }

func (e *AnswerError) Unwrap() error { return e.Err }

// Explain ties err to the answer that caused it.
func (r *Response) Explain(err error, reason string) error {
	return &AnswerError{Err: err, Status: r.StatusCode, RequestID: r.RequestID(), Reason: reason}
}

// PingResult is the response from the ping endpoint.
type PingResult struct {
	Response
	Message string `json:"message"`
	Key     string `json:"key"`
}

// AccountResult is the response from the account endpoint.
type AccountResult struct {
	Response
	Account *AccountInfo
}

// ProcessFileResult is the response from the synchronous file processing endpoint.
type ProcessFileResult struct {
	Response
	Result *ProcessingResponse
	Error  *ErrorResponse
}

// ProcessFileAsyncResult is the response from the async file processing endpoint.
type ProcessFileAsyncResult struct {
	Response
	Pending *ProcessingPendingResponse
	Error   *ErrorResponse
}

// ProcessFileFetchResult is the response from the file fetch endpoint.
type ProcessFileFetchResult struct {
	Response
	Pending *ProcessingPendingResponse
	Error   *ErrorResponse
}

// RetrieveFileResult is the response from the file retrieve endpoint.
type RetrieveFileResult struct {
	Response
	Result *ProcessingResponse
}

// RetrieveTraceResult is the response from the trace retrieve endpoint.
type RetrieveTraceResult struct {
	Response
	Trace *TraceResponse
	Error *ErrorResponse
}

// DeleteFileResult is the response from the file delete endpoint.
type DeleteFileResult struct {
	Response
}

// DeleteFileTraceResult is the response from the trace delete endpoint.
type DeleteFileTraceResult struct {
	Response
}

// CreateTokenResult is the response from the create token endpoint.
type CreateTokenResult struct {
	Response
	Token *AuthToken
}

// RetrieveTokenResult is the response from the retrieve token endpoint.
type RetrieveTokenResult struct {
	Response
	Token *AuthToken
}

// idPath builds the path of one resource. The ID is escaped, so that whatever it
// holds can only ever name a resource of that kind: "../../files/x" is an unknown
// token and not a file.
func idPath(collection, id, suffix string) (string, error) {
	// escaping leaves dots alone, and the others would address the collection
	switch id {
	case "", ".", "..":
		return "", fmt.Errorf("%q is not a valid ID", id)
	}
	return collection + url.PathEscape(id) + suffix, nil
}

// readsOnly follows redirects for reads only. Repeating a DELETE somewhere
// else would report on a resource that nobody asked to delete.
func readsOnly(req *http.Request, via []*http.Request) error {
	if via[0].Method != http.MethodGet {
		return http.ErrUseLastResponse
	}
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}

// do executes an HTTP request and returns the response metadata and body bytes.
// Every exchange is timed, so that callers which care about where the wall clock
// went can read it off the response.
func (c *Client) do(ctx context.Context, method, path, contentType string, body io.Reader) (*Response, []byte, error) {
	var t tracer
	ctx = httptrace.WithClientTrace(ctx, t.trace())

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, nil, fmt.Errorf("creating request: %w", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for _, editor := range c.editors {
		if err := editor(ctx, req); err != nil {
			return nil, nil, fmt.Errorf("applying request editor: %w", err)
		}
	}
	t.begin()
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	data, readErr := io.ReadAll(resp.Body)
	t.bodyRead()
	r := &Response{StatusCode: resp.StatusCode, Header: resp.Header, Timings: t.result(), SignedInTo: c.signedInTo}
	if readErr != nil {
		return r, nil, fmt.Errorf("reading response body: %w", readErr)
	}
	if r.StatusCode >= http.StatusBadRequest {
		var er ErrorResponse
		if json.Unmarshal(data, &er) == nil {
			r.Code = er.Code
			if er.Error != nil {
				r.Reason = *er.Error
			}
		}
	}
	if c.answered != nil {
		c.answered(r)
	}
	return r, data, nil
}

// Ping validates API credentials.
func (c *Client) Ping(ctx context.Context) (*PingResult, error) {
	resp, body, err := c.do(ctx, http.MethodGet, "/ping", "", nil)
	if err != nil {
		return nil, err
	}
	result := &PingResult{Response: *resp}
	if resp.StatusCode == http.StatusOK && len(body) > 0 {
		_ = json.Unmarshal(body, result)
	}
	return result, nil
}

// Account retrieves account information.
func (c *Client) Account(ctx context.Context) (*AccountResult, error) {
	resp, body, err := c.do(ctx, http.MethodGet, "/account.json", "", nil)
	if err != nil {
		return nil, err
	}
	result := &AccountResult{Response: *resp}
	if resp.StatusCode == http.StatusOK && len(body) > 0 {
		var info AccountInfo
		if err := json.Unmarshal(body, &info); err != nil {
			return nil, fmt.Errorf("parsing account response: %w", err)
		}
		result.Account = &info
	}
	return result, nil
}

// ProcessFile processes a file synchronously.
func (c *Client) ProcessFile(ctx context.Context, contentType string, body io.Reader) (*ProcessFileResult, error) {
	resp, respBody, err := c.do(ctx, http.MethodPost, "/files", contentType, body)
	if err != nil {
		return nil, err
	}
	result := &ProcessFileResult{Response: *resp}
	if len(respBody) > 0 {
		switch {
		case resp.StatusCode == http.StatusCreated:
			var pr ProcessingResponse
			if err := json.Unmarshal(respBody, &pr); err != nil {
				return nil, fmt.Errorf("parsing process file response: %w", err)
			}
			result.Result = &pr
		case resp.StatusCode >= 400:
			var er ErrorResponse
			if err := json.Unmarshal(respBody, &er); err == nil {
				result.Error = &er
			}
		}
	}
	return result, nil
}

// ProcessFileAsync processes a file asynchronously.
func (c *Client) ProcessFileAsync(ctx context.Context, contentType string, body io.Reader) (*ProcessFileAsyncResult, error) {
	resp, respBody, err := c.do(ctx, http.MethodPost, "/files/async", contentType, body)
	if err != nil {
		return nil, err
	}
	result := &ProcessFileAsyncResult{Response: *resp}
	if len(respBody) > 0 {
		switch {
		case resp.StatusCode == http.StatusAccepted:
			var pr ProcessingPendingResponse
			if err := json.Unmarshal(respBody, &pr); err != nil {
				return nil, fmt.Errorf("parsing async response: %w", err)
			}
			result.Pending = &pr
		case resp.StatusCode >= 400:
			var er ErrorResponse
			if err := json.Unmarshal(respBody, &er); err == nil {
				result.Error = &er
			}
		}
	}
	return result, nil
}

// ProcessFileFetch submits a URL for asynchronous processing.
func (c *Client) ProcessFileFetch(ctx context.Context, contentType string, body io.Reader) (*ProcessFileFetchResult, error) {
	resp, respBody, err := c.do(ctx, http.MethodPost, "/files/fetch", contentType, body)
	if err != nil {
		return nil, err
	}
	result := &ProcessFileFetchResult{Response: *resp}
	if len(respBody) > 0 {
		switch {
		case resp.StatusCode == http.StatusAccepted:
			var pr ProcessingPendingResponse
			if err := json.Unmarshal(respBody, &pr); err != nil {
				return nil, fmt.Errorf("parsing fetch response: %w", err)
			}
			result.Pending = &pr
		case resp.StatusCode >= 400:
			var er ErrorResponse
			if err := json.Unmarshal(respBody, &er); err == nil {
				result.Error = &er
			}
		}
	}
	return result, nil
}

// RetrieveFile retrieves a previously processed file result.
func (c *Client) RetrieveFile(ctx context.Context, id string) (*RetrieveFileResult, error) {
	path, err := idPath("/files/", id, "")
	if err != nil {
		return nil, err
	}
	resp, body, err := c.do(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return nil, err
	}
	result := &RetrieveFileResult{Response: *resp}
	if resp.StatusCode == http.StatusOK && len(body) > 0 {
		var pr ProcessingResponse
		if err := json.Unmarshal(body, &pr); err != nil {
			return nil, fmt.Errorf("parsing retrieve file response: %w", err)
		}
		result.Result = &pr
	}
	return result, nil
}

// DeleteFile hard-deletes a previously processed file result.
func (c *Client) DeleteFile(ctx context.Context, id string) (*DeleteFileResult, error) {
	path, err := idPath("/files/", id, "")
	if err != nil {
		return nil, err
	}
	resp, _, err := c.do(ctx, http.MethodDelete, path, "", nil)
	if err != nil {
		return nil, err
	}
	return &DeleteFileResult{Response: *resp}, nil
}

// DeleteFileTrace deletes the processing trace for a previously processed file.
func (c *Client) DeleteFileTrace(ctx context.Context, id string) (*DeleteFileTraceResult, error) {
	path, err := idPath("/files/", id, "/trace")
	if err != nil {
		return nil, err
	}
	resp, _, err := c.do(ctx, http.MethodDelete, path, "", nil)
	if err != nil {
		return nil, err
	}
	return &DeleteFileTraceResult{Response: *resp}, nil
}

// RetrieveTrace retrieves the processing trace for a previously processed file.
func (c *Client) RetrieveTrace(ctx context.Context, id string) (*RetrieveTraceResult, error) {
	path, err := idPath("/files/", id, "/trace")
	if err != nil {
		return nil, err
	}
	resp, body, err := c.do(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return nil, err
	}
	result := &RetrieveTraceResult{Response: *resp}
	if len(body) > 0 {
		switch {
		case resp.StatusCode == http.StatusOK:
			var tr TraceResponse
			if err := json.Unmarshal(body, &tr); err != nil {
				return nil, fmt.Errorf("parsing retrieve trace response: %w", err)
			}
			result.Trace = &tr
		case resp.StatusCode >= 400:
			var er ErrorResponse
			if err := json.Unmarshal(body, &er); err == nil {
				result.Error = &er
			}
		}
	}
	return result, nil
}

// CreateToken creates a temporary authentication token.
func (c *Client) CreateToken(ctx context.Context, contentType string, body io.Reader) (*CreateTokenResult, error) {
	resp, respBody, err := c.do(ctx, http.MethodPost, "/auth/tokens", contentType, body)
	if err != nil {
		return nil, err
	}
	result := &CreateTokenResult{Response: *resp}
	if resp.StatusCode == http.StatusCreated && len(respBody) > 0 {
		var token AuthToken
		if err := json.Unmarshal(respBody, &token); err != nil {
			return nil, fmt.Errorf("parsing create token response: %w", err)
		}
		result.Token = &token
	}
	return result, nil
}

// RetrieveToken retrieves an existing authentication token.
func (c *Client) RetrieveToken(ctx context.Context, id string) (*RetrieveTokenResult, error) {
	path, err := idPath("/auth/tokens/", id, "")
	if err != nil {
		return nil, err
	}
	resp, body, err := c.do(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return nil, err
	}
	result := &RetrieveTokenResult{Response: *resp}
	if resp.StatusCode == http.StatusOK && len(body) > 0 {
		var token AuthToken
		if err := json.Unmarshal(body, &token); err != nil {
			return nil, fmt.Errorf("parsing retrieve token response: %w", err)
		}
		result.Token = &token
	}
	return result, nil
}

// DeleteToken deletes an authentication token.
func (c *Client) DeleteToken(ctx context.Context, id string) (*Response, error) {
	path, err := idPath("/auth/tokens/", id, "")
	if err != nil {
		return nil, err
	}
	resp, _, err := c.do(ctx, http.MethodDelete, path, "", nil)
	if err != nil {
		return nil, err
	}
	return resp, nil
}
