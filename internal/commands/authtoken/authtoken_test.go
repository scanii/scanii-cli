package authtoken

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/testutil"
)

var ts *testutil.Server

func init() {
	ts = testutil.StartServer()
}

func TestAuthTokenLifeCycle(t *testing.T) {
	c, err := ts.Profile.Client()
	if err != nil {
		t.Fatalf("failed to create client: %s", err)
	}
	var tokenID string

	// create:
	targetTimeout := 10_000
	token, err := callCreateAuthToken(context.Background(), c, targetTimeout, "default")
	if err != nil {
		t.Fatalf("failed to create token: %s", err)
	}
	expDate, err := time.Parse(time.RFC3339, *token.ExpirationDate)
	if err != nil {
		t.Fatalf("failed to parse expiration date: %s", err)
	}

	createDate, err := time.Parse(time.RFC3339, *token.CreationDate)
	if err != nil {
		t.Fatalf("failed to parse creation date: %s", err)
	}

	if expDate.Sub(createDate).Seconds() != float64(targetTimeout) {
		t.Fatalf("expected expiration date to be %d seconds after creation date", targetTimeout)
	}

	tokenID = *token.ID

	t.Run("retrieve", func(t *testing.T) {
		retrieved, err := callRetrieveAuthToken(context.Background(), c, tokenID, "default")
		if err != nil {
			t.Fatalf("failed to retrieve token: %s", err)
		}
		if *retrieved.ID != tokenID {
			t.Fatalf("expected token id %s, got %s", tokenID, *retrieved.ID)
		}
	})

	t.Run("use", func(t *testing.T) {
		// verify the token works by pinging
		configCopy := *ts.Profile
		configCopy.Credentials = tokenID + ":"

		client2, err := configCopy.Client()
		if err != nil {
			t.Fatalf("failed to create client2: %s", err)
		}

		result, err := client2.Ping(context.Background())
		if err != nil {
			t.Fatalf("failed to ping with token: %s", err)
		}

		if result.StatusCode != http.StatusOK {
			t.Fatalf("expected status 200, got %d", result.StatusCode)
		}

		if result.Message != "pong" {
			t.Fatalf("expected pong, got %s", result.Message)
		}
	})

	t.Run("delete", func(t *testing.T) {
		if err := callDeleteAuthToken(context.Background(), c, tokenID, "default"); err != nil {
			t.Fatalf("failed to delete token: %s", err)
		}

		// now we try to use it again and it should fail
		configCopy := *ts.Profile
		configCopy.Credentials = tokenID + ":"

		client2, err := configCopy.Client()
		if err != nil {
			t.Fatalf("failed to create client2: %s", err)
		}

		result, err := client2.Ping(context.Background())
		if err != nil {
			t.Fatalf("failed to ping: %s", err)
		}

		if result.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected status 401 with deleted token, got %d", result.StatusCode)
		}
	})
}

// A token that was not deleted still works, so sc must never say that it is gone.
func TestDeleteRefused(t *testing.T) {
	wrongKey := *ts.Profile
	wrongKey.Credentials = "wrong:key"

	for _, tc := range []struct {
		name    string
		profile profile.Profile
		want    string
	}{
		{"unknown token", *ts.Profile, "there's no token with this ID. It may have expired, or been deleted already."},
		{"refused key", wrongKey, "Scanii didn't accept this API key. Check the key and secret, then run sc profile create to save them again."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := tc.profile.Client()
			if err != nil {
				t.Fatal(err)
			}
			err = callDeleteAuthToken(t.Context(), c, "nope", "default")
			if err == nil || err.Error() != tc.want {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func TestIncompleteTokenResponses(t *testing.T) {
	for _, body := range []string{``, `null`, `{}`, `{"id":""}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				w.WriteHeader(http.StatusCreated)
			}
			_, _ = w.Write([]byte(body))
		}))
		p := profile.Profile{Endpoint: strings.TrimPrefix(srv.URL, "http://"), Credentials: "key:secret"}
		c, err := p.Client()
		if err != nil {
			t.Fatal(err)
		}
		if token, err := callCreateAuthToken(t.Context(), c, 60, "default"); err == nil {
			t.Errorf("create with body %q: got %+v, want an error", body, token)
		}
		if token, err := callRetrieveAuthToken(t.Context(), c, "abc", "default"); err == nil {
			t.Errorf("retrieve with body %q: got %+v, want an error", body, token)
		}
		srv.Close()
	}
	id := "partial"
	printToken(&client.AuthToken{ID: &id}) // the dates are optional, and must not crash it
}
