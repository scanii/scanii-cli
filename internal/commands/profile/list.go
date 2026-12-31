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

// compareNames puts the default profile first, and the others by name.
func compareNames(a, b named) int {
	switch {
	case a.name == b.name:
		return 0
	case a.name == DefaultProfileName:
		return -1
	case b.name == DefaultProfileName:
		return 1
	default:
		return strings.Compare(a.name, b.name)
	}
}

// printList shows at least one profile, sorted by compareNames.
func printList(saved []named) {
	shortened, signedIn := false, false
	var withKey []int
	rows := make([][]string, len(saved))
	for i, p := range saved {
		key := shortKey(p.APIKey())
		shortened = shortened || key != p.APIKey()
		uses := key
		if p.SignIn != nil {
			signedIn, uses = true, p.SignIn.Email+" on "+p.SignIn.AccountName
			if p.SignIn.Ended() {
				uses += " (sign-in has ended)"
			}
		} else {
			withKey = append(withKey, i)
		}
		rows[i] = []string{terminal.Clean(p.name), p.RegionAndPlace(), terminal.Clean(uses)}
	}
	column := "API key"
	if signedIn {
		column = "Uses"
		for _, i := range withKey {
			rows[i][2] = "API key " + rows[i][2]
		}
	}
	terminal.Print(terminal.Strong("Profiles"))
	terminal.RuledTable("  ", []string{"Name", "Region", column}, rows)

	other := slices.IndexFunc(saved, func(p named) bool { return p.name != DefaultProfileName })
	explain := saved[0].name == DefaultProfileName && other >= 0
	if explain || shortened {
		terminal.Print()
	}
	if explain {
		terminal.Print(terminal.Strong(DefaultProfileName), " is used unless you add ", terminal.Strong("-p NAME"), ", as in ",
			terminal.Strong(CommandFor(saved[other].name, "ping")), ".")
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
