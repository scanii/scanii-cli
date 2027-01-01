package profile

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
)

// LastSignIn is the region the profile was last signed in with, and the account
// it was for. It has a file of its own, as the profile's is gone after sc logout.
type LastSignIn struct {
	AccountID string `json:"accountId"`
	Region    string `json:"region"`
}

func lastPath(name string) (string, error) {
	path, err := ConfigPath(name)
	return filepath.Join(filepath.Dir(path), "."+name+".last"), err
}

// LastRegionFor is the region of the last sign-in, or empty when that was to
// another account.
func (e *Editor) LastRegionFor(accountID string) string {
	path, err := lastPath(e.name)
	if err != nil {
		return ""
	}
	content, err := os.ReadFile(path) // #nosec G304 -- next to the profile
	var last LastSignIn
	if err != nil || json.Unmarshal(content, &last) != nil || last.AccountID != accountID || !IsRegion(last.Region) {
		return ""
	}
	return last.Region
}

// remember notes the sign-in for the next one. Without it sc only asks again, so
// a failure isn't the person's problem.
func (e *Editor) remember(in *SignIn) {
	path, err := lastPath(e.name)
	if err == nil {
		var js []byte
		if js, err = json.Marshal(LastSignIn{AccountID: in.AccountID, Region: in.Region}); err == nil {
			err = replaceFile(path, js)
		}
	}
	if err != nil {
		slog.Debug("the region wasn't remembered", "error", err)
	}
}

func forget(name string) {
	if path, err := lastPath(name); err == nil {
		_ = os.Remove(path)
	}
}
