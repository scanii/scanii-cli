package profile

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/buildinfo"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// Command returns the profile cobra command.
func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Save an API key and region",
		Long:  "Manage multiple CLI profiles with different API credentials and endpoints",
	}

	cmd.AddCommand(cli.WithJSON(createCommand()))
	cmd.AddCommand(cli.WithJSON(listCommand()))
	cmd.AddCommand(cli.WithJSON(deleteCommand()))

	return cmd
}

func createCommand() *cobra.Command {
	var endpoint, credentials string

	cmd := &cobra.Command{
		Use:   "create [name]",
		Short: "Save an API key and region, as the default profile when no name is given",
		Args:  cli.OptionalArg("name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := DefaultProfileName
			if len(args) > 0 {
				name = args[0]
			}
			if err := validateProfileName(name); err != nil {
				return err
			}

			if endpoint == "" && credentials == "" {
				if terminal.IsJSON() {
					return terminal.NewMessage("this asks questions, which JSON output has no place for. To save a key without questions, run:").
						Line(2, terminal.Command(createHint(name, "--endpoint api-us1.scanii.com --credentials KEY:SECRET --json")))
				}
				return setUp(cmd.Context(), name)
			}

			config := &Profile{Endpoint: endpoint, Credentials: credentials}
			if err := save(name, config); err != nil {
				return err
			}
			if terminal.IsJSON() {
				return terminal.WriteJSON(createdJSON{Name: name, PlaceJSON: config.Place(), APIKey: config.APIKey()})
			}
			terminal.Success(savedAs(name) + ". The API key wasn't checked.")
			terminal.Print()
			terminal.Print("To check it, run ", terminal.Strong(CommandFor(name, "ping")), ".")
			return nil
		},
	}

	cmd.Flags().StringVarP(&endpoint, "endpoint", "e", "", "Endpoint to use, see https://docs.scanii.com/article/161-endpoints-and-regions")
	cmd.Flags().StringVarP(&credentials, "credentials", "c", "", "API credentials to use in the format key:secret")

	return cmd
}

func listCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "list [name]",
		Short: "List all profiles or show details for a specific profile",
		Args:  cli.OptionalArg("name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				name := args[0]
				config, err := Load(name)
				if err != nil {
					return err
				}
				if terminal.IsJSON() {
					return terminal.WriteJSON(listJSON{[]profileJSON{newProfileJSON(name, config)}})
				}

				key := terminal.Clean(config.APIKey())
				if config.APISecret() != "" {
					// never the secret: this output ends up in screen shares and support messages
					key += " " + terminal.Faint("(secret hidden)")
				}
				terminal.Print()
				terminal.Print(terminal.Strong(terminal.Clean(name)))
				terminal.Fields(10, []terminal.Row{
					{Name: "Endpoint", Value: terminal.Clean(config.Endpoint)},
					{Name: "API key", Value: key},
					{Name: "Created", Value: terminal.FormatTime(config.CreatedAt.Format(time.RFC3339))},
				})
				return nil
			}

			dir, err := ConfigDir()
			if err != nil {
				return err
			}

			entries, err := os.ReadDir(dir)
			if err != nil && !os.IsNotExist(err) {
				return err
			}

			var saved []named
			var unreadable []string
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
					continue
				}
				name := strings.TrimSuffix(entry.Name(), ".json")
				config, err := Load(name)
				if err != nil {
					unreadable = append(unreadable, terminal.Clean(fmt.Sprintf("can't read the %s profile: %s", name, err)))
					continue
				}
				saved = append(saved, named{name, config})
			}
			slices.SortFunc(saved, compareNames)

			if terminal.IsJSON() {
				for _, u := range unreadable {
					terminal.Warn(u)
				}
				list := listJSON{Profiles: []profileJSON{}}
				for _, p := range saved {
					list.Profiles = append(list.Profiles, newProfileJSON(p.name, p.Profile))
				}
				return terminal.WriteJSON(list)
			}
			terminal.Print()
			if len(saved) > 0 {
				printList(saved)
			} else if len(unreadable) == 0 {
				terminal.Print("There are no profiles yet. To add your API key, run ", terminal.Strong(CreateHint(DefaultProfileName)), ".")
			}
			for _, u := range unreadable {
				terminal.Warn(u)
			}
			return nil
		},
	}
}

func deleteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a profile",
		Args:  cli.OneArg("profile", "staging"),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			p, err := ConfigPath(name)
			if err != nil {
				return err
			}

			if _, err := os.Stat(p); os.IsNotExist(err) {
				return terminal.NewMessage(fmt.Sprintf("there's no %q profile. To see the ones you have, run ", name), terminal.Command("sc profile list"), ".")
			}

			err = os.Remove(p)
			if err != nil {
				return err
			}

			if terminal.IsJSON() {
				return terminal.WriteJSON(deletedJSON{Name: name, Deleted: true})
			}
			terminal.Success(fmt.Sprintf("Profile %q deleted", name))
			return nil
		},
	}
}

const DefaultProfileName = "default"

// CommandFor is the sc command that uses the named profile.
func CommandFor(name, args string) string {
	if name == DefaultProfileName {
		return "sc " + args
	}
	nameArg := terminal.Clean(name)
	if strings.HasPrefix(nameArg, "-") {
		return fmt.Sprintf("sc --profile=%s %s", shellQuote(nameArg), args)
	}
	return fmt.Sprintf("sc -p %s %s", shellQuote(nameArg), args)
}

// CreateHint is the command that creates, or saves again, the named profile.
func CreateHint(name string) string {
	return createHint(name, "")
}

func createHint(name, options string) string {
	command := "sc profile create"
	if options != "" {
		command += " " + options
	}
	if name == DefaultProfileName {
		return command
	}
	nameArg := terminal.Clean(name)
	if strings.HasPrefix(nameArg, "-") {
		return command + " -- " + shellQuote(nameArg)
	}
	command = "sc profile create " + shellQuote(nameArg)
	if options != "" {
		command += " " + options
	}
	return command
}

func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || strings.ContainsRune("._-", r))
	}) == -1 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// Profile represents a CLI profile's settings.
type Profile struct {
	Endpoint    string    `json:"endpoint"`
	CreatedAt   time.Time `json:"createdAt"`
	Version     *string   `json:"version"`
	Credentials string    `json:"credentials"`
}

// ApiKey returns the key portion of the credentials (before the colon).
func (c *Profile) APIKey() string {
	parts := strings.SplitN(c.Credentials, ":", 2)
	return parts[0]
}

// ApiSecret returns the secret portion of the credentials (after the colon).
func (c *Profile) APISecret() string {
	parts := strings.SplitN(c.Credentials, ":", 2)
	if len(parts) < 2 {
		return ""
	}
	return parts[1]
}

// Option configures the client a profile builds.
type Option func(*clientConfig)

type clientConfig struct {
	maxIdleConns int
}

// WithMaxConcurrency sizes the connection pool to the number of requests the
// caller intends to have in flight at once.
//
// Without it the transport keeps Go's default of two idle connections per host,
// so a run that uploads dozens of files at a time closes all but two of its
// connections the moment they go idle and opens fresh ones — paying a DNS
// lookup, a TCP connect and a TLS handshake per file that the API never sees in
// its own timings.
func WithMaxConcurrency(n int) Option {
	return func(cfg *clientConfig) {
		if n < 1 {
			return
		}
		cfg.maxIdleConns = n
	}
}

// isThisComputer reports whether endpoint, a host with an optional port, is this
// computer, the only place credentials may be sent to without TLS. It parses the
// endpoint the way the HTTP client will, so that "localhost.example.com" or
// "localhost:4000@example.com" cannot pass for localhost.
func isThisComputer(endpoint string) bool {
	u, err := url.Parse("http://" + endpoint)
	if err != nil {
		return false
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1":
		return true
	case "::1":
		return strings.HasPrefix(u.Host, "[")
	default:
		return false
	}
}

// Client returns an API client for the profile's endpoint and credentials.
func (c *Profile) Client(opts ...Option) (*client.Client, error) {
	scheme := "https"
	if isThisComputer(c.Endpoint) {
		scheme = "http"
	}
	dest := fmt.Sprintf("%s://%s/v2.2", scheme, c.Endpoint)

	// a command that makes one request has nothing to pool, so the default is
	// what the transport would have used anyway
	cfg := clientConfig{maxIdleConns: http.DefaultMaxIdleConnsPerHost}
	for _, o := range opts {
		o(&cfg)
	}

	return client.New(dest,
		client.WithRequestEditorFn(func(ctx context.Context, req *http.Request) error {
			req.SetBasicAuth(c.APIKey(), c.APISecret())
			req.Header.Set("User-Agent", buildinfo.UserAgent())
			return nil
		}),
		// The Scanii API has a maximum processing time of 30 minutes per request.
		// We use transport-level timeouts instead of http.Client.Timeout so that
		// the upload transfer time is not counted against the deadline.
		client.WithHTTPClient(&http.Client{
			Transport: &http.Transport{
				DialContext:           (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 30 * time.Minute,
				// there is only ever one host in play, so the two limits are the
				// same number — capping the total below the per-host figure would
				// quietly undo it
				MaxIdleConns:        cfg.maxIdleConns,
				MaxIdleConnsPerHost: cfg.maxIdleConns,
			},
		}),
	)
}

// ConfigDir returns the base directory for storing profiles.
func ConfigDir() (string, error) {
	dirname, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dirname, ".config", "scanii-cli"), nil
}

// ConfigPath returns the full path to a profile's JSON file.
func ConfigPath(profileName string) (string, error) {
	if (profileName != "" && filepath.Base(profileName) != profileName) || filepath.VolumeName(profileName) != "" {
		return "", terminal.NewMessage("profile names can't contain path separators.")
	}
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, profileName+".json"), nil
}

func validateProfileName(profileName string) error {
	if profileName == "" {
		return terminal.NewMessage("profile names can't be empty.")
	}
	if profileName == "." || profileName == ".." ||
		filepath.Base(profileName) != profileName || filepath.VolumeName(profileName) != "" {
		return terminal.NewMessage("profile names can't contain path separators.")
	}
	return nil
}

// EnsureConfigDir creates the config directory if it does not exist.
func EnsureConfigDir() error {
	dir, err := ConfigDir()
	if err != nil {
		return err
	}
	return os.MkdirAll(dir, 0755) // #nosec G301 -- the profile files inside are written 0600
}

// Load reads and parses a profile by name.
func Load(profileName string) (*Profile, error) {
	config := &Profile{}

	cp, err := ConfigPath(profileName)
	if err != nil {
		return nil, err
	}

	slog.Debug("loading config", "path", cp, "profile", profileName)

	fd, err := os.Open(cp) // #nosec G304 -- the profile the user named with -p, under their own config directory
	if err != nil {
		if os.IsNotExist(err) {
			if profileName == DefaultProfileName {
				return nil, terminal.NewMessage("sc isn't set up yet. To add your API key, run ", terminal.Command(CreateHint(profileName)), ".")
			}
			return nil, terminal.NewMessage(fmt.Sprintf("there's no %q profile. To create it, run ", profileName), terminal.Command(CreateHint(profileName)), ".")
		}
		return nil, err
	}
	defer fd.Close()

	contents, err := io.ReadAll(fd)
	if err != nil {
		return nil, err
	}

	err = json.Unmarshal(contents, &config)
	if err != nil {
		return nil, err
	}
	if config == nil {
		return nil, fmt.Errorf("profile file contains null")
	}

	return config, nil
}

// save writes a profile to disk, setting the CreatedAt timestamp.
func save(profileName string, config *Profile) error {
	if err := validateProfileName(profileName); err != nil {
		return err
	}
	config.CreatedAt = time.Now()

	if err := EnsureConfigDir(); err != nil {
		return err
	}

	cp, err := ConfigPath(profileName)
	if err != nil {
		return err
	}

	js, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}

	err = os.WriteFile(cp, js, 0600)
	if err != nil {
		return err
	}

	slog.Debug("config saved", "path", cp, "profile", profileName)
	return nil
}
