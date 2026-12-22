package account

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// creditsBarCells is the width of the bar that shows the credits left.
const creditsBarCells = 38

// Command returns the account cobra command.
func Command(ctx context.Context, profileName *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "account",
		Short: "See your account, API keys and users",
		Long:  `See your account, API keys and users. Detailed API documentation can be found here: https://uvasoftware.github.io/openapi/v22/#/General/account`,
		RunE: func(cmd *cobra.Command, args []string) error {
			config, err := profile.Load(*profileName)
			if err != nil {
				return err
			}
			terminal.AccountHeader(config.Endpoint, config.APIKey())

			c, err := config.Client()
			if err != nil {
				return err
			}

			account, err := callAccountEndpoint(ctx, c, *profileName)
			if err != nil {
				return err
			}

			if terminal.IsJSON() {
				return terminal.WriteJSON(newAccountJSON(config, account))
			}
			printAccount(account)
			return nil
		},
	}

	return cli.WithJSON(cmd)
}

func callAccountEndpoint(ctx context.Context, c *client.Client, profileName string) (*client.AccountInfo, error) {
	result, err := c.Account(ctx)
	if err != nil {
		return nil, profile.Unreachable(err)
	}
	if err := profile.CheckStatus(&result.Response, http.StatusOK, profileName); err != nil {
		return nil, err
	}
	if result.Account == nil {
		return nil, terminal.NewMessage("the API did not return an account.")
	}
	return result.Account, nil
}

func printAccount(a *client.AccountInfo) {
	terminal.Print()
	if a.Name != nil {
		terminal.Print(terminal.Strong(terminal.Clean(*a.Name)))
	}
	if a.Balance != nil {
		terminal.Print("  Credits    ", credits(a))
	}
	if a.CreationDate != nil {
		terminal.Print("  Created    ", date(a.CreationDate))
	}

	if a.Keys != nil && len(*a.Keys) > 0 {
		terminal.Print()
		terminal.Print(terminal.Strong("API keys"))
		var rows [][]string
		for _, name := range slices.Sorted(maps.Keys(*a.Keys)) {
			key := (*a.Keys)[name]
			active := ""
			if key.Active != nil {
				active = map[bool]string{true: "Yes", false: "No"}[*key.Active]
			}
			rows = append(rows, []string{terminal.Clean(name), active, date(key.LastSeenDate), detects(key.DetectionCategoriesEnabled)})
		}
		terminal.Table("  ", []string{"Key", "Active", "Last used", "Detects"}, rows)
	}

	if a.Users != nil && len(*a.Users) > 0 {
		terminal.Print()
		terminal.Print(terminal.Strong("Users"))
		var rows [][]string
		for _, email := range slices.Sorted(maps.Keys(*a.Users)) {
			rows = append(rows, []string{terminal.Clean(email), date((*a.Users)[email].LastLogin)})
		}
		terminal.Table("  ", []string{"Email", "Last sign-in"}, rows)
	}
}

// credits shows how many are left, against what the account started with when
// the API says so.
func credits(a *client.AccountInfo) string {
	left := terminal.FormatNumber(int64(*a.Balance))
	if a.StartingBalance == nil || *a.StartingBalance <= 0 {
		return left + " left"
	}
	text := fmt.Sprintf("%s of %s left", left, terminal.FormatNumber(int64(*a.StartingBalance)))
	if !terminal.IsTTY() {
		return text
	}
	return terminal.Bar(float64(*a.Balance), float64(*a.StartingBalance), creditsBarCells) + "  " + text
}

func date(s *string) string {
	if s == nil || *s == "" {
		return "Never"
	}
	return terminal.Clean(terminal.FormatDate(*s))
}

// detects names the categories an API key looks for, as in "Malware, unsafe
// images".
func detects(categories *[]string) string {
	if categories == nil {
		return ""
	}
	names := make([]string, 0, len(*categories))
	for _, c := range *categories {
		if c == "unsafe_image" {
			c = "unsafe images"
		}
		names = append(names, strings.ReplaceAll(c, "_", " "))
	}
	s := terminal.Clean(strings.Join(names, ", "))
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
