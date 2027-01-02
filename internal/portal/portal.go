// Package portal is the part of www.scanii.com that sc talks to for sign-ins.
package portal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/buildinfo"
	"github.com/uvasoftware/scanii-cli/internal/hosts"
)

// TokenPrefix starts the token of every sign-in.
const TokenPrefix = "scut_"

const maxAnswer = 64 << 10

// Secret is a token, which must never be printed by accident.
type Secret string

func (Secret) String() string   { return "(hidden)" }
func (Secret) GoString() string { return "(hidden)" }

// SignIn is what the portal answers to an approved code. Token is the only copy there is.
type SignIn struct {
	Token   Secret    `json:"token"`
	Session string    `json:"session"`
	Expires time.Time `json:"expires"`
	User    struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"user"`
	Account struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"account"`
}

// RefusedError is the portal not giving a sign-in for a code.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return "the sign-in was refused: " + e.Reason }

// DeniedError is a sign-in the person canceled, or may not have.
type DeniedError struct {
	// Reason is canceled, no_access, not_available or two_factor_required,
	// and Account names the account of the last one, which may be blank.
	Reason, Account string
}

func (e *DeniedError) Error() string { return "the sign-in was denied: " + e.Reason }

var (
	// ErrPending is a sign-in nobody has answered yet, and ErrSlowDown one
	// asked about too often.
	ErrPending  = errors.New("not approved yet")
	ErrSlowDown = errors.New("asked too often")
	// ErrExpired is a code that ran out of time.
	ErrExpired = errors.New("the code expired")
)

// StatusError is any other answer that isn't a sign-in.
type StatusError struct{ Status int }

func (e *StatusError) Error() string { return fmt.Sprintf("status %d", e.Status) }

var httpClient = &http.Client{
	Timeout: 30 * time.Second,
	// a code or a token goes to the portal and nowhere it points to
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func post(ctx context.Context, path string, form url.Values) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hosts.Portal+path, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", buildinfo.UserAgent())
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	return resp.StatusCode, body, err
}

// Code is what starts a sign-in: the person types UserCode at /device, while
// sc asks for the answer with DeviceCode.
type Code struct {
	DeviceCode Secret `json:"device_code"`
	UserCode   string `json:"user_code"`
	// ExpiresIn and Interval are in seconds.
	ExpiresIn int `json:"expires_in"`
	Interval  int `json:"interval"`
}

// client is the name the portal knows sc by.
const client = "scanii-cli"

// RequestCode asks for a code (RFC 8628). account is the ID of the only
// account to offer, or blank.
func RequestCode(ctx context.Context, account string) (*Code, error) {
	form := url.Values{"client_id": {client}}
	if account != "" {
		form.Set("account", account)
	}
	status, body, err := post(ctx, "/device/code", form)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, &StatusError{status}
	}
	var code Code
	if json.Unmarshal(body, &code) != nil || code.DeviceCode == "" || code.UserCode == "" {
		return nil, errors.New("its answer isn't a code")
	}
	return &code, nil
}

// Collect asks whether the person has approved the code, and answers with the
// sign-in once they have. Besides ErrPending and ErrSlowDown, an error that
// isn't a DeniedError, ErrExpired or a RefusedError may pass: ask again.
func Collect(ctx context.Context, device Secret) (*SignIn, error) {
	status, body, err := post(ctx, "/device/token", url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {string(device)}, "client_id": {client},
	})
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		var refused struct {
			Error   string `json:"error"`
			Reason  string `json:"reason"`
			Account string `json:"account_name"`
		}
		_ = json.Unmarshal(body, &refused)
		switch refused.Error {
		case "authorization_pending":
			return nil, ErrPending
		case "slow_down", "too_many_requests":
			return nil, ErrSlowDown
		case "access_denied":
			return nil, &DeniedError{refused.Reason, refused.Account}
		case "expired_token":
			return nil, ErrExpired
		case "invalid_grant", "invalid_request":
			return nil, &RefusedError{refused.Error}
		}
		return nil, &StatusError{status}
	}
	var in SignIn
	if json.Unmarshal(body, &in) != nil || !strings.HasPrefix(string(in.Token), TokenPrefix) || in.Session == "" ||
		in.Expires.IsZero() || in.User.Email == "" || in.Account.ID == "" {
		// the portal gives a sign-in once, so asking again gets nothing
		return nil, &RefusedError{"its answer isn't a sign-in"}
	}
	return &in, nil
}

// SignOut ends the session of a token, or does nothing when it has ended.
func SignOut(ctx context.Context, token Secret) error {
	status, _, err := post(ctx, "/device/logout", url.Values{"token": {string(token)}})
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return &StatusError{status}
	}
	return nil
}
