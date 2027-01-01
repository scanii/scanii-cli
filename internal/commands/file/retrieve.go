package file

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/client"
	profile2 "github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/hosts"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

func retrieveCommand(ctx context.Context, profileName *string, perf *bool) *cobra.Command {
	var wait int

	cmd := &cobra.Command{
		Use:        "retrieve [flags] [id]",
		Short:      "Get a result",
		Args:       cli.OneArg("result", "RESULT_ID"),
		ArgAliases: []string{"id"},
		RunE: func(cmd *cobra.Command, args []string) error {

			profile, err := profile2.Load(*profileName)
			if err != nil {
				return err
			}
			profile.ShowHeader()
			c, err := profile.Client()
			if err != nil {
				return err
			}

			// with --wait this covers every poll, so the summary reports the mean
			start := time.Now()
			timings := &perfReport{}
			defer func() {
				if *perf {
					timings.print(time.Since(start))
				}
			}()

			result, err := callFileRetrieve(ctx, c, args[0], wait, *profileName, timings)
			if err != nil {
				return err
			}
			if terminal.IsJSON() {
				return writeOne(profile, result, time.Since(start), timings.json(*perf), nil)
			}
			return printStored(result, *profileName)
		},
	}

	cmd.PersistentFlags().IntVarP(&wait, "wait", "w", 0, "Seconds to poll for the result before giving up")

	return cli.WithJSON(cmd)
}

// printStored shows a result that was asked for by its ID, and returns the error
// the command ends with.
func printStored(f *resultRecord, profileName string) error {
	terminal.Print()
	switch {
	case f.err != nil:
		var more []string
		// without a name, the ID is what the command was given
		if f.path != "" && f.id != "" {
			more = append(more, terminal.Faint("ID "+terminal.Clean(f.id)))
		}
		printFailedOne(f, more...)
		return terminal.ErrShown
	case f.pending:
		terminal.Print("The result isn't ready yet. To wait for it, run:")
		terminal.Print("  ", terminal.Strong(waitHint(profileName, terminal.Clean(f.id))))
	default:
		printResult(f, true)
	}
	return nil
}

func waitHint(profileName, id string) string {
	return retrieveHint(profileName, "--wait 30 "+id)
}

// maxPollDelay is the longest time between two questions for the same result.
const maxPollDelay = 2 * time.Second

// callFileRetrieve gets a result by its ID, asking again for up to wait seconds
// while there is none. Without a wait, the result can come back pending.
func callFileRetrieve(ctx context.Context, c *client.Client, id string, wait int, profileName string, timings *perfReport) (*resultRecord, error) {
	deadline := time.Now().Add(time.Duration(wait) * time.Second)
	delay := 100 * time.Millisecond
	limit := terminal.Plural(uint64(max(wait, 0)), "second") // #nosec G115 -- never negative
	if wait > 0 {
		spinner := terminal.NewSpinner("Waiting for the result, for up to " + limit)
		defer spinner.Stop()
	}

	for {
		slog.Debug("retrieving file", "id", id)

		resp, err := c.RetrieveFile(ctx, id)
		if err != nil {
			return nil, profile2.Unreachable(err)
		}
		timings.addResponse(&resp.Response)

		notFound := resp.StatusCode == http.StatusNotFound
		switch {
		case resp.StatusCode == http.StatusOK:
			result := &resultRecord{requestID: resp.RequestID()}
			result.fill(resp.Result)
			if result.err != nil || !result.pending || wait <= 0 {
				return result, nil
			}
		// a refused key will not be accepted on the next poll either
		case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden, wait <= 0 && !notFound:
			return nil, statusError(&resp.Response, profileName)
		case wait <= 0 && resp.SignedInTo != "":
			return nil, resp.Explain(terminal.NewMessage("none of your scans has this ID. When you're signed in, sc only finds scans you ran.").
				Line(0, "If you just sent it, the result may not be ready. Wait for it with ", terminal.Command("--wait 30"), ".").
				Line(0, "To see everyone's scans, open Content ID on ", hosts.Portal, "."), "")
		case wait <= 0:
			return nil, resp.Explain(terminal.NewMessage("there's no result for this ID yet. If you just sent the file, wait for it with:").
				Line(2, terminal.Command(waitHint(profileName, id))).
				Line(0).
				Line(0, "If you sent it a while ago, check the ID and that you're using the same region."), "")
		}

		if !time.Now().Before(deadline) {
			m := terminal.NewMessage("there's still no result after ", limit, ". To keep waiting, run:").
				Line(2, terminal.Command(waitHint(profileName, id)))
			switch {
			case notFound:
				m.Line(0).Line(0, "If you sent it a while ago, check the ID and that you're using the same region.")
			case resp.StatusCode != http.StatusOK:
				m.Line(0).Line(0, "The last answer was: ", statusError(&resp.Response, profileName))
			}
			if resp.StatusCode == http.StatusOK {
				return nil, m
			}
			return nil, resp.Explain(m, "")
		}

		// most results are ready at once, and the others take a while
		time.Sleep(min(delay, max(time.Until(deadline), 0)))
		delay = min(delay*3/2, maxPollDelay)
	}
}
