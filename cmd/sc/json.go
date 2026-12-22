package main

import "github.com/uvasoftware/scanii-cli/internal/terminal"

// jsonError is what a command that fails prints instead of its result.
type jsonError struct {
	Error jsonErrorDetail `json:"error"`
}

type jsonErrorDetail struct {
	Message string `json:"message"`
}

// printError shows the error that ended the command, the way the rest of the
// output is shown.
func printError(err error) {
	if !terminal.IsJSON() {
		terminal.Error(err)
		return
	}
	if writeErr := terminal.WriteJSON(jsonError{jsonErrorDetail{Message: err.Error()}}); writeErr != nil {
		terminal.Error(writeErr)
	}
}
