package profile

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/hosts"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// region is a place Scanii processes files in.
type region struct {
	name, place, endpoint string
}

// regions are the ones listed in
// https://docs.scanii.com/article/161-endpoints-and-regions, and this computer.
var regions = []region{
	{"us1", "Virginia, United States", "api-us1.scanii.com"},
	{"eu1", "Dublin, Ireland", "api-eu1.scanii.com"},
	{"eu2", "London, United Kingdom", "api-eu2.scanii.com"},
	{"ap1", "Sydney, Australia", "api-ap1.scanii.com"},
	{"ap2", "Singapore", "api-ap2.scanii.com"},
	{"ca1", "Montreal, Canada", "api-ca1.scanii.com"},
	{localRegion, "This computer, for sc server", "localhost:4000"},
}

const localRegion = "local"

// Region is the short name of the profile's region, or its endpoint when that is
// not one of Scanii's.
func (c *Profile) Region() string {
	if name := c.regionName(); name != "" {
		return name
	}
	return terminal.Clean(c.Endpoint)
}

func (c *Profile) regionName() string {
	if c.SignIn != nil {
		return c.SignIn.Region
	}
	for _, r := range regions {
		if r.endpoint == c.Endpoint && r.name != localRegion {
			return r.name
		}
	}
	return ""
}

// RegionAndPlace is the profile's region as the list in setup shows it, or its
// endpoint when that is not one of Scanii's.
func (c *Profile) RegionAndPlace() string {
	for _, r := range regions {
		if r.name == c.regionName() {
			return r.name + ", " + r.place
		}
	}
	return terminal.Clean(c.Endpoint)
}

// PlaceJSON is where a command sent its requests. The region is null when the
// endpoint is not one of Scanii's.
type PlaceJSON struct {
	Endpoint string  `json:"endpoint"`
	Region   *string `json:"region"`
}

// Place describes the profile's endpoint for JSON output.
func (c *Profile) Place() PlaceJSON {
	return PlaceJSON{Endpoint: c.Endpoint, Region: cli.Known(c.regionName())}
}

// setUp asks for a key and a region, and saves them once Scanii accepts them.
func setUp(ctx context.Context, name string) error {
	if !terminal.CanAsk() {
		return terminal.NewMessage("this asks questions, and there's no terminal to ask them in. To save a key without questions, run:").
			Line(2, terminal.Command(CreateWithKeyHint(name)))
	}
	config := &Profile{}

	terminal.Header("Let's set up your API key")
	terminal.Print()
	terminal.Print("Paste your key and secret, as key:secret ", terminal.Faint("(the secret stays hidden)"))
	credentials, err := terminal.ReadCredentials("> ")
	if err != nil {
		return canceled(name)
	}
	config.Credentials = strings.TrimSpace(credentials)
	// the message must not repeat what was typed, it can be a secret
	if key, _, ok := strings.Cut(config.Credentials, ":"); !ok || key == "" {
		return terminal.NewMessage("that isn't a key and a secret with a colon between them, as in key:secret. Nothing was saved. To try again, run ", terminal.Command(CreateHint(name)), ".")
	}

	terminal.Print()
	picked, err := terminal.Choose(regionQuestion, regionChoices(regions))
	if err != nil {
		return canceled(name)
	}
	config.Endpoint = regions[picked].endpoint

	terminal.Print()
	took, err := config.Ping(ctx, name)
	if err != nil {
		return notSaved(err)
	}
	terminal.Success(fmt.Sprintf("Connected to %s in %s", config.Region(), terminal.FormatDuration(took)))

	if err := save(name, config); err != nil {
		return err
	}
	terminal.Success(savedAs(name))
	terminal.Print()
	terminal.Print("Try it: ", terminal.Strong(CommandFor(name, "files process invoice.pdf")))
	return nil
}

const regionQuestion = "Which region should process your files?"

func regionChoices(regions []region) []terminal.Choice {
	choices := make([]terminal.Choice, len(regions))
	for i, r := range regions {
		choices[i] = terminal.Choice{Row: fmt.Sprintf("%-5s  %s", r.name, r.place), Answer: r.name + ", " + r.place}
		if r.name == localRegion {
			choices[i].Answer = "local, this computer"
		}
	}
	return choices
}

// signInRegions are the ones that take a sign-in, which the emulator doesn't.
func signInRegions() []region {
	return slices.DeleteFunc(slices.Clone(regions), func(r region) bool { return !slices.Contains(hosts.Regions, r.name) })
}

// ChooseRegion asks which region a sign-in uses, starting on the last one if any.
func ChooseRegion(last string) (string, error) {
	regions := signInRegions()
	i := slices.IndexFunc(regions, func(r region) bool { return r.name == last })
	choose := terminal.Choose
	if i >= 0 {
		choose = func(question string, choices []terminal.Choice) (int, error) {
			return terminal.ChooseAgain(question, choices, i)
		}
	}
	picked, err := choose(regionQuestion, regionChoices(regions))
	if err != nil {
		return "", err
	}
	return regions[picked].name, nil
}

// LastRegion is the region the profile uses, or empty.
func (c *Profile) LastRegion() string { return c.regionName() }

// AnotherRegion is one to name as an example of changing to it.
func AnotherRegion(region string) string {
	if regions := signInRegions(); regions[0].name == region {
		return regions[1].name
	}
	return signInRegions()[0].name
}

// IsRegion reports whether a sign-in can use the region of that name.
func IsRegion(name string) bool {
	return slices.ContainsFunc(signInRegions(), func(r region) bool { return r.name == name })
}

// RegionNames lists the regions a sign-in can use.
func RegionNames() string {
	var names []string
	for _, r := range signInRegions() {
		names = append(names, r.name)
	}
	return strings.Join(names, ", ")
}

func savedAs(name string) string {
	if name == DefaultProfileName {
		return "Saved as your default profile"
	}
	return fmt.Sprintf("Saved as the %s profile", terminal.Clean(name))
}

// notSaved explains why the check of a new profile failed.
func notSaved(err error) error {
	var refused *refusedKeyError
	var silent *unreachableError
	var broke *outOfCreditsError
	switch {
	case errors.As(err, &broke):
		return terminal.NewMessage("this account is out of credits, so the profile wasn't saved.").Line(0).Line(0, BillingHint)
	case errors.As(err, &refused):
		return terminal.NewMessage("Scanii didn't accept this API key, so it wasn't saved. Check it and try again.")
	case errors.As(err, &silent) && isThisComputer(silent.host):
		return terminal.NewMessage("nothing is running at ", silent.host, ", so the profile wasn't saved.").
			Line(0, "Start the emulator in another terminal with ", terminal.Command("sc server"), ", then try again.")
	case errors.As(err, &silent):
		return terminal.NewMessage("couldn't reach ", silent.host, " (", silent.reason, "), so the profile wasn't saved. Check your connection and try again.")
	default:
		return terminal.NewMessage("the profile wasn't saved: ", err)
	}
}

func canceled(name string) error {
	return terminal.NewMessage("setup didn't finish, so nothing was saved. To try again, run ", terminal.Command(CreateHint(name)), ".")
}

// Ping checks that the API can be reached and accepts the profile's key, and
// reports how long it took. The name is only for the error to say how to fix it.
func (c *Profile) Ping(ctx context.Context, name string) (time.Duration, error) {
	api, err := c.Client()
	if err != nil {
		return 0, err
	}
	start := time.Now()
	result, err := api.Ping(ctx)
	if err != nil {
		return 0, Unreachable(err)
	}
	return time.Since(start), CheckStatus(&result.Response, http.StatusOK, name)
}

// SignInRefused explains the answers that only a sign-in gets, or returns nil.
func SignInRefused(resp *client.Response, profileName string) error {
	if resp.SignedInTo == "" {
		return nil
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.Code == "signed_out":
		return resp.Explain(signInEnded(profileName), "")
	case resp.Code == "mfa_required":
		return resp.Explain(terminal.NewMessage(resp.SignedInTo, " requires two-factor authentication.").
			Line(0, "Set it up in User Settings on ", hosts.Portal, ", then run ", terminal.Command(LoginHint(profileName)), " again."), "")
	}
	return nil
}

// BillingHint is what to do about an account without credits.
const BillingHint = "An account owner can change the plan in Billing on https://www.scanii.com."

// CheckStatus turns an answer with any status but want into an error that says
// what to do about it.
func CheckStatus(resp *client.Response, want int, profileName string) error {
	if resp.StatusCode != want {
		if err := SignInRefused(resp, profileName); err != nil {
			return err
		}
	}
	switch {
	case resp.StatusCode == want:
		return nil
	case resp.OutOfCredits():
		return resp.Explain(&outOfCreditsError{terminal.NewMessage("this account is out of credits.").Line(0).Line(0, BillingHint)}, "")
	case resp.StatusCode == http.StatusUnauthorized:
		return resp.Explain(&refusedKeyError{terminal.NewMessage("Scanii didn't accept this API key. Check the key and secret, then run ", terminal.Command(CreateHint(profileName)), " to save them again.")}, "")
	default:
		msg := fmt.Sprintf("Scanii answered with an error, status %d", resp.StatusCode)
		if id := resp.RequestID(); id != "" {
			msg += fmt.Sprintf(" (request ID %s)", id)
		}
		if resp.Reason != "" {
			return resp.Explain(terminal.NewMessage(msg, ": ", resp.Reason), resp.Reason)
		}
		return resp.Explain(terminal.NewMessage(msg, ". Try again in a moment."), "Scanii answered with an error. Try again in a moment.")
	}
}

// Unreachable explains a request that got no answer. It returns any other error
// as it is.
func Unreachable(err error) error {
	var failed *url.Error
	if !errors.As(err, &failed) {
		return err
	}
	u, parseErr := url.Parse(failed.URL)
	if parseErr != nil {
		return err
	}
	unreachable := &unreachableError{host: u.Host, reason: failed.Err}
	if isThisComputer(u.Host) {
		unreachable.Message = terminal.NewMessage("nothing answers at ", u.Host, " (", failed.Err, "). To start the emulator, run ", terminal.Command("sc server"), ".")
	} else {
		unreachable.Message = terminal.NewMessage("couldn't reach ", u.Host, " (", failed.Err, "). Check your connection and try again.")
	}
	return unreachable
}

// refusedKeyError is Scanii not accepting the API key.
type refusedKeyError struct{ *terminal.Message }

func (e *refusedKeyError) Unwrap() error { return e.Message }

// outOfCreditsError is Scanii accepting the key and refusing the request,
// because the account has no credits left.
type outOfCreditsError struct{ *terminal.Message }

func (e *outOfCreditsError) Unwrap() error { return e.Message }

// unreachableError is a request that got no answer.
type unreachableError struct {
	*terminal.Message
	host   string
	reason error
}

func (e *unreachableError) Unwrap() error { return e.Message }
