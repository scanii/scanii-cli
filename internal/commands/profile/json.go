package profile

import (
	"time"

	"github.com/uvasoftware/scanii-cli/internal/cli"
)

// The JSON here is documented in the README, and scripts rely on it: a field can
// be added, but changing or removing one needs a major release. None of it may
// have the secret of a key.
type listJSON struct {
	Profiles []profileJSON `json:"profiles"`
}

type profileJSON struct {
	Name string `json:"name"`
	// Default is whether commands use it without -p
	Default bool `json:"default"`
	PlaceJSON
	// APIKey is null for a profile that is signed in, and SignedIn for one with a key
	APIKey    *string       `json:"api_key"`
	SignedIn  *SignedInJSON `json:"signed_in"`
	CreatedAt *string       `json:"created_at"`
}

// SignedInJSON is who a profile is signed in as.
type SignedInJSON struct {
	Email       string `json:"email"`
	Name        string `json:"name"`
	AccountID   string `json:"account_id"`
	AccountName string `json:"account_name"`
	ExpiresAt   string `json:"expires_at"`
	// Ended is whether sc knows that the sign-in is over
	Ended bool `json:"ended"`
}

// Who is what JSON output shows for the profile's key and for its sign-in.
func (c *Profile) Who() (apiKey *string, signedIn *SignedInJSON) {
	if s := c.SignIn; s != nil {
		return nil, &SignedInJSON{Email: s.Email, Name: s.Name, AccountID: s.AccountID, AccountName: s.AccountName,
			ExpiresAt: s.Token.Expires.UTC().Format(time.RFC3339), Ended: s.Ended()}
	}
	key := c.APIKey()
	return &key, nil
}

type createdJSON struct {
	Name string `json:"name"`
	PlaceJSON
	APIKey string `json:"api_key"`
	// Checked is whether Scanii accepted the key before it was saved
	Checked bool `json:"checked"`
}

type deletedJSON struct {
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
	// DefaultProfile is the one in use from now on, or null when sc can't tell
	DefaultProfile *string `json:"default_profile"`
}

func newProfileJSON(name string, p *Profile, inUse bool) profileJSON {
	j := profileJSON{Name: name, Default: inUse, PlaceJSON: p.Place()}
	j.APIKey, j.SignedIn = p.Who()
	if !p.CreatedAt.IsZero() {
		created := p.CreatedAt.Format(time.RFC3339Nano)
		j.CreatedAt = cli.JSONTime(&created)
	}
	return j
}
