package cli

import (
	"errors"
	"time"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/client"
)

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

// JSONError is how JSON output shows an error. The status and the request ID are
// there when the API answered.
type JSONError struct {
	Message   string  `json:"message"`
	Status    *int    `json:"status"`
	RequestID *string `json:"request_id"`
}

// NewJSONError describes err, or returns nil when there is none.
func NewJSONError(err error) *JSONError {
	if err == nil {
		return nil
	}
	e := &JSONError{Message: err.Error()}
	var answer *client.AnswerError
	if errors.As(err, &answer) {
		e.Status = &answer.Status
		e.RequestID = Known(answer.RequestID)
		if answer.Reason != "" {
			e.Message = answer.Reason
		}
	}
	return e
}

// Known is a value for JSON, where null says that it is not known.
func Known(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// JSONTime is an RFC 3339 time in UTC, to the second: fractions are optional in
// that format, and not everything that reads it takes them. What it cannot read
// it returns as it is.
func JSONTime(s *string) *string { return jsonTime(s, time.RFC3339) }

// JSONTimeExact is JSONTime for when the fractions of a second matter.
func JSONTimeExact(s *string) *string { return jsonTime(s, time.RFC3339Nano) }

func jsonTime(s *string, layout string) *string {
	if s == nil || *s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, *s)
	if err != nil {
		return s
	}
	utc := t.UTC().Format(layout)
	return &utc
}
