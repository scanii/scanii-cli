package portal

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/uvasoftware/scanii-cli/internal/hosts"
)

// A 307 would send the code or the token again, to wherever it points.
func TestNoRedirects(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("another server got %s", r.FormValue("token")+r.FormValue("device_code"))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	old := hosts.Portal
	hosts.Portal = srv.URL
	defer func() { hosts.Portal = old }()

	if err := SignOut(t.Context(), "scut_token"); err == nil {
		t.Error("a redirect signs out")
	}
	if _, err := RequestCode(t.Context(), ""); err == nil {
		t.Error("a redirect gets a code")
	}
	if _, err := Collect(t.Context(), "device code"); err == nil {
		t.Error("a redirect signs in")
	}
}

func TestSecretIsNeverPrinted(t *testing.T) {
	in := SignIn{Token: "scut_token"}
	if got := fmt.Sprintf("%v %+v %#v %s", in, &in, in, in.Token); strings.Contains(got, "scut_token") {
		t.Error(got)
	}
}
