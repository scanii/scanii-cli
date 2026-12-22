package main

import (
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// failedJSON is what a command prints when it has no result to show.
type failedJSON struct {
	Error *cli.JSONError `json:"error"`
}

// printError shows the error that ended the command, the way the rest of the
// output is shown.
func printError(err error) {
	if terminal.IsJSON() && terminal.WriteJSON(failedJSON{cli.NewJSONError(err)}) == nil {
		return
	}
	terminal.Error(err)
}
