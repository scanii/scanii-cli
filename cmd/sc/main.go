package main

import (
	"context"
	"errors"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/buildinfo"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/commands/account"
	"github.com/uvasoftware/scanii-cli/internal/commands/authtoken"
	"github.com/uvasoftware/scanii-cli/internal/commands/file"
	"github.com/uvasoftware/scanii-cli/internal/commands/login"
	"github.com/uvasoftware/scanii-cli/internal/commands/ping"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/commands/server"
	"github.com/uvasoftware/scanii-cli/internal/log"
	"github.com/uvasoftware/scanii-cli/internal/terminal"

	"log/slog"
	"os"
	"slices"
	"strings"
)

var (
	verbose    bool
	profileArg string
)

func main() {
	if terminal.WantsJSON(os.Args[1:]) {
		terminal.UseJSON()
	}
	err := rootCommand().ExecuteContext(context.Background())
	if err == nil && terminal.IsJSON() && !terminal.JSONWritten() {
		// help, for one: without a document, a script must not see a success
		err = terminal.NewMessage("this has no JSON output. Run it without ", terminal.Command("--json"), ".")
	}
	if err != nil {
		if !errors.Is(err, terminal.ErrShown) {
			printError(err)
		}
		cli.RunBeforeExit()
		os.Exit(1)
	}
	cli.RunBeforeExit()
}

// usesProfile reports whether a command needs to know which profile to use. The
// others work, and can fix it, when sc can't tell.
func usesProfile(cmd *cobra.Command) bool {
	for cmd.HasParent() && cmd.Parent().HasParent() {
		cmd = cmd.Parent()
	}
	return !slices.Contains([]string{"profile", "server", "version", "help", "completion", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd}, cmd.Name())
}

// rootCommand builds sc with all its commands.
func rootCommand() *cobra.Command {
	cobra.EnableCommandSorting = false

	var asJSON bool
	rootCmd := &cobra.Command{
		Use:     "sc",
		Version: buildinfo.Version(),
		Short:   "Scanii from your terminal",
		// main prints the error, and it says what to do next: the list of flags
		// would only push it off the screen
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if asJSON {
				terminal.UseJSON()
			} else if terminal.IsJSON() {
				return terminal.NewMessage("--json is where the value of another flag should be.")
			}
			if terminal.IsJSON() && !cli.HasJSON(cmd) {
				return terminal.NewMessage(terminal.Command(cmd.CommandPath()), " has no JSON output. Run it without ", terminal.Command("--json"), ".")
			}
			if verbose {
				level := slog.LevelDebug
				handler := log.NewConsoleLogHandler(terminal.Out(), &log.Options{Level: level, AddSource: true, Color: terminal.IsTTY()})
				slog.SetDefault(slog.New(handler))
				slog.Debug("running in debug mode")
			}

			exitOnSignals(cmd.CommandPath() == "sc server")
			profile.TidyAll(cmd.Context())
			if usesProfile(cmd) && !cmd.Flags().Changed("profile") {
				var err error
				profileArg, err = profile.InUse()
				return err
			}
			return nil
		},
	}

	var versionCmd = &cobra.Command{
		Use:   "version",
		Short: "Display app and runtime information",
		RunE: func(_ *cobra.Command, _ []string) error {
			if terminal.IsJSON() {
				return writeVersion()
			}
			printVersion()
			return nil
		},
	}

	ctx := context.Background()

	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "verbose output")
	rootCmd.PersistentFlags().StringVarP(&profileArg, "profile", "p", "", "profile to use instead of your default one")
	rootCmd.PersistentFlags().BoolVarP(&asJSON, terminal.JSONFlag, terminal.JSONShorthand, false, "print the result as JSON, for scripts")
	// what cobra prints itself, such as help
	rootCmd.SetOut(terminal.Out())
	rootCmd.AddCommand(login.Command(ctx, &profileArg))
	rootCmd.AddCommand(login.LogoutCommand(ctx, &profileArg))
	rootCmd.AddCommand(profile.Command())
	rootCmd.AddCommand(account.Command(ctx, &profileArg))
	rootCmd.AddCommand(file.Command(ctx, &profileArg))
	rootCmd.AddCommand(authtoken.Command(ctx, &profileArg))
	rootCmd.AddCommand(ping.Command(ctx, &profileArg))
	rootCmd.AddCommand(cli.WithJSON(versionCmd))
	rootCmd.AddCommand(server.Command())

	// cobra adds these two on Execute; adding them now lets the check below reach
	// them too, "sc completion" has subcommands of its own
	rootCmd.SetFlagErrorFunc(cli.FlagError)
	rootCmd.InitDefaultHelpCmd()
	rootCmd.InitDefaultCompletionCmd()
	rejectUnknownSubcommands(rootCmd)

	// that made the groups runnable in cobra's eyes, but "sc files [flags]" on its
	// own still does nothing, so keep it out of the usage
	rootCmd.SetUsageTemplate(strings.Replace(rootCmd.UsageTemplate(),
		"{{if .Runnable}}", "{{if and .Runnable (not .HasSubCommands)}}", 1))

	defaultHelp := rootCmd.HelpFunc()
	rootCmd.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd == rootCmd {
			printHelp(rootCmd)
			return
		}
		defaultHelp(cmd, args)
	})

	return rootCmd
}
