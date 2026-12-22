package file

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

func fetchCommand(ctx context.Context, profileName, metadata *string, perf *bool) *cobra.Command {
	var callback string
	var wait int

	cmd := &cobra.Command{
		Use:        "fetch [flags] [url]",
		Short:      "Scan a file from a link",
		Args:       cli.OneArg("link", "https://example.com/invoice.pdf"),
		ArgAliases: []string{"file/directory"},
		RunE: func(cmd *cobra.Command, args []string) error {
			config, err := profile.Load(*profileName)
			if err != nil {
				return err
			}
			terminal.AccountHeader(config.Endpoint, config.APIKey())

			c, err := config.Client()
			if err != nil {
				return err
			}

			// one report for the whole invocation: with --wait that covers the
			// submission and every poll that followed it
			start := time.Now()
			timings := &perfReport{}
			defer func() {
				if *perf {
					timings.print(time.Since(start))
				}
			}()

			sent, err := callFilesFetch(ctx, c, args[0], callback, *metadata, *profileName, timings)
			if err != nil {
				return err
			}
			if wait <= 0 {
				if terminal.IsJSON() {
					return writeOne(config, sent, time.Since(start), timings.json(*perf), nil)
				}
				terminal.Print()
				printSentOne(sent, *profileName)
				return nil
			}

			result, err := callFileRetrieve(ctx, c, sent.id, wait, *profileName, timings)
			if err != nil {
				// the scan goes on without us, and this is the only place that has its ID
				if terminal.IsJSON() {
					return writeOne(config, sent, time.Since(start), timings.json(*perf), err)
				}
				terminal.Print()
				printSentOne(sent, *profileName)
				return err
			}
			result.path = sent.path
			if terminal.IsJSON() {
				return writeOne(config, result, time.Since(start), timings.json(*perf), nil)
			}
			return printStored(result, *profileName)
		},
	}

	cmd.PersistentFlags().StringVar(&callback, "callback", "", "Callback URL to be invoked when processing is complete")
	cmd.PersistentFlags().IntVarP(&wait, "wait", "w", 0, "Seconds to poll for the result before giving up")

	return cli.WithJSON(cmd)
}

// callFilesFetch processes a remote url.
func callFilesFetch(ctx context.Context, c *client.Client, location, callback, metadata, profileName string, timings *perfReport) (*resultRecord, error) {
	slog.Debug("processing location", "url", location)

	// verifying url
	if _, err := url.Parse(location); err != nil {
		return nil, fmt.Errorf("unable to parse url: %w", err)
	}

	m := extractMetadata(metadata)

	// because of how we pass metadata arguments, we must manually encode the payload
	form := url.Values{}
	for k, v := range m {
		form.Add(fmt.Sprintf("metadata[%s]", k), v)
	}
	form.Add("location", location)

	if callback != "" {
		form.Add("callback", callback)
	}

	slog.Debug("form", "form", form.Encode())
	result, err := c.ProcessFileFetch(ctx, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, profile.Unreachable(err)
	}
	timings.addResponse(&result.Response)

	if result.StatusCode != http.StatusAccepted {
		return nil, statusError(&result.Response, profileName)
	}
	if result.Pending == nil || result.Pending.ID == nil || *result.Pending.ID == "" {
		return nil, errNoID
	}
	return &resultRecord{id: *result.Pending.ID, path: location, metadata: m, pending: true}, nil
}

func runLocationProcess(ctx context.Context, c *client.Client, location, callback, metadata string) (*resultRecord, error) {
	slog.Debug("processing location", "url", location)

	// verifying url
	if _, err := url.Parse(location); err != nil {
		return nil, fmt.Errorf("unable to parse url: %w", err)
	}

	m := extractMetadata(metadata)

	// because of how we pass metadata arguments, we must manually encode the payload
	body := bytes.Buffer{}
	mp := multipart.NewWriter(&body)

	err := mp.WriteField("location", location)
	if err != nil {
		return nil, err
	}

	for k, v := range m {
		err = mp.WriteField(fmt.Sprintf("metadata[%s]", k), v)
		if err != nil {
			return nil, err
		}
	}

	if callback != "" {
		err = mp.WriteField("callback", callback)
		if err != nil {
			return nil, err
		}
	}
	err = mp.Close()
	if err != nil {
		return nil, err
	}

	result, err := c.ProcessFile(ctx, mp.FormDataContentType(), &body)
	if err != nil {
		return nil, err
	}

	if result.StatusCode != http.StatusCreated {
		if result.Error != nil && result.Error.Error != nil {
			return nil, fmt.Errorf("error: %s", *result.Error.Error)
		}
		return nil, fmt.Errorf("error: unexpected status code %d", result.StatusCode)
	}

	r := resultRecord{}
	r.fill(result.Result)
	return &r, nil
}
