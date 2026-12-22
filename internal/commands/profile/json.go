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
	PlaceJSON
	APIKey    string  `json:"api_key"`
	CreatedAt *string `json:"created_at"`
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
}

func newProfileJSON(name string, p *Profile) profileJSON {
	j := profileJSON{Name: name, PlaceJSON: p.Place(), APIKey: p.APIKey()}
	if !p.CreatedAt.IsZero() {
		created := p.CreatedAt.Format(time.RFC3339Nano)
		j.CreatedAt = cli.JSONTime(&created)
	}
	return j
}
