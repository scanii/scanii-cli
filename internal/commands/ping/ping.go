package ping

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// Command returns the ping cobra command.
func Command(ctx context.Context, profileName *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ping",
		Short: "API operations for the ping resource",
		Long:  `Ping API operation. Detailed API documentation can be found here: https://uvasoftware.github.io/openapi/v22/#/General/ping`,
		RunE: func(cmd *cobra.Command, args []string) error {
			config, err := profile.Load(*profileName)
			if err != nil {
				return err
			}
			terminal.Info(fmt.Sprintf("Using endpoint: %s and API key: %s", config.Endpoint, config.APIKey()))

			c, err := config.Client()
			if err != nil {
				return err
			}
			startTime := time.Now()
			result, err := c.Ping(ctx)
			if err != nil {
				return err
			}
			if err := checkStatus(&result.Response, *profileName); err != nil {
				return err
			}
			terminal.Success(fmt.Sprintf("Ping successful in %s using endpoint %s", terminal.FormatDuration(time.Since(startTime)), config.Endpoint))
			return nil
		},
	}
	return cmd
}

// checkStatus reports a ping the API did not answer with a 200. A refused key
// is by far the likeliest, so it says how to fix one.
func checkStatus(resp *client.Response, profileName string) error {
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized:
		//lint:ignore ST1005 Scanii is a name, and the message is shown as a sentence
		return fmt.Errorf("Scanii didn't accept this API key. Check the key and secret, then run %s to save them again", profile.CreateHint(profileName))
	default:
		msg := fmt.Sprintf("unexpected http response status: %d", resp.StatusCode)
		if id := resp.RequestID(); id != "" {
			msg = fmt.Sprintf("%s (request id %s)", msg, id)
		}
		return errors.New(msg)
	}
}
