package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// helpGroups is what sc shows on its own: the commands people look for, by what
// they want to do. The rest are one --help away.
var helpGroups = []struct {
	title    string
	commands []string
}{
	{"Set up", []string{"login", "logout", "profile", "ping", "account"}},
	{"Scan", []string{"files process", "files async", "files fetch", "files retrieve"}},
	{"Build and test", []string{"server", "auth-token"}},
}

func printHelp(root *cobra.Command) {
	terminal.Header(root.Short)
	for _, group := range helpGroups {
		terminal.Print()
		terminal.Print(terminal.Strong(group.title))
		for _, path := range group.commands {
			// a command that is not there finds its parent, which a test catches
			cmd, _, err := root.Find(strings.Fields(path))
			if err != nil {
				continue
			}
			terminal.Print(fmt.Sprintf("  %-18s %s", path, cmd.Short))
		}
	}
	terminal.Print()
	terminal.Print("Try it: ", terminal.Strong("sc files process invoice.pdf"))
	terminal.Print(terminal.Faint("sc <command> --help shows every option"))
}
