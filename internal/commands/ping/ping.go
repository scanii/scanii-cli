package ping

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

type pingJSON struct {
	profile.PlaceJSON
	APIKey     *string               `json:"api_key"`
	SignedIn   *profile.SignedInJSON `json:"signed_in"`
	DurationMS int64                 `json:"duration_ms"`
}

// Command returns the ping cobra command.
func Command(ctx context.Context, profileName *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ping",
		Short: "Check your connection and API key",
		Long:  `Check your connection and API key. Detailed API documentation can be found here: https://uvasoftware.github.io/openapi/v22/#/General/ping`,
		RunE: func(cmd *cobra.Command, args []string) error {
			config, err := profile.Load(*profileName)
			if err != nil {
				return err
			}
			config.ShowHeader()

			took, err := config.Ping(ctx, *profileName)
			if err != nil {
				return err
			}
			if terminal.IsJSON() {
				key, signedIn := config.Who()
				return terminal.WriteJSON(pingJSON{PlaceJSON: config.Place(), APIKey: key, SignedIn: signedIn, DurationMS: took.Milliseconds()})
			}
			if config.SignIn != nil {
				terminal.Success("Connected in " + terminal.FormatDuration(took))
				return nil
			}
			terminal.Success(fmt.Sprintf("Connected to %s in %s", config.Region(), terminal.FormatDuration(took)))
			return nil
		},
	}
	return cli.WithJSON(cmd)
}
