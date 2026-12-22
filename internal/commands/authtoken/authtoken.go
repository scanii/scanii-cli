package authtoken

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// Command returns the auth-token cobra command.
func Command(ctx context.Context, profileName *string) *cobra.Command {
	timeout := 300

	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new authentication token",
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
			token, err := callCreateAuthToken(ctx, c, timeout, *profileName)
			if err != nil {
				return err
			}

			if terminal.IsJSON() {
				return writeToken(config, token)
			}
			terminal.Print()
			terminal.Success("Token created")
			printToken(token)
			return nil
		},
	}

	createCmd.PersistentFlags().IntVarP(&timeout, "timeout", "t", 300, "Timeout for created token in seconds")

	retrieveCmd := &cobra.Command{
		Use:        "retrieve [id]",
		Args:       cli.OneArg("token", "TOKEN_ID"),
		ArgAliases: []string{"id"},
		Short:      "Retrieve an existing authentication token",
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
			token, err := callRetrieveAuthToken(ctx, c, args[0], *profileName)
			if err != nil {
				return err
			}

			if terminal.IsJSON() {
				return writeToken(config, token)
			}
			printToken(token)
			return nil
		},
	}

	deleteCmd := &cobra.Command{
		Use:        "delete [id]",
		Short:      "Delete an existing authentication token",
		Args:       cli.OneArg("token", "TOKEN_ID"),
		ArgAliases: []string{"id"},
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
			if err := callDeleteAuthToken(ctx, c, args[0], *profileName); err != nil {
				return err
			}

			if terminal.IsJSON() {
				return terminal.WriteJSON(deletedJSON{PlaceJSON: config.Place(), ID: args[0], Deleted: true})
			}
			terminal.Success("Token deleted")
			return nil
		},
	}

	cmd := &cobra.Command{
		Use:   "auth-token",
		Short: "Create a short-lived token",
		Long:  `Auth Token API operations. Detailed API documentation can be found here: https://uvasoftware.github.io/openapi/v22/#/Authentication%20Token`,
	}

	cmd.AddCommand(cli.WithJSON(createCmd))
	cmd.AddCommand(cli.WithJSON(retrieveCmd))
	cmd.AddCommand(cli.WithJSON(deleteCmd))
	return cmd
}

// tokenJSON shows a token: its ID is what goes in place of an API key.
type tokenJSON struct {
	profile.PlaceJSON
	ID        string  `json:"id"`
	CreatedAt *string `json:"created_at"`
	ExpiresAt *string `json:"expires_at"`
}

type deletedJSON struct {
	profile.PlaceJSON
	ID      string `json:"id"`
	Deleted bool   `json:"deleted"`
}

func writeToken(p *profile.Profile, token *client.AuthToken) error {
	return terminal.WriteJSON(tokenJSON{
		PlaceJSON: p.Place(),
		ID:        *token.ID,
		CreatedAt: cli.JSONTime(token.CreationDate),
		ExpiresAt: cli.JSONTime(token.ExpirationDate),
	})
}

// noToken is the answer to an ID that names no token.
func noToken(resp *client.Response) error {
	return resp.Explain(terminal.NewMessage("there's no token with this ID. It may have expired, or been deleted already."), "")
}

func callDeleteAuthToken(ctx context.Context, c *client.Client, id, profileName string) error {
	result, err := c.DeleteToken(ctx, id)
	if err != nil {
		return profile.Unreachable(err)
	}

	switch result.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return noToken(result)
	case http.StatusUnauthorized:
		return profile.CheckStatus(result, http.StatusNoContent, profileName)
	default:
		detail := fmt.Sprintf("(status %d)", result.StatusCode)
		if requestID := result.RequestID(); requestID != "" {
			detail = fmt.Sprintf("(status %d, request ID %s)", result.StatusCode, requestID)
		}
		const reason = "Scanii couldn't delete this token, so it may still work until it expires. Try again."
		return result.Explain(terminal.NewMessage(reason).Line(7, terminal.Detail(detail)), reason)
	}
}

// checkToken guards against a response that claims success without a token.
func checkToken(token *client.AuthToken) (*client.AuthToken, error) {
	if token == nil || token.ID == nil || *token.ID == "" {
		return nil, terminal.NewMessage("the API did not return a token.")
	}
	return token, nil
}

func callRetrieveAuthToken(ctx context.Context, c *client.Client, id, profileName string) (*client.AuthToken, error) {
	result, err := c.RetrieveToken(ctx, id)
	if err != nil {
		return nil, profile.Unreachable(err)
	}
	if result.StatusCode == http.StatusNotFound {
		return nil, noToken(&result.Response)
	}
	if err := profile.CheckStatus(&result.Response, http.StatusOK, profileName); err != nil {
		return nil, err
	}
	return checkToken(result.Token)
}

func callCreateAuthToken(ctx context.Context, c *client.Client, timeoutInSeconds int, profileName string) (*client.AuthToken, error) {
	form := url.Values{}
	form.Add("timeout", strconv.Itoa(timeoutInSeconds))
	result, err := c.CreateToken(ctx, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, profile.Unreachable(err)
	}
	if err := profile.CheckStatus(&result.Response, http.StatusCreated, profileName); err != nil {
		return nil, err
	}
	return checkToken(result.Token)
}

func printToken(token *client.AuthToken) {
	date := func(s *string) string {
		if s == nil {
			return ""
		}
		return terminal.Clean(terminal.FormatTime(*s))
	}
	terminal.Print()
	terminal.Fields(10, []terminal.Row{
		{Name: "ID", Value: terminal.Clean(*token.ID)},
		{Name: "Created", Value: date(token.CreationDate)},
		{Name: "Expires", Value: date(token.ExpirationDate)},
	})
}
