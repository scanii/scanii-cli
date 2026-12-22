package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// rejectUnknownSubcommands makes every command under cmd that only groups
// subcommands fail on a name it does not know. Cobra prints the help page and
// exits 0 for those, so a typo in a script looks like a command that worked.
func rejectUnknownSubcommands(cmd *cobra.Command) {
	for _, sub := range cmd.Commands() {
		rejectUnknownSubcommands(sub)
	}
	if !cmd.HasSubCommands() || cmd.Runnable() {
		return
	}

	// Args runs before any PersistentPreRun, and cobra only calls it on a command
	// that can run. RunE is never reached: Args always returns an error, and
	// ErrHelp is the one cobra answers with the help page and exit code 0.
	cmd.Args = func(c *cobra.Command, args []string) error {
		if len(args) == 0 || args[0] == "help" {
			return pflag.ErrHelp
		}
		return unknownSubcommand(c, args[0])
	}
	cmd.RunE = func(*cobra.Command, []string) error { return pflag.ErrHelp }

	// the flags of the command that was meant are unknown to its parent, so
	// "sc files proces --concurrency 4" stops at the flag; the name is the mistake.
	// Subcommands inherit this function, hence the check.
	flagError := cmd.FlagErrorFunc()
	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		if args := c.Flags().Args(); c == cmd && len(args) > 0 && !errors.Is(err, pflag.ErrHelp) {
			return unknownSubcommand(c, args[0])
		}
		return flagError(c, err)
	})
}

// unknownSubcommand is the error for a subcommand that does not exist, naming
// the closest one that does.
func unknownSubcommand(cmd *cobra.Command, name string) error {
	// SuggestionsFor lists matches in command order, so widen the distance until
	// something matches to get the closest first
	for distance := 1; distance <= 2; distance++ {
		cmd.SuggestionsMinimumDistance = distance
		if s := cmd.SuggestionsFor(name); len(s) > 0 {
			return terminal.NewMessage(fmt.Sprintf("there's no %q command. Did you mean ", name), terminal.Command(cmd.CommandPath()+" "+s[0]), "?")
		}
	}
	return terminal.NewMessage(fmt.Sprintf("there's no %q command. To see every command, run ", name), terminal.Command(cmd.CommandPath()+" --help"), ".")
}
