package file

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/client"
	profile2 "github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

func deleteCommand(ctx context.Context, profileName *string, perf *bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:        "delete [flags] [id]",
		Short:      "Delete a previously created processing result",
		Args:       cli.OneArg("result", "RESULT_ID"),
		ArgAliases: []string{"id"},
		RunE: func(_ *cobra.Command, args []string) error {
			profile, err := profile2.Load(*profileName)
			if err != nil {
				return err
			}
			terminal.AccountHeader(profile.Endpoint, profile.APIKey())
			c, err := profile.Client()
			if err != nil {
				return err
			}

			start := time.Now()
			timings := &perfReport{}
			if *perf {
				defer func() { timings.print(time.Since(start)) }()
			}
			_, err = callFileDelete(ctx, c, args[0], timings)
			if err != nil {
				return err
			}
			if terminal.IsJSON() {
				return terminal.WriteJSON(deletedJSON{PlaceJSON: profile.Place(), ID: args[0], Deleted: true, Performance: timings.json(*perf)})
			}
			terminal.Success(fmt.Sprintf("Processing result %s deleted", terminal.Clean(args[0])))
			return nil
		},
	}

	return cli.WithJSON(cmd)
}

func callFileDelete(ctx context.Context, c *client.Client, id string, timings *perfReport) (bool, error) {
	if id == "" {
		return false, fmt.Errorf("id cannot be empty")
	}

	slog.Debug("deleting file", "id", id)

	resp, err := c.DeleteFile(ctx, id)
	if err != nil {
		return false, profile2.Unreachable(err)
	}
	if timings != nil {
		timings.addResponse(&resp.Response)
	}
	if resp.StatusCode != http.StatusNoContent {
		slog.Debug("failed to delete processing result", "id", id, "status", resp.StatusCode)
		return false, resp.Explain(fmt.Errorf("failed to delete processing result %s, status code %d", id, resp.StatusCode), "")
	}
	return true, nil
}

func deleteTraceCommand(ctx context.Context, profileName *string, perf *bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete-trace [flags] [id]",
		Short: "Delete the processing trace for a file",
		Args:  cli.OneArg("result", "RESULT_ID"),
		RunE: func(_ *cobra.Command, args []string) error {
			profile, err := profile2.Load(*profileName)
			if err != nil {
				return err
			}
			terminal.AccountHeader(profile.Endpoint, profile.APIKey())
			c, err := profile.Client()
			if err != nil {
				return err
			}
			start := time.Now()
			timings := &perfReport{}
			resp, err := c.DeleteFileTrace(ctx, args[0])
			if err == nil {
				timings.addResponse(&resp.Response)
			}
			if *perf {
				defer func() { timings.print(time.Since(start)) }()
			}
			if err != nil {
				return profile2.Unreachable(err)
			}
			if resp.StatusCode != http.StatusNoContent {
				return statusError(&resp.Response, *profileName)
			}
			if terminal.IsJSON() {
				return terminal.WriteJSON(deletedJSON{PlaceJSON: profile.Place(), ID: args[0], Deleted: true, Performance: timings.json(*perf)})
			}
			terminal.Success(fmt.Sprintf("Processing trace %s deleted", terminal.Clean(args[0])))
			return nil
		},
	}
	return cli.WithJSON(cmd)
}
