package login

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/hosts"
	"github.com/uvasoftware/scanii-cli/internal/portal"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

const (
	// codeTime is how long a code lasts, and grace how much longer sc asks, for
	// one approved at the last moment.
	codeTime = 15 * time.Minute
	grace    = time.Minute
	// In seconds: sc asks for the answer this often, waits this much longer each
	// time it is told to slow down, and never longer than maxWait.
	defaultWait = 5
	slowDown    = 5
	maxWait     = 30
)

// Second is what the waits between asking are counted in. Tests shorten it.
var Second = time.Second

// pace is how long to wait between asking for the answer (RFC 8628 section
// 3.5).
type pace struct{ base, wait time.Duration }

func newPace(seconds int) pace {
	if seconds <= 0 {
		seconds = defaultWait
	}
	seconds = min(seconds, maxWait)
	base := time.Duration(seconds) * Second
	return pace{base, base}
}

// next takes the error of the last time into account.
func (p *pace) next(err error) {
	switch {
	case errors.Is(err, portal.ErrPending):
		p.wait = p.base
	case errors.Is(err, portal.ErrSlowDown):
		p.base = min(p.base+slowDown*Second, maxWait*Second)
		p.wait = p.base
	default:
		// no answer, or one that may pass
		p.wait = min(2*p.wait, maxWait*Second)
	}
}

// withCode gets a sign-in with a one-time code (RFC 8628), which the person types
// in a browser on any computer, and saves it with keep. command opens a browser
// on this one, and is nil where there's none.
func withCode(ctx context.Context, command []string, name, account string, keep func(*portal.SignIn) error) (*portal.SignIn, error) {
	code, err := portal.RequestCode(ctx, account)
	if err != nil {
		return nil, terminal.NewMessage("couldn't start the sign-in with ", hosts.Name(hosts.Portal), " (", reason(err), "). To try again, run ", terminal.Command(profile.LoginHint(name)), ".")
	}
	lasts := time.Duration(code.ExpiresIn) * time.Second
	if lasts <= 0 || lasts > codeTime {
		lasts = codeTime
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// sc's own address, never one a server sent
	link := hosts.Portal + "/device"
	// standard output is for the result alone with --json
	say := terminal.Print
	if terminal.IsJSON() {
		say = func(parts ...string) { terminal.Say(strings.Join(parts, "")) }
	}
	say("Your code: ", terminal.Strong(terminal.Clean(code.UserCode)))
	say("It works once, for ", strconv.Itoa(int(lasts.Minutes())), " minutes. Don't share it.")
	say()

	stopKeys := func() {}
	if command != nil && !terminal.IsJSON() && terminal.CanAsk() {
		// an Enter pressed before the question isn't an answer to it
		terminal.DiscardTyped()
		say("Press Enter to open ", link, " and type it there.")
		keys, stop := context.WithCancel(ctx)
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			if terminal.WaitForEnter(keys) {
				open(command, link)
			}
		}()
		// the next question must not share the keyboard with this one
		stopKeys = func() { stop(); <-stopped }
	} else {
		say("Open ", link, " on any computer or phone, and type it there.")
	}
	defer stopKeys()
	say()

	spinner := terminal.NewSpinner("Waiting for you to approve it in the browser (Ctrl+C to cancel)")
	defer spinner.Stop()

	deadline := time.After(lasts + grace)
	p := newPace(code.Interval)
	for {
		select {
		case <-time.After(p.wait):
		case <-deadline:
			return nil, refused(portal.ErrExpired, name)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		// between the two, a token is alive that nothing else knows of
		release := cli.Hold()
		in, err := portal.Collect(ctx, code.DeviceCode)
		if err == nil {
			spinner.Stop()
			err = keep(in)
			release()
			return in, err
		}
		release()
		var denied *portal.DeniedError
		var gone *portal.RefusedError
		if errors.As(err, &denied) || errors.As(err, &gone) || errors.Is(err, portal.ErrExpired) {
			return nil, refused(err, name)
		}
		p.next(err)
	}
}

// refused says why there's no sign-in.
func refused(err error, name string) error {
	again := terminal.Command(profile.LoginHint(name))
	var denied *portal.DeniedError
	switch {
	case errors.Is(err, portal.ErrExpired):
		return terminal.NewMessage("the code expired, so the sign-in didn't finish.").
			Line(0, "Run ", again, " again for a new one, or use an API key.")
	case !errors.As(err, &denied):
		return terminal.NewMessage("sign-in didn't finish, so nothing was saved. To try again, run ", again, ".")
	}
	switch denied.Reason {
	case "canceled":
		return terminal.NewMessage("the sign-in was canceled in the browser.").
			Line(0, "Changed your mind? Run ", again, " again.")
	case "two_factor_required":
		who := "your account requires"
		if denied.Account != "" {
			who = terminal.Clean(denied.Account) + " requires"
		}
		return terminal.NewMessage(who, " two-factor authentication. Set it up in your browser, then run ", again, " again.")
	}
	return terminal.NewMessage("sign-in didn't finish. See your browser.")
}

// reason is an error without the address of the request it's about.
func reason(err error) error {
	var failed *url.Error
	if errors.As(err, &failed) {
		return failed.Err
	}
	return err
}
