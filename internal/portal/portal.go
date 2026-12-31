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

// SignIn is what the portal answers to a code. Token is the only copy there is.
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

// RefusedError is the portal not accepting a code.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return "the sign-in was refused: " + e.Reason }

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

// Redeem trades a code for a sign-in. It is never repeated: a code that arrives
// twice ends the session it made.
func Redeem(ctx context.Context, code, verifier, returnTo string) (*SignIn, error) {
	status, body, err := post(ctx, "/cli/token", url.Values{"code": {code}, "code_verifier": {verifier}, "redirect_uri": {returnTo}})
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		var refused struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &refused)
		switch refused.Error {
		case "invalid_grant", "invalid_request", "access_denied":
			return nil, &RefusedError{refused.Error}
		}
		return nil, &StatusError{status}
	}
	var in SignIn
	if json.Unmarshal(body, &in) != nil || !strings.HasPrefix(string(in.Token), TokenPrefix) || in.Session == "" ||
		in.Expires.IsZero() || in.User.Email == "" || in.Account.ID == "" {
		return nil, errors.New("its answer isn't a sign-in")
	}
	return &in, nil
}

// SignOut ends the session of a token, or does nothing when it has ended.
func SignOut(ctx context.Context, token Secret) error {
	status, _, err := post(ctx, "/cli/logout", url.Values{"token": {string(token)}})
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return &StatusError{status}
	}
	return nil
}
