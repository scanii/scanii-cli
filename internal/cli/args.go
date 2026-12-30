// Package cli holds what the commands share to read their arguments.
package cli

import (
	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// OneArg requires exactly one argument. What names the argument, as in "file or
// folder", and example is one to show when it is missing.
func OneArg(what, example string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		switch len(args) {
		case 1:
			return nil
		case 0:
			return terminal.NewMessage("which ", what, "? For example: ", terminal.Command(cmd.CommandPath()+" "+example))
		default:
			return tooMany(cmd, what, len(args))
		}
	}
}

// OneOrMoreArgs requires at least one argument. What names the argument, as in
// "file or folder", and example is one to show when it is missing.
func OneOrMoreArgs(what, example string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return terminal.NewMessage("which ", what, "? For example: ", terminal.Command(cmd.CommandPath()+" "+example))
		}
		return nil
	}
}

// OptionalArg accepts no argument or one.
func OptionalArg(what string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) > 1 {
			return tooMany(cmd, what, len(args))
		}
		return nil
	}
}

func tooMany(cmd *cobra.Command, what string, n int) error {
	return terminal.NewMessage(terminal.Command(cmd.CommandPath()), " takes one ", what, " at a time, and got ", n, ".")
}

// FlagError explains a flag cobra could not read.
func FlagError(cmd *cobra.Command, err error) error {
	return terminal.NewMessage(err, ". To see every option, run ", terminal.Command(cmd.CommandPath()+" --help"), ".")
}
