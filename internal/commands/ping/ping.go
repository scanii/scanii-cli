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
	APIKey     string `json:"api_key"`
	DurationMS int64  `json:"duration_ms"`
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
			terminal.AccountHeader(config.Endpoint, config.APIKey())

			took, err := config.Ping(ctx, *profileName)
			if err != nil {
				return err
			}
			if terminal.IsJSON() {
				return terminal.WriteJSON(pingJSON{PlaceJSON: config.Place(), APIKey: config.APIKey(), DurationMS: took.Milliseconds()})
			}
			terminal.Success(fmt.Sprintf("Connected to %s in %s", config.Region(), terminal.FormatDuration(took)))
			return nil
		},
	}
	return cli.WithJSON(cmd)
}
