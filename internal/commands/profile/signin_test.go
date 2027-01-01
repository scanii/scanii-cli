package profile

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/hosts"
	"github.com/uvasoftware/scanii-cli/internal/passwords"
	"github.com/uvasoftware/scanii-cli/internal/portal"
)

// memoryStore is a password store that calls a hook before it saves.
type memoryStore struct {
	sync.Mutex
	entries map[string]string
	onSet   func(name, secret string) error
}

func (s *memoryStore) Exists() (bool, error) { return true, nil }

func (s *memoryStore) Set(name, secret string) error {
	if s.onSet != nil {
		if err := s.onSet(name, secret); err != nil {
			return err
		}
	}
	s.Lock()
	defer s.Unlock()
	s.entries[name] = secret
	return nil
}

func (s *memoryStore) Get(name string) (string, error) {
	s.Lock()
	defer s.Unlock()
	if secret, ok := s.entries[name]; ok {
		return secret, nil
	}
	return "", passwords.ErrMissing
}

func (s *memoryStore) Delete(name string) error {
	s.Lock()
	defer s.Unlock()
	delete(s.entries, name)
	return nil
}

// signInSite sets up a home, a store and a portal. ended has the tokens that were
// signed out.
func signInSite(t *testing.T, status int) (store *memoryStore, ended func() []string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	var mu sync.Mutex
	var tokens []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		tokens = append(tokens, r.FormValue("token"))
		w.WriteHeader(status)
	}))
	store = &memoryStore{entries: map[string]string{}}
	oldStore, oldPortal := passwords.Store, hosts.Portal
	passwords.Store, hosts.Portal = store, srv.URL
	t.Cleanup(func() {
		passwords.Store, hosts.Portal = oldStore, oldPortal
		srv.Close()
	})
	return store, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(tokens)
	}
}

func newToken(token string) *portal.SignIn {
	in := &portal.SignIn{Token: portal.Secret(token), Session: "cli_1", Expires: time.Now().Add(time.Hour)}
	in.User.Email, in.Account.ID, in.Account.Name = "bob@example.com", "acc_1", "Acme Inc"
	return in
}

func signIn(t *testing.T, e *Editor, token string) {
	t.Helper()
	place, err := e.Reserve(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if place, err = e.Keep(t.Context(), place, newToken(token)); err != nil {
		t.Fatal(err)
	}
	if err := e.Use(&SignIn{Region: "us1", Email: "bob@example.com", Token: place}); err != nil {
		t.Fatal(err)
	}
}

func mustEdit(t *testing.T) *Editor {
	t.Helper()
	e, err := Edit("default")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e
}

// Nothing can be in the store that the profile file doesn't point to.
func TestReserveNotesTheEntryFirst(t *testing.T) {
	store, _ := signInSite(t, http.StatusNoContent)
	store.onSet = func(name, _ string) error {
		if p, err := read("default"); err != nil || len(p.Leftover) != 1 || p.Leftover[0].Entry != name {
			t.Errorf("the file has %+v, %v", p, err)
		}
		return nil
	}
	if _, err := mustEdit(t).Reserve(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if len(store.entries) != 1 {
		t.Errorf("the store has %v", store.entries)
	}
}

// A sign-in that can't replace the old one leaves the old one working.
func TestUseThatFailsKeepsTheOldSignIn(t *testing.T) {
	store, ended := signInSite(t, http.StatusNoContent)
	e := mustEdit(t)
	signIn(t, e, "scut_old")
	place, err := e.Reserve(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if place, err = e.Keep(t.Context(), place, newToken("scut_new")); err != nil {
		t.Fatal(err)
	}

	// a folder in the way of the file makes every write fail, on any system
	path, _ := ConfigPath("default")
	if err := os.Rename(path, path+".aside"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path+"/x", 0700); err != nil {
		t.Fatal(err)
	}
	if err := e.Use(&SignIn{Region: "us1", Email: "bob@example.com", Token: place}); err == nil {
		t.Fatal("it was saved")
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".aside", path); err != nil {
		t.Fatal(err)
	}
	e.Tidy(t.Context(), time.Second)

	if got := ended(); !slices.Equal(got, []string{"scut_new"}) {
		t.Errorf("signed out %q, want only the new one", got)
	}
	p, err := Load("default")
	if err != nil {
		t.Fatal(err)
	}
	if token, err := p.SignIn.token(t.Context(), "default"); string(token) != "scut_old" || err != nil {
		t.Errorf("the profile has %q, %v", string(token), err)
	}
	if len(store.entries) != 1 {
		t.Errorf("the store has %d entries", len(store.entries))
	}
}

func TestKeepThatFailsSignsOut(t *testing.T) {
	for name, onSet := range map[string]func(s *memoryStore) error{
		"an error":           func(*memoryStore) error { return errors.New("it is full") },
		"a failure not told": nil,
	} {
		for status, told := range map[int]bool{http.StatusNoContent: false, http.StatusBadGateway: true} {
			t.Run(name+" "+http.StatusText(status), func(t *testing.T) {
				store, ended := signInSite(t, status)
				e := mustEdit(t)
				place, err := e.Reserve(t.Context(), false)
				if err != nil {
					t.Fatal(err)
				}
				if onSet != nil {
					store.onSet = func(string, string) error { return onSet(store) }
				} else {
					passwords.Store = forgetful{store}
				}
				_, err = e.Keep(t.Context(), place, newToken("scut_new"))
				if err == nil {
					t.Fatal("it was kept")
				}
				if got := ended(); !slices.Equal(got, []string{"scut_new"}) {
					t.Errorf("signed out %q", got)
				}
				if strings.Contains(err.Error(), "User Settings") != told || strings.Contains(err.Error(), "scut_") {
					t.Errorf("got %q", err)
				}
			})
		}
	}
}

// forgetful says that it saved, and didn't.
type forgetful struct{ *memoryStore }

func (forgetful) Set(string, string) error { return nil }

// slowStore never answers a read.
type slowStore struct{ *memoryStore }

func (slowStore) Get(string) (string, error) { select {} }

func TestTidyHasALimit(t *testing.T) {
	store, _ := signInSite(t, http.StatusNoContent)
	e := mustEdit(t)
	if _, err := e.Reserve(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	passwords.Store = slowStore{store}
	began := time.Now()
	if e.Tidy(t.Context(), 50*time.Millisecond) || len(e.Leftover) != 1 {
		t.Error("it says that it's done")
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("took %s", took)
	}
}

func TestDeleteHint(t *testing.T) {
	for name, want := range map[string]string{"work": "work", "my work": "'my work'", "-x": "-- -x"} {
		if got := deleteHint(name); got != "sc profile delete "+want {
			t.Errorf("%q: got %s", name, got)
		}
	}
}

// Every command runs TidyAll, so it can't wait for a sign-in in progress.
func TestTidyAllLeavesASignInInProgress(t *testing.T) {
	store, _ := signInSite(t, http.StatusNoContent)
	if _, err := mustEdit(t).Reserve(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	TidyAll(t.Context())
	if took := time.Since(began); took > time.Second || len(store.entries) != 1 {
		t.Errorf("took %s, the store has %v", took, store.entries)
	}
}

// Whoever can write the file must not get the token out of the password store.
func TestTokenOnlyGoesToARegion(t *testing.T) {
	signInSite(t, http.StatusNoContent)
	signIn(t, mustEdit(t), "scut_token")
	p, err := Load("default")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Client(); err != nil {
		t.Errorf("us1: %s", err)
	}
	for _, region := range []string{"x.attacker.example/", "local", ""} {
		p.SignIn.Region = region
		if _, err := p.Client(); err == nil {
			t.Errorf("a client for region %q", region)
		}
	}
}

func TestSignInRegions(t *testing.T) {
	regions := signInRegions()
	if len(regions) != len(hosts.Regions) {
		t.Errorf("%d regions on the list, %d take a sign-in", len(regions), len(hosts.Regions))
	}
	for _, r := range regions {
		if got, err := hosts.APIFor(r.name); err != nil || hosts.Name(got) != r.endpoint {
			t.Errorf("%s: got %s, %v", r.name, got, err)
		}
	}
}

// signedIn is the default profile with a sign-in that answer, the API, is asked
// about.
func signedIn(t *testing.T, answer http.HandlerFunc) (*Profile, *memoryStore) {
	t.Helper()
	store, _ := signInSite(t, http.StatusNoContent)
	api := httptest.NewServer(answer)
	old := hosts.API
	hosts.API = api.URL
	t.Cleanup(func() { api.Close(); hosts.API = old })
	e := mustEdit(t)
	signIn(t, e, "scut_a")
	e.Close()
	return mustLoad(t), store
}

func mustLoad(t *testing.T) *Profile {
	t.Helper()
	p, err := Load("default")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func answers(status int, code string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"refused","code":"` + code + `"}`))
	}
}

// Without a clear answer, what sc heard before counts.
func TestSignInEndedWithoutAnAnswer(t *testing.T) {
	for name, answer := range map[string]http.HandlerFunc{
		"hangs up":     func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
		"down":         answers(502, ""),
		"rate limited": answers(429, "too_many_requests"),
		"not allowed":  answers(403, "not_allowed"),
	} {
		p, _ := signedIn(t, answer)
		if p.SignInEnded(t.Context()) {
			t.Errorf("%s: a sign-in that may work has ended", name)
		}
		p.SignIn.EndedAt = time.Now()
		if !p.SignInEnded(t.Context()) {
			t.Errorf("%s: a sign-in that ended works again", name)
		}
	}
}

func TestSignInEndedDoesNotWaitLong(t *testing.T) {
	release := make(chan struct{})
	p, _ := signedIn(t, func(http.ResponseWriter, *http.Request) { <-release })
	timer := time.AfterFunc(4*checkTimeout, func() { close(release) })
	defer func() {
		if timer.Stop() {
			close(release)
		}
	}()
	start := time.Now()
	if p.SignInEnded(t.Context()) {
		t.Error("no answer ended the sign-in")
	}
	if took := time.Since(start); took > 3*checkTimeout {
		t.Errorf("it waited %s", took)
	}
}

func TestSignInWithoutItsTokenHasEnded(t *testing.T) {
	p, store := signedIn(t, answers(200, ""))
	if p.SignInEnded(t.Context()) {
		t.Error("a sign-in that works has ended")
	}
	_ = store.Delete(p.SignIn.Token.Entry)
	if !p.SignInEnded(t.Context()) {
		t.Error("a sign-in without a token works")
	}
}

func TestNoteAnswer(t *testing.T) {
	p, _ := signedIn(t, answers(200, ""))
	over := &client.Response{SignedInTo: "Acme Inc", StatusCode: 401, Code: "unknown_token"}
	works, down := &client.Response{SignedInTo: "Acme Inc", StatusCode: 200}, &client.Response{SignedInTo: "Acme Inc", StatusCode: 503}
	noted := func(want bool, when string) {
		t.Helper()
		if got := !mustLoad(t).SignIn.EndedAt.IsZero(); got != want {
			t.Errorf("%s: ended is %v", when, got)
		}
	}
	note := p.noteAnswer()

	e := mustEdit(t)
	note(over)
	noted(false, "while another sc has the profile")
	e.Close()
	note(over)
	noted(true, "once it's free")
	note(down)
	noted(true, "after an answer that says nothing")
	note(works)
	noted(false, "after it worked")

	// an answer to the old token comes after a new sign-in
	e = mustEdit(t)
	if err := e.change(func() { e.SignIn.Session = "cli_2" }); err != nil {
		t.Fatal(err)
	}
	if e.noteAnswer() != nil {
		t.Error("the profile of an Editor would wait for its own lock")
	}
	e.Close()
	note(over)
	noted(false, "after a new sign-in")
}
