package profile

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/hosts"
	"github.com/uvasoftware/scanii-cli/internal/passwords"
	"github.com/uvasoftware/scanii-cli/internal/portal"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// SignIn is a person signed in with "sc login", in place of an API key.
type SignIn struct {
	Region      string      `json:"region"`
	Name        string      `json:"name"`
	Email       string      `json:"email"`
	AccountID   string      `json:"accountId"`
	AccountName string      `json:"accountName"`
	Session     string      `json:"session"`
	Token       StoredToken `json:"token"`
	// EndedAt is when Scanii said that the sign-in is over, or zero.
	EndedAt time.Time `json:"endedAt,omitzero"`
}

// StoredToken says where a token is: in the password store under Entry, or right
// here when the computer has none or the person chose the file.
type StoredToken struct {
	Entry   string        `json:"entry,omitempty"`
	Secret  portal.Secret `json:"secret,omitempty"`
	Expires time.Time     `json:"expires"`
}

const (
	// checkTimeout is how long "sc login" waits to hear if a sign-in has ended.
	checkTimeout = 3 * time.Second
	// longestSignIn is how long a token can live, for an entry that sc never got
	// to fill in.
	longestSignIn = 30 * 24 * time.Hour
	// tidyAgain keeps commands from waiting for a portal that is down each time.
	tidyAgain   = time.Hour
	tidyTimeout = 5 * time.Second
	// SignOutTimeout leaves a person the time to unlock their password store.
	SignOutTimeout = 70 * time.Second
	// reserved fills an entry until there is a token for it.
	reserved = "reserved"
)

// InFile reports whether the token is in the profile file.
func (t StoredToken) InFile() bool { return t.Entry == "" }

func (t StoredToken) read(ctx context.Context) (portal.Secret, error) {
	if t.InFile() {
		return t.Secret, nil
	}
	secret, err := passwords.Get(ctx, t.Entry)
	return portal.Secret(secret), err
}

// end signs the token out, wherever it is, and leaves nothing of it.
func (t StoredToken) end(ctx context.Context) error {
	token, err := t.read(ctx)
	if errors.Is(err, passwords.ErrMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	if strings.HasPrefix(string(token), portal.TokenPrefix) && time.Now().Before(t.Expires) {
		if err := portal.SignOut(ctx, token); err != nil {
			return err
		}
	}
	if t.InFile() {
		return nil
	}
	return passwords.Delete(ctx, t.Entry)
}

// token gets the token of the profile's sign-in ready to use.
func (s *SignIn) token(ctx context.Context, name string) (portal.Secret, error) {
	if !time.Now().Before(s.Token.Expires) {
		return "", signInEnded(name)
	}
	token, err := s.Token.read(ctx)
	switch {
	case errors.Is(err, passwords.ErrMissing), err == nil && !strings.HasPrefix(string(token), portal.TokenPrefix):
		return "", terminal.NewMessage("your sign-in is no longer in this computer's password store. Run ", terminal.Command(LoginHint(name)), " to sign in again.")
	case err != nil:
		return "", terminal.NewMessage("sc couldn't read your sign-in from this computer's password store: ", err, ".").
			Line(0, "Unlock it and try again, or run ", terminal.Command(LoginHint(name)), " to sign in again.")
	}
	return token, nil
}

// Ended reports whether the sign-in is known to be over, without asking Scanii.
func (s *SignIn) Ended() bool { return !s.EndedAt.IsZero() || !time.Now().Before(s.Token.Expires) }

// SignInEnded asks Scanii whether the profile's sign-in is over. Without a clear
// answer it goes by what sc heard before.
func (c *Profile) SignInEnded(ctx context.Context) bool {
	if !time.Now().Before(c.SignIn.Token.Expires) {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	token, err := c.SignIn.Token.read(ctx)
	if errors.Is(err, passwords.ErrMissing) {
		return true
	}
	if err != nil {
		return c.SignIn.Ended()
	}
	api, err := c.client(token)
	if err != nil {
		return c.SignIn.Ended()
	}
	result, err := api.Ping(ctx)
	if err != nil {
		return c.SignIn.Ended()
	}
	return result.SignInEnded() || result.StatusCode != http.StatusOK && c.SignIn.Ended()
}

// noteAnswer returns what keeps EndedAt in the profile file right. It isn't for
// the profile of an Editor, which has no name and is locked.
func (c *Profile) noteAnswer() func(*client.Response) {
	if c.name == "" {
		return nil
	}
	var mu sync.Mutex
	ended, session := !c.SignIn.EndedAt.IsZero(), c.SignIn.Session
	return func(r *client.Response) {
		now := r.SignInEnded()
		if !now && r.StatusCode >= http.StatusBadRequest {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if now == ended {
			return
		}
		e, err := edit(c.name, 0)
		if err != nil {
			return
		}
		defer e.Close()
		// only a busy profile is worth another try
		ended = now
		if e.SignIn == nil || e.SignIn.Session != session {
			return
		}
		err = e.change(func() {
			e.SignIn.EndedAt = time.Time{}
			if now {
				e.SignIn.EndedAt = time.Now()
			}
		})
		if err != nil {
			slog.Debug("the end of the sign-in wasn't noted", "error", err)
		}
	}
}

func signInEnded(name string) error {
	return terminal.NewMessage("your sign-in has ended. Run ", terminal.Command(LoginHint(name)), " to sign in again.")
}

// LoginHint is the command that signs in to the named profile.
func LoginHint(name string) string { return CommandFor(name, "login") }

// Reserve makes the place for a new token, before there is one: a store that is
// locked is found out while there is nothing to lose. The place is noted in the
// profile file first, so that no token can be where nothing points to it.
//
// The place is in the file when the person asks for that, or when the computer has
// no store. A store that fails is an error.
func (e *Editor) Reserve(ctx context.Context, useFile bool) (StoredToken, error) {
	t := StoredToken{Expires: time.Now().Add(longestSignIn).UTC()}
	if useFile {
		return t, nil
	}
	exists, err := passwords.Exists(ctx)
	if err == nil && !exists && e.SignIn != nil && !e.SignIn.Token.InFile() {
		err = errors.New("it isn't running")
	}
	if err != nil {
		return t, storeFailed(e.name, err)
	}
	if !exists {
		return t, nil
	}
	t.Entry = rand.Text()
	if err := e.change(func() { e.Leftover, e.TidiedAt = append(e.Leftover, t), time.Time{} }); err != nil {
		return t, err
	}
	if err := passwords.Set(ctx, t.Entry, reserved); err != nil {
		e.Tidy(ctx, tidyTimeout)
		return t, storeFailed(e.name, err)
	}
	return t, nil
}

func storeFailed(name string, reason error) *terminal.Message {
	return terminal.NewMessage("sc couldn't use this computer's password store: ", reason, ".").
		Line(0, "Unlock it and run ", terminal.Command(LoginHint(name)), " again. Or keep the sign-in in a file that only you can read:").
		Line(2, terminal.Command(CommandFor(name, "login --use-file")))
}

// Keep puts a new token in the place reserved for it. It isn't in use before
// Use, so until then the next run of sc signs it out.
func (e *Editor) Keep(ctx context.Context, t StoredToken, in *portal.SignIn) (StoredToken, error) {
	kept := StoredToken{Entry: t.Entry, Expires: in.Expires}
	if kept.InFile() {
		kept.Secret = in.Token
		err := e.change(func() { e.Leftover = append(e.Leftover, kept) })
		if err != nil {
			return kept, notKept(ctx, in, terminal.NewMessage("sc couldn't save the sign-in: ", err, "."))
		}
		return kept, nil
	}
	err := passwords.Set(ctx, t.Entry, string(in.Token))
	if err == nil {
		// not every store says when it failed
		var saved string
		if saved, err = passwords.Get(ctx, t.Entry); err == nil && saved != string(in.Token) {
			err = errors.New("it didn't save the sign-in")
		}
	}
	if err != nil {
		return kept, notKept(ctx, in, storeFailed(e.name, err))
	}
	return kept, nil
}

// notKept ends a sign-in that couldn't be saved. If that fails too, only the
// person can.
func notKept(ctx context.Context, in *portal.SignIn, why *terminal.Message) error {
	ctx, cancel := context.WithTimeout(ctx, tidyTimeout)
	defer cancel()
	if portal.SignOut(ctx, in.Token) != nil {
		return why.Line(0, "It also couldn't sign you out again. To end the sign-in, open User Settings on ", hosts.Portal, ".")
	}
	return why
}

// Use switches the profile to a sign-in whose token was kept, and notes the one
// it replaces for Tidy.
func (e *Editor) Use(in *SignIn) error {
	address, err := hosts.APIFor(in.Region)
	if err != nil {
		return err
	}
	err = e.change(func() {
		e.dropSignIn()
		e.Leftover = slices.DeleteFunc(e.Leftover, func(t StoredToken) bool {
			return t.Entry == in.Token.Entry && t.Secret == in.Token.Secret
		})
		e.SignIn = in
		e.Credentials = ""
		e.Endpoint = hosts.Name(address)
		e.CreatedAt = time.Now()
	})
	if err == nil {
		e.remember(in)
	}
	return err
}

// SignOut takes the sign-in out of the profile, and notes it for Tidy.
func (e *Editor) SignOut() error {
	return e.change(func() {
		e.dropSignIn()
		e.Credentials, e.Endpoint, e.CreatedAt = "", "", time.Time{}
	})
}

func (e *Editor) dropSignIn() {
	if e.SignIn != nil {
		e.Leftover = append(e.Leftover, e.SignIn.Token)
		e.SignIn = nil
		e.TidiedAt = time.Time{}
	}
}

// Tidy ends the sign-ins the profile no longer uses, and reports whether that is
// done. What fails, or takes longer than limit, stays noted, and a later run
// tries again.
func (e *Editor) Tidy(ctx context.Context, limit time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if len(e.Leftover) == 0 {
		return true
	}
	e.Leftover = slices.DeleteFunc(e.Leftover, func(t StoredToken) bool {
		return t.end(ctx) == nil || time.Now().After(t.Expires)
	})
	e.TidiedAt = time.Now()
	return e.write() == nil && len(e.Leftover) == 0
}

// TidyAll finishes what a run of sc that was stopped left undone, in any profile.
// It never takes long, and never fails a command.
func TidyAll(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, tidyTimeout)
	defer cancel()
	names, err := names()
	if err != nil {
		return
	}
	for _, name := range names {
		p, err := read(name)
		if err != nil || len(p.Leftover) == 0 || time.Since(p.TidiedAt) < tidyAgain {
			continue
		}
		// a lock that is taken is a sign-in in progress, whose token isn't left over
		if e, err := edit(name, 0); err == nil {
			e.Tidy(ctx, tidyTimeout)
			e.Close()
		}
	}
}
