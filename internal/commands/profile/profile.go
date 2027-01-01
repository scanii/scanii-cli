package profile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/buildinfo"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/hosts"
	"github.com/uvasoftware/scanii-cli/internal/portal"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// Command returns the profile cobra command.
func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Save API keys and pick your default profile",
		Long: `Save API keys and pick your default profile.
Each profile has an API key or a sign-in, and a region. Commands use your default profile, or another one with -p NAME.`,
	}

	cmd.AddCommand(cli.WithJSON(createCommand()))
	cmd.AddCommand(cli.WithJSON(selectCommand()))
	cmd.AddCommand(cli.WithJSON(listCommand()))
	cmd.AddCommand(cli.WithJSON(deleteCommand()))

	return cmd
}

func createCommand() *cobra.Command {
	var endpoint, credentials string

	cmd := &cobra.Command{
		Use:   "create [name]",
		Short: "Save an API key and region, in the profile named default when no name is given",
		Args:  cli.OptionalArg("name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := DefaultProfileName
			if len(args) > 0 {
				name = args[0]
			}
			if err := ValidateName(name); err != nil {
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
			PrintSelectHint(name)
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
					return terminal.WriteJSON(listJSON{[]profileJSON{newProfileJSON(name, config, IsInUse(name))}})
				}

				if config.SignIn != nil {
					printSignIn(name, config)
					return nil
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

			saved, unreadable, err := readAll()
			if err != nil {
				return err
			}
			if terminal.IsJSON() {
				for _, u := range unreadable {
					terminal.Warn(u.String())
				}
				list := listJSON{Profiles: []profileJSON{}}
				// once, so that a pick at this moment can't mark two of them
				current, currentErr := InUse()
				for _, p := range saved {
					list.Profiles = append(list.Profiles, newProfileJSON(p.name, p.Profile, currentErr == nil && p.name == current))
				}
				return terminal.WriteJSON(list)
			}
			terminal.Print()
			if len(saved) > 0 {
				printList(saved, unreadable)
			} else if len(unreadable) == 0 {
				terminal.Print("There are no profiles yet. To add your API key, run ", terminal.Strong(CreateHint(DefaultProfileName)), ".")
			}
			for _, u := range unreadable {
				terminal.Warn(u.String())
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

			forget(name)
			config, err := read(name)
			if errors.Is(err, fs.ErrNotExist) || err == nil && config.unused() && len(config.Leftover) > 0 {
				return terminal.NewMessage(fmt.Sprintf("there's no %q profile. To see the ones you have, run ", name), terminal.Command("sc profile list"), ".")
			}

			if err != nil {
				// a file that can't be read has no sign-in to end
				err = os.Remove(p)
			} else {
				err = remove(name)
			}
			if err != nil {
				return err
			}

			wasInUse, err := deselect(name)
			if err != nil {
				return terminal.NewMessage(fmt.Sprintf("the %q profile was deleted, but sc couldn't check if it was your default: ", name), err).
					Line(0, "If it was, pick another one with ", terminal.Command("sc profile select"), ".")
			}
			if terminal.IsJSON() {
				j := deletedJSON{Name: name, Deleted: true}
				if current, err := InUse(); err == nil {
					j.DefaultProfile = &current
				}
				return terminal.WriteJSON(j)
			}
			terminal.Success(fmt.Sprintf("Profile %q deleted", name))
			if wasInUse {
				printBackToDefault()
			}
			return nil
		},
	}
}

// printBackToDefault says which profile is used now that the selected one is gone.
func printBackToDefault() {
	terminal.Print()
	if _, err := Load(DefaultProfileName); err != nil {
		terminal.Print("It was your default profile. To pick another one, run ", terminal.Strong("sc profile select"), ".")
		return
	}
	terminal.Print("It was your default profile. Now that is ", terminal.Strong(DefaultProfileName), " again. To pick another one, run ", terminal.Strong("sc profile select"), ".")
}

func remove(name string) error {
	e, err := Edit(name)
	if err != nil {
		return err
	}
	defer e.Close()
	if err := e.SignOut(); err != nil {
		return err
	}
	e.Tidy(context.Background(), tidyTimeout)
	return nil
}

// DefaultProfileName is the profile in use until another one is selected, see InUse.
const DefaultProfileName = "default"

// CommandFor is the sc command that uses the named profile, without -p for the one
// in use.
func CommandFor(name, args string) string {
	if IsInUse(name) {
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

func deleteHint(name string) string { return argHint("delete", name) }

// argHint is the "sc profile" command that takes the name as its argument.
func argHint(command, name string) string {
	arg := shellQuote(terminal.Clean(name))
	if strings.HasPrefix(name, "-") {
		arg = "-- " + arg
	}
	return "sc profile " + command + " " + arg
}

// CreateWithKeyHint is the command that saves a key in the named profile without
// asking for it.
func CreateWithKeyHint(name string) string {
	return createHint(name, "--endpoint api-us1.scanii.com --credentials KEY:SECRET")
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
	// SignIn is there in place of Credentials after "sc login".
	SignIn *SignIn `json:"signIn,omitempty"`
	// Leftover are tokens the profile doesn't use, or not yet: they are signed out
	// and removed from here when their time comes, see Tidy.
	Leftover []StoredToken `json:"leftover,omitempty"`
	TidiedAt time.Time     `json:"tidiedAt,omitzero"`

	name string
}

// Name is the name the profile was loaded with.
func (c *Profile) Name() string { return c.name }

// ShowHeader opens the output of a command that uses the profile.
func (c *Profile) ShowHeader() {
	if c.SignIn != nil {
		terminal.AccountHeader(c.Endpoint, fmt.Sprintf("signed in as %s on %s", c.SignIn.Email, c.SignIn.AccountName))
		return
	}
	terminal.AccountHeader(c.Endpoint, "API key "+c.APIKey())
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
	var token portal.Secret
	if c.SignIn != nil {
		var err error
		if token, err = c.SignIn.token(context.Background(), c.name); err != nil {
			return nil, err
		}
	}
	return c.client(token, opts...)
}

func (c *Profile) client(token portal.Secret, opts ...Option) (*client.Client, error) {
	scheme := "https"
	if isThisComputer(c.Endpoint) {
		scheme = "http"
	}
	dest := fmt.Sprintf("%s://%s/v2.2", scheme, c.Endpoint)
	authorize := func(req *http.Request) { req.SetBasicAuth(c.APIKey(), c.APISecret()) }
	var signedIn []client.ClientOption
	if c.SignIn != nil {
		// from the region: anything can have written the endpoint in the file
		address, err := hosts.APIFor(c.SignIn.Region)
		if err != nil {
			return nil, terminal.NewMessage("this profile's file is damaged or was changed outside sc: ", err, ". Run ", terminal.Command(LoginHint(c.name)), " to sign in again.")
		}
		dest = address + "/v2.2"
		authorize = func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+string(token)) }
		signedIn = append(signedIn, client.WithSignIn(c.SignIn.AccountName, c.noteAnswer()))
	}

	// a command that makes one request has nothing to pool, so the default is
	// what the transport would have used anyway
	cfg := clientConfig{maxIdleConns: http.DefaultMaxIdleConnsPerHost}
	for _, o := range opts {
		o(&cfg)
	}

	return client.New(dest, append(signedIn,
		client.WithRequestEditorFn(func(ctx context.Context, req *http.Request) error {
			authorize(req)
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
	)...)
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

// ValidateName refuses a name that a profile can't have.
func ValidateName(profileName string) error {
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
	return os.MkdirAll(dir, 0700)
}

// Load reads and parses a profile by name.
func Load(profileName string) (*Profile, error) {
	config, err := read(profileName)
	if errors.Is(err, fs.ErrNotExist) || err == nil && config.unused() && len(config.Leftover) > 0 {
		return nil, notThere(profileName)
	}
	var explained *terminal.Message
	if err != nil && !errors.As(err, &explained) {
		message := terminal.NewMessage("sc can't read the ", profileName, " profile: ", err, ".")
		// a file that can't be opened may have a good key in it
		if notOpened := (*fs.PathError)(nil); !errors.As(err, &notOpened) {
			message.Line(0, "To start over, delete it: ", terminal.Command(deleteHint(profileName)))
		}
		err = message
	}
	if err != nil {
		return nil, err
	}
	config.name = profileName
	return config, nil
}

// LoadWithKey is Load for a command that a sign-in can't run. The command is how
// the error repeats it.
func LoadWithKey(profileName, command string) (*Profile, error) {
	config, err := Load(profileName)
	if err != nil || config.SignIn == nil {
		return config, err
	}
	return nil, terminal.NewMessage("this command needs an API key, and this profile is signed in as ", config.SignIn.Email, ".").
		Line(0, "Use a profile with an API key: ", terminal.Command("sc -p NAME "+command))
}

// read parses the file of a profile.
func read(profileName string) (*Profile, error) {
	config := &Profile{}

	cp, err := ConfigPath(profileName)
	if err != nil {
		return nil, err
	}

	slog.Debug("loading config", "path", cp, "profile", profileName)

	fd, err := os.Open(cp) // #nosec G304 -- the profile the user named with -p, under their own config directory
	if err != nil {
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

// save writes the API key and the endpoint of a profile, setting the CreatedAt
// timestamp. A sign-in it replaces is signed out.
func save(profileName string, config *Profile) error {
	if err := ValidateName(profileName); err != nil {
		return err
	}
	config.CreatedAt = time.Now()

	if _, err := read(profileName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		// a file that can't be read is replaced like any other
		path, err := ConfigPath(profileName)
		if err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	e, err := Edit(profileName)
	if err != nil {
		return err
	}
	defer e.Close()
	e.dropSignIn()
	e.Endpoint, e.Credentials, e.Version, e.CreatedAt = config.Endpoint, config.Credentials, config.Version, config.CreatedAt
	if err := e.write(); err != nil {
		return err
	}
	e.Tidy(context.Background(), tidyTimeout)
	return nil
}
