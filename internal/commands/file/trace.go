package file

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/client"
	profile2 "github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

func traceCommand(ctx context.Context, profileName *string, perf *bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:        "trace [flags] [id]",
		Short:      "Retrieve the processing trace for a previously created processing result",
		Args:       cli.OneArg("result", "RESULT_ID"),
		ArgAliases: []string{"id"},
		RunE: func(_ *cobra.Command, args []string) error {

			profile, err := profile2.Load(*profileName)
			if err != nil {
				return err
			}
			terminal.AccountHeader(profile.Endpoint, profile.APIKey())
			c, err := profile.Client()
			if err != nil {
				return err
			}

			start := time.Now()
			timings := &perfReport{}
			trace, err := callFileTrace(ctx, c, args[0], *profileName, timings)
			if err == nil && terminal.IsJSON() {
				return terminal.WriteJSON(newTraceJSON(profile, trace, timings.json(*perf)))
			}
			if err == nil {
				printTraceResult(trace)
			}
			if *perf {
				timings.print(time.Since(start))
			}
			return err
		},
	}

	return cli.WithJSON(cmd)
}

type traceRecord struct {
	id     string
	events []traceEventRecord
}

type traceEventRecord struct {
	timestamp string
	message   string
}

func callFileTrace(ctx context.Context, c *client.Client, id, profileName string, timings *perfReport) (*traceRecord, error) {
	slog.Debug("retrieving trace", "id", id)

	resp, err := c.RetrieveTrace(ctx, id)
	if err != nil {
		return nil, profile2.Unreachable(err)
	}
	timings.addResponse(&resp.Response)

	if resp.StatusCode == http.StatusNotFound {
		return nil, resp.Explain(terminal.NewMessage("there's no trace for this ID. Check the ID and that you're using the same region."), "")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(&resp.Response, profileName)
	}

	tr := resp.Trace
	record := traceRecord{id: id}
	if tr != nil && tr.ID != nil {
		record.id = *tr.ID
	}
	if tr != nil && tr.Events != nil {
		for _, e := range *tr.Events {
			ev := traceEventRecord{}
			if e.Timestamp != nil {
				ev.timestamp = *e.Timestamp
			}
			if e.Message != nil {
				ev.message = *e.Message
			}
			record.events = append(record.events, ev)
		}
	}

	return &record, nil
}

func newTraceJSON(p *profile2.Profile, r *traceRecord, perf *perfJSON) *traceJSON {
	t := &traceJSON{PlaceJSON: p.Place(), ID: r.id, Events: make([]traceEventJSON, 0, len(r.events)), Performance: perf}
	for i := range r.events {
		t.Events = append(t.Events, traceEventJSON{Timestamp: cli.JSONTimeExact(&r.events[i].timestamp), Message: cli.Known(r.events[i].message)})
	}
	return t
}

func printTraceResult(r *traceRecord) {
	terminal.Print()
	terminal.Print(terminal.Strong("What happened to " + terminal.Clean(r.id)))
	if len(r.events) == 0 {
		terminal.Print("  Nothing was recorded.")
		return
	}

	rows := make([][]string, 0, len(r.events))
	for _, e := range r.events {
		rows = append(rows, []string{terminal.Clean(terminal.FormatTimeSeconds(e.timestamp)), terminal.Clean(e.message)})
	}
	terminal.Table("  ", []string{"When", "Event"}, rows)
}
