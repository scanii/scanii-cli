// Package login signs a person in and out, in place of an API key.
package login

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/hosts"
	"github.com/uvasoftware/scanii-cli/internal/portal"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

const (
	// app is the name the site knows sc by.
	app = "scanii-cli"
	// browserTime is for signing in to the site and then answering the page, which
	// can be answered for 10 minutes.
	browserTime = 20 * time.Minute
	// settleTime is how long a region can take to hear of a new token.
	settleTime = 10 * time.Second
)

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
You can scan files and get the results of your own scans. The browser has to be on this computer: in a container or on a remote server, use an API key.`,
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
	command := browser()
	if command == nil {
		return terminal.NewMessage("sc login needs a browser on this device, and there isn't one.").
			Line(0, "In a container or on a remote server, use an API key instead:").
			Line(2, terminal.Command(profile.CreateWithKeyHint(name)))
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
	in, done, err := throughBrowser(ctx, command, name, opts.account, func(in *portal.SignIn) error {
		place, err = e.Keep(ctx, place, in)
		return err
	})
	defer done() // last, so that the person reads how it went while sc still answers the browser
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

// throughBrowser gets a sign-in from the person in the browser (RFC 8252, with
// PKCE), and saves it with keep. The caller calls done when it is
// about to end, to stop listening for the browser.
func throughBrowser(ctx context.Context, command []string, name, account string, keep func(*portal.SignIn) error) (in *portal.SignIn, done func(), err error) {
	state, verifier := rand.Text(), rand.Text()+rand.Text()
	back, err := listen(state)
	if err != nil {
		return nil, func() {}, terminal.NewMessage("sc couldn't listen for the browser on this computer (", err, ").").
			Line(0, "Use an API key instead:").
			Line(2, terminal.Command(profile.CreateWithKeyHint(name)))
	}

	challenge := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"app":                   {app},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"state":                 {state},
		"port":                  {back.port()},
	}
	if account != "" {
		q.Set("account", account)
	}
	link := hosts.Portal + "/device/login?" + q.Encode()
	terminal.Print("Opening your browser to sign in.")
	terminal.Print("If it doesn't open, open this link on this device:")
	terminal.Print("  ", link)
	terminal.Print()
	open(command, link)

	spinner := terminal.NewSpinner("Waiting for you to confirm in the browser (Ctrl+C to cancel)")
	defer spinner.Stop()
	select {
	case answer := <-back.answers:
		// between the two, a token is alive that nothing else knows of
		release := cli.Hold()
		in, page, err := redeem(ctx, answer, verifier, back.port(), name)
		spinner.Stop()
		if err == nil {
			if err = keep(in); err != nil {
				page = "canceled"
			}
		}
		back.finish(page) // first, or a Ctrl+C that waited leaves the browser without a page
		release()
		return in, back.close, err
	case <-time.After(browserTime):
		return nil, back.close, terminal.NewMessage("sc didn't hear back from the browser in time.").
			Line(0, "Run ", terminal.Command(profile.LoginHint(name)), " again and confirm in a browser on this computer, or use an API key.")
	case <-ctx.Done():
		return nil, back.close, ctx.Err()
	}
}

// redeem turns the browser's answer into a sign-in, and names the page that tells
// the person how it went.
func redeem(ctx context.Context, answer returned, verifier, port, name string) (*portal.SignIn, string, error) {
	seeBrowser := terminal.NewMessage("sign-in didn't finish. See your browser.")
	switch answer.reason {
	case "":
	case "no_access":
		return nil, "no-access", seeBrowser
	case "not_available":
		return nil, "not-available", seeBrowser
	case "two_factor_required":
		who := "your account requires"
		if answer.account != "" {
			who = answer.account + " requires"
		}
		return nil, "two-factor", terminal.NewMessage(who, " two-factor authentication. Set it up in your browser, then run ", terminal.Command(profile.LoginHint(name)), " again.")
	default:
		return nil, "canceled", seeBrowser
	}
	in, err := portal.Redeem(ctx, answer.code, verifier, port)
	var refused *portal.RefusedError
	switch {
	case err == nil:
		return in, "done", nil
	case errors.As(err, &refused) && refused.Reason == "access_denied":
		return nil, "no-access", seeBrowser
	case errors.As(err, &refused):
		return nil, "expired", seeBrowser
	default:
		return nil, "expired", terminal.NewMessage("couldn't finish the sign-in with ", hosts.Name(hosts.Portal), " (", reason(err), "), so nothing was saved. To try again, run ", terminal.Command(profile.LoginHint(name)), ".")
	}
}

// reason is an error without the address of the request it's about.
func reason(err error) error {
	var failed *url.Error
	if errors.As(err, &failed) {
		return failed.Err
	}
	return err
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
