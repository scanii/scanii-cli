package account

import (
	"maps"
	"slices"

	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
)

// The JSON here is documented in the README, and scripts rely on it: a field can
// be added, but changing or removing one needs a major release. What the API
// left out is null.
type accountJSON struct {
	profile.PlaceJSON
	Name      *string     `json:"name"`
	CreatedAt *string     `json:"created_at"`
	Credits   creditsJSON `json:"credits"`
	Keys      []keyJSON   `json:"keys"`
	Users     []userJSON  `json:"users"`
}

type creditsJSON struct {
	Left  *float64 `json:"left"`
	Total *float64 `json:"total"`
}

type keyJSON struct {
	APIKey     string   `json:"api_key"`
	Active     *bool    `json:"active"`
	LastUsedAt *string  `json:"last_used_at"`
	Detects    []string `json:"detects"`
}

type userJSON struct {
	Email        string  `json:"email"`
	LastSignInAt *string `json:"last_sign_in_at"`
}

func newAccountJSON(p *profile.Profile, a *client.AccountInfo) *accountJSON {
	j := &accountJSON{
		PlaceJSON: p.Place(),
		Name:      a.Name,
		CreatedAt: cli.JSONTime(a.CreationDate),
		Credits:   creditsJSON{Left: a.Balance, Total: a.StartingBalance},
	}
	if a.Keys != nil {
		j.Keys = make([]keyJSON, 0, len(*a.Keys))
		for _, name := range slices.Sorted(maps.Keys(*a.Keys)) {
			key := (*a.Keys)[name]
			k := keyJSON{APIKey: name, Active: key.Active, LastUsedAt: cli.JSONTime(key.LastSeenDate)}
			if key.DetectionCategoriesEnabled != nil {
				k.Detects = *key.DetectionCategoriesEnabled
			}
			j.Keys = append(j.Keys, k)
		}
	}
	if a.Users != nil {
		j.Users = make([]userJSON, 0, len(*a.Users))
		for _, email := range slices.Sorted(maps.Keys(*a.Users)) {
			j.Users = append(j.Users, userJSON{Email: email, LastSignInAt: cli.JSONTime((*a.Users)[email].LastLogin)})
		}
	}
	return j
}
