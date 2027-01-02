// Package login signs a person in and out, in place of an API key.
package login

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/hosts"
	"github.com/uvasoftware/scanii-cli/internal/portal"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// settleTime is how long a region can take to hear of a new token.
const settleTime = 10 * time.Second

type options struct {
	account, region string
	useFile         bool
}

type signedInJSON struct {
	Name string `json:"name"`
	profile.PlaceJSON
	SignedIn *profile.SignedInJSON `json:"signed_in"`
	// StoredIn is "password_store" or "file"
	StoredIn string `json:"stored_in"`
}

type signedOutJSON struct {
	Name string `json:"name"`
	// SignedOut is null when nobody was signed in, and Ended is false when Scanii
	// couldn't be told yet
	SignedOut *string `json:"signed_out"`
	Ended     bool    `json:"ended"`
}

// Command returns the login cobra command.
func Command(ctx context.Context, profileName *string) *cobra.Command {
	var opts options
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in with your browser, without an API key",
		Long: `Sign in with your browser, without an API key.
sc shows a code to type in a browser, on this computer or on any other: it works in a container and over SSH.
You can scan files and get the results of your own scans.`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return login(ctx, *profileName, opts) },
	}
	cmd.Flags().StringVar(&opts.account, "account", "", "ID of the account to sign in to, when you have several")
	cmd.Flags().StringVar(&opts.region, "region", "", "Region that processes your files, such as us1")
	cmd.Flags().BoolVar(&opts.useFile, "use-file", false, "Keep the sign-in in a file that only you can read, not in the password store")
	return cli.WithJSON(cmd)
}

// LogoutCommand returns the logout cobra command.
func LogoutCommand(ctx context.Context, profileName *string) *cobra.Command {
	return cli.WithJSON(&cobra.Command{
		Use:   "logout",
		Short: "Sign out",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return logout(ctx, *profileName) },
	})
}

func login(ctx context.Context, name string, opts options) error {
	if err := profile.ValidateName(name); err != nil {
		return err
	}
	if opts.region != "" && !profile.IsRegion(opts.region) {
		return terminal.NewMessage("there's no region ", opts.region, ". The regions are ", profile.RegionNames(), ".")
	}
	if opts.region == "" && (terminal.IsJSON() || !terminal.CanAsk()) {
		return terminal.NewMessage("this asks for a region, and there's nobody to ask. Add one, as in ", terminal.Command(profile.CommandFor(name, "login --region us1")), ".")
	}
	e, err := profile.Edit(name)
	if err != nil {
		return err
	}
	defer e.Close()
	if ok, err := mayReplace(ctx, e.Profile, name); !ok {
		return err
	}

	place, err := e.Reserve(ctx, opts.useFile)
	if err != nil {
		return err
	}
	in, err := withCode(ctx, browser(), name, opts.account, func(in *portal.SignIn) error {
		place, err = e.Keep(ctx, place, in)
		return err
	})
	if err != nil {
		tidy(ctx, e)
		return err
	}
	region, remembered := opts.region, false
	if region == "" {
		region = e.LastRegionFor(in.Account.ID)
		remembered = region != ""
	}
	if region == "" {
		if region, err = profile.ChooseRegion(e.LastRegion()); err != nil {
			tidy(ctx, e)
			return terminal.NewMessage("sign-in didn't finish, so nothing was saved. To try again, run ", terminal.Command(profile.LoginHint(name)), ".")
		}
	}
	err = e.Use(&profile.SignIn{Region: region, Name: in.User.Name, Email: in.User.Email,
		AccountID: in.Account.ID, AccountName: in.Account.Name, Session: in.Session, Token: place})
	if err != nil {
		tidy(ctx, e)
		return err
	}
	ended := tidy(ctx, e)
	settle(ctx, e.Profile, name)
	if err := show(e.Profile, name, opts.useFile, remembered); err != nil || ended || terminal.IsJSON() {
		return err
	}
	terminal.Print()
	terminal.Print("sc couldn't end your previous sign-in yet, and tries again when you next use it.")
	terminal.Print("To end it now, open User Settings on ", hosts.Portal, ".")
	return nil
}

// tidy ends what the sign-in left behind, and reports whether that is done. It is
// brief: the next run goes on.
func tidy(ctx context.Context, e *profile.Editor) bool { return e.Tidy(ctx, 5*time.Second) }

// subject is the named profile at the start of a sentence.
func subject(name string) string {
	label := profile.Label(name) // starts with "your" or "the"
	return strings.ToUpper(label[:1]) + label[1:]
}

// plain reports whether the profile is the one everybody starts with, which
// messages only name when they need to.
func plain(name string) bool { return name == profile.DefaultProfileName && profile.IsInUse(name) }

// mayReplace asks before a sign-in takes the place of what the profile has. One
// that has ended is no loss.
func mayReplace(ctx context.Context, p *profile.Profile, name string) (bool, error) {
	which := subject(name)
	keep := terminal.Strong("sc -p NAME login")
	var question string
	preferred := false
	switch {
	case p.SignIn != nil && !p.SignInEnded(ctx):
		question, preferred = "Sign in again?", true
		which += " is signed in as " + terminal.Clean(p.SignIn.Email) + " on " + terminal.Clean(p.SignIn.AccountName) + "."
	case p.Credentials != "":
		question = "Replace the API key?"
		which += " uses an API key (" + terminal.Clean(p.APIKey()) + ")."
	default:
		return true, nil
	}
	if terminal.IsJSON() || !terminal.CanAsk() {
		return false, terminal.NewMessage(which, " Signing in would replace it, and there's nobody to ask. Use another profile: ", terminal.Command("sc -p NAME login --region us1"))
	}
	if p.SignIn != nil {
		terminal.Print(which)
		terminal.Print("Signing in again replaces it. To keep both, use another profile: ", keep)
	} else {
		terminal.Print(which, " Signing in replaces it.")
		terminal.Print("To keep it, use another profile: ", keep)
	}
	terminal.Print()
	ok, err := terminal.Confirm(question, preferred)
	if err != nil {
		return false, err
	}
	if !ok {
		terminal.Print("Nothing changed.")
	} else {
		terminal.Print()
	}
	return ok, nil
}

// settle waits for the region to know the new token, which can take a moment. It
// isn't a check: any other answer is for the next command to explain.
func settle(ctx context.Context, p *profile.Profile, name string) {
	ctx, cancel := context.WithTimeout(ctx, settleTime)
	defer cancel()
	api, err := p.Client()
	if err != nil {
		return
	}
	for wait := 100 * time.Millisecond; ; wait = min(2*wait, time.Second) {
		result, err := api.Ping(ctx)
		if err != nil || result.StatusCode != http.StatusUnauthorized || result.Code != "unknown_token" {
			return
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
	}
}

func show(p *profile.Profile, name string, askedForFile, remembered bool) error {
	in := p.SignIn
	if terminal.IsJSON() {
		_, who := p.Who()
		stored := "password_store"
		if in.Token.InFile() {
			stored = "file"
		}
		return terminal.WriteJSON(signedInJSON{Name: name, PlaceJSON: p.Place(), SignedIn: who, StoredIn: stored})
	}
	who := terminal.Clean(in.Email)
	if in.Name != "" {
		who = terminal.Clean(in.Name) + " (" + who + ")"
	}
	terminal.Success("Signed in as " + who)
	region := p.RegionAndPlace()
	if remembered {
		region += " (same as last time)"
	}
	rows := []terminal.Row{{Name: "Account:", Value: terminal.Clean(in.AccountName)}, {Name: "Region:", Value: region}}
	if !plain(name) {
		rows = append(rows, terminal.Row{Name: "Profile:", Value: terminal.Clean(name)})
	}
	terminal.Fields(16, rows)
	if remembered {
		terminal.Print()
		terminal.Print("To use another region: ", terminal.Strong(profile.CommandFor(name, "login --region "+profile.AnotherRegion(in.Region))))
	}
	if in.Token.InFile() {
		path, err := profile.ConfigPath(name)
		if err != nil {
			return err
		}
		why := "This computer has no password store, so the sign-in is in a file that only you can read:"
		if askedForFile {
			why = "The sign-in is in a file that only you can read:"
		}
		terminal.Print()
		terminal.Print(why)
		terminal.Print("  ", terminal.Clean(path))
	}
	if !profile.IsInUse(name) {
		terminal.Print()
		terminal.Print("To scan with this profile: ", terminal.Strong(profile.CommandFor(name, "files process FILE")))
		profile.PrintSelectHint(name)
	}
	return nil
}

func logout(ctx context.Context, name string) error {
	if err := profile.ValidateName(name); err != nil {
		return err
	}
	e, err := profile.Edit(name)
	if err != nil {
		return err
	}
	defer e.Close()
	if e.SignIn == nil {
		if terminal.IsJSON() {
			return terminal.WriteJSON(signedOutJSON{Name: name, Ended: true})
		}
		if plain(name) {
			terminal.Print("You're not signed in.")
		} else {
			terminal.Print(subject(name), " isn't signed in.")
		}
		return nil
	}
	email := e.SignIn.Email
	if err := e.SignOut(); err != nil {
		return err
	}
	ended := e.Tidy(ctx, profile.SignOutTimeout)
	if terminal.IsJSON() {
		return terminal.WriteJSON(signedOutJSON{Name: name, SignedOut: &email, Ended: ended})
	}
	if ended {
		terminal.Success("Signed out " + terminal.Clean(email))
		printStillDefault(name)
		return nil
	}
	terminal.Success("Signed out " + terminal.Clean(email) + " on this computer")
	terminal.Print()
	terminal.Print("sc couldn't finish signing out with Scanii, and tries again when you next use it.")
	terminal.Print("To end the sign-in now, open User Settings on ", hosts.Portal, ".")
	printStillDefault(name)
	return nil
}

// printStillDefault says that signing out of the selected profile doesn't go back
// to another one, which would send the next files to another account.
func printStillDefault(name string) {
	if plain(name) || !profile.IsInUse(name) {
		return
	}
	terminal.Print()
	terminal.Print(terminal.Strong(terminal.Clean(name)), " is still your default profile. To pick another one, run ", terminal.Strong("sc profile select"), ".")
}
