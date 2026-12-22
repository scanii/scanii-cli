package cli

import "github.com/spf13/cobra"

const jsonAnnotation = "json"

// WithJSON marks a command that writes its result with terminal.WriteJSON when
// asked to. Any other command refuses the flag, so that a script never takes
// text, or nothing at all, for a result.
func WithJSON(cmd *cobra.Command) *cobra.Command {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[jsonAnnotation] = "true"
	return cmd
}

// HasJSON reports whether WithJSON marked the command.
func HasJSON(cmd *cobra.Command) bool { return cmd.Annotations[jsonAnnotation] != "" }
