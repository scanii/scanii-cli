package profile

import (
	"slices"
	"strings"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

type named struct {
	name string
	*Profile
}

// uses is what the profile gets in with, as the list of them shows it.
func (p named) uses() string {
	if p.SignIn != nil {
		uses := terminal.Clean(p.SignIn.Email + " on " + p.SignIn.AccountName)
		if p.SignIn.Ended() {
			uses += " (sign-in has ended)"
		}
		return uses
	}
	return terminal.Clean("API key " + shortKey(p.APIKey()))
}

// compareNames puts the first profile first, and the others by name.
func compareNames(first string, a, b named) int {
	switch {
	case a.name == b.name:
		return 0
	case a.name == first:
		return -1
	case b.name == first:
		return 1
	default:
		return strings.Compare(a.name, b.name)
	}
}

// printList shows at least one profile, as readAll returns them.
func printList(saved []named, failed []unreadable) {
	current, currentErr := InUse()
	shortened, signedIn := false, false
	for _, p := range saved {
		shortened = shortened || shortKey(p.APIKey()) != p.APIKey()
		signedIn = signedIn || p.SignIn != nil
	}
	rows := make([][]string, len(saved))
	for i, p := range saved {
		mark, uses := "  ", p.uses()
		if currentErr == nil && p.name == current {
			mark = "* "
		}
		if !signedIn {
			uses = terminal.Clean(shortKey(p.APIKey()))
		}
		rows[i] = []string{mark + terminal.Clean(p.name), p.RegionAndPlace(), uses}
	}
	column := "API key"
	if signedIn {
		column = "Uses"
	}
	terminal.Print(terminal.Strong("Profiles"))
	terminal.RuledTable("  ", []string{"  Name", "Region", column}, rows)

	is := func(name string) bool { return name == current }
	pick := []string{" To pick one, run ", terminal.Strong("sc profile select"), "."}
	var last []string
	switch {
	case currentErr != nil:
		last = append([]string{"sc can't tell which profile is your default."}, pick...)
	case slices.ContainsFunc(saved, func(p named) bool { return is(p.name) }):
		if len(saved) > 1 { // the one in use is the first
			last = []string{terminal.Strong(terminal.Clean(current)), " is used unless you add ", terminal.Strong("-p NAME"), ", as in ",
				terminal.Strong(CommandFor(saved[1].name, "ping")), "."}
		}
	case slices.ContainsFunc(failed, func(u unreadable) bool { return is(u.name) }):
		// the warning about it says enough
	case current == DefaultProfileName:
		last = append([]string{"You have no default profile yet."}, pick...)
	default:
		last = []string{"Your default profile (", terminal.Clean(current), ") isn't there. To pick another one, run ", terminal.Strong("sc profile select"), "."}
	}
	if last != nil || shortened {
		terminal.Print()
	}
	if last != nil {
		terminal.Print(last...)
	}
	if shortened {
		terminal.Print("To see a full key, run ", terminal.Strong("sc profile list NAME"), ".")
	}
}

// shortKey keeps enough of both ends of a long key to tell it from another, and
// the prefix that says what kind it is.
func shortKey(key string) string {
	const prefix, end, longest = "sck_", 4, 12
	rest, found := strings.CutPrefix(key, prefix)
	runes := []rune(rest)
	if len(runes) <= longest {
		return key
	}
	short := string(runes[:end]) + "…" + string(runes[len(runes)-end:])
	if found {
		return prefix + short
	}
	return short
}

// printSignIn shows the details of a profile that is signed in.
func printSignIn(name string, p *Profile) {
	who := "Signed in as"
	ends := terminal.Row{Name: "Ends", Value: terminal.FormatDate(p.SignIn.Token.Expires.Format(time.RFC3339)) + ", or after 7 days without use"}
	if p.SignIn.Ended() {
		who = "User"
		ends = terminal.Row{Name: "Status", Value: "Sign-in has ended. To sign in again, run " + terminal.Strong(LoginHint(name)) + "."}
	}
	terminal.Print()
	terminal.Print(terminal.Strong(terminal.Clean(name)))
	terminal.Fields(14, []terminal.Row{
		{Name: "Endpoint", Value: terminal.Clean(p.Endpoint)},
		{Name: who, Value: terminal.Clean(p.SignIn.Email)},
		{Name: "Account", Value: terminal.Clean(p.SignIn.AccountName)},
		{Name: "Since", Value: terminal.FormatTime(p.CreatedAt.Format(time.RFC3339))},
		ends,
	})
}
