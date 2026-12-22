package main

import (
	"context"

	"github.com/google/gops/agent"
	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/buildinfo"
	"github.com/uvasoftware/scanii-cli/internal/commands/account"
	"github.com/uvasoftware/scanii-cli/internal/commands/authtoken"
	"github.com/uvasoftware/scanii-cli/internal/commands/file"
	"github.com/uvasoftware/scanii-cli/internal/commands/ping"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/commands/server"
	"github.com/uvasoftware/scanii-cli/internal/log"
	"github.com/uvasoftware/scanii-cli/internal/terminal"

	"log/slog"
	"os"
	"runtime/debug"
	"strings"
)

var (
	verbose    bool
	profileArg string
)

func main() {
	if err := rootCommand().Execute(); err != nil {
		terminal.Error(err.Error())
		os.Exit(1)
	}
}

// rootCommand builds sc with all its commands.
func rootCommand() *cobra.Command {
	cobra.EnableCommandSorting = false

	rootCmd := &cobra.Command{
		Use:     "sc",
		Version: buildinfo.Version(),
		Short:   "Scanii CLI",
		Long:    "A CLI to help you integrate Scanii (https://www.scanii.com) with your application",
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			if verbose {
				level := slog.LevelDebug
				handler := log.NewConsoleLogHandler(os.Stdout, &log.Options{Level: level, AddSource: true, Color: terminal.IsTTY()})
				slog.SetDefault(slog.New(handler))
				slog.Debug("running in debug mode")
			}

			cmd.SilenceUsage = true
			cmd.SilenceErrors = true

			exitOnSignals(cmd.CommandPath() == "sc server")
			if err := agent.Listen(agent.Options{}); err != nil {
				panic(err)
			}
		},
	}

	var versionCmd = &cobra.Command{
		Use:   "version",
		Short: "Display app and runtime information",
		Run: func(_ *cobra.Command, _ []string) {
			bi, _ := debug.ReadBuildInfo()
			terminal.Section("Scanii CLI (https://www.scanii.com)")
			terminal.KeyValue("Version:", buildinfo.Version())
			terminal.KeyValue("Date:", buildinfo.Date())
			terminal.KeyValue("Go Version:", bi.GoVersion)
			terminal.Section("Build settings")
			for _, e := range bi.Settings {
				terminal.KeyValue(e.Key+":", e.Value)
			}
		},
	}

	ctx := context.Background()

	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "verbose output")
	rootCmd.PersistentFlags().StringVarP(&profileArg, "profile", "p", "default", "profile to use")
	rootCmd.AddCommand(profile.Command())
	rootCmd.AddCommand(account.Command(ctx, &profileArg))
	rootCmd.AddCommand(file.Command(ctx, &profileArg))
	rootCmd.AddCommand(authtoken.Command(ctx, &profileArg))
	rootCmd.AddCommand(ping.Command(ctx, &profileArg))
	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(server.Command())

	// cobra adds these two on Execute; adding them now lets the check below reach
	// them too, "sc completion" has subcommands of its own
	rootCmd.InitDefaultHelpCmd()
	rootCmd.InitDefaultCompletionCmd()
	rejectUnknownSubcommands(rootCmd)

	// that made the groups runnable in cobra's eyes, but "sc files [flags]" on its
	// own still does nothing, so keep it out of the usage
	rootCmd.SetUsageTemplate(strings.Replace(rootCmd.UsageTemplate(),
		"{{if .Runnable}}", "{{if and .Runnable (not .HasSubCommands)}}", 1))

	return rootCmd
}
