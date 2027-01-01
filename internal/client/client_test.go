package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// withID is every call that puts an ID in its path.
var withID = map[string]func(context.Context, *Client, string) error{
	"RetrieveFile": func(ctx context.Context, c *Client, id string) error { _, err := c.RetrieveFile(ctx, id); return err },
	"DeleteFile":   func(ctx context.Context, c *Client, id string) error { _, err := c.DeleteFile(ctx, id); return err },
	"DeleteFileTrace": func(ctx context.Context, c *Client, id string) error {
		_, err := c.DeleteFileTrace(ctx, id)
		return err
	},
	"RetrieveTrace": func(ctx context.Context, c *Client, id string) error { _, err := c.RetrieveTrace(ctx, id); return err },
	"RetrieveToken": func(ctx context.Context, c *Client, id string) error { _, err := c.RetrieveToken(ctx, id); return err },
	"DeleteToken":   func(ctx context.Context, c *Client, id string) error { _, err := c.DeleteToken(ctx, id); return err },
}

func TestAnIDOnlyNamesOneResource(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.RequestURI)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	c, err := New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	for name, call := range withID {
		for id, escaped := range map[string]string{
			"../../files/x": "..%2F..%2Ffiles%2Fx",
			"abc?x=1":       "abc%3Fx=1",
			"abc#frag":      "abc%23frag",
			"a%zz":          "a%25zz",
		} {
			got = nil
			if err := call(t.Context(), c, id); err != nil {
				t.Errorf("%s(%q): %s", name, id, err)
				continue
			}
			want := map[bool]string{true: "/auth/tokens/", false: "/files/"}[name == "RetrieveToken" || name == "DeleteToken"] + escaped
			if name == "DeleteFileTrace" || name == "RetrieveTrace" {
				want += "/trace"
			}
			if len(got) != 1 || got[0] != want {
				t.Errorf("%s(%q) requested %q, want %q", name, id, got, want)
			}
		}
		// these would address the whole collection
		for _, id := range []string{"", ".", ".."} {
			got = nil
			if err := call(t.Context(), c, id); err == nil || len(got) != 0 {
				t.Errorf("%s(%q): error %v and requests %q, want an error and none", name, id, err, got)
			}
		}
	}
}

func TestRedirectsAreOnlyFollowedForReads(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/files/moved" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, "/files/moved", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c, err := New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	deleted, err := c.DeleteToken(t.Context(), "abc")
	if err != nil {
		t.Fatal(err)
	}
	if deleted.StatusCode != http.StatusTemporaryRedirect || len(got) != 1 {
		t.Errorf("status %d after %q, want the redirect itself", deleted.StatusCode, got)
	}

	got = nil
	if _, err := c.RetrieveFile(t.Context(), "abc"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Errorf("requests %q, want the redirect to be followed", got)
	}
}

func TestOnlyScaniiEndsASignIn(t *testing.T) {
	for _, tc := range []struct {
		account string
		status  int
		code    string
		want    bool
	}{
		{"Acme Inc", 401, "unknown_token", true},
		{"Acme Inc", 401, "invalid_token", true},
		{"Acme Inc", 403, "signed_out", true},
		{"Acme Inc", 401, "", false},
		{"Acme Inc", 401, "signed_out", false},
		{"Acme Inc", 403, "invalid_token", false},
		{"Acme Inc", 503, "unknown_token", false},
		{"Acme Inc", 200, "", false},
		{"", 401, "unknown_token", false}, // an API key
	} {
		r := Response{SignedInTo: tc.account, StatusCode: tc.status, Code: tc.code}
		if got := r.SignInEnded(); got != tc.want {
			t.Errorf("%+v: %v", tc, got)
		}
	}
}
