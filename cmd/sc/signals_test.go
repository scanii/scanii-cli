//go:build !windows

package main

import (
	"bytes"
	"net"
	"net/http"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A scan that is stopped halfway must not look like one that finished.
func TestStoppedScanFails(t *testing.T) {
	for _, args := range []string{
		"files process uploads",
		"files process uploads/b.txt",
		"files async uploads",
		"files fetch https://example.com/a.pdf",
		"files retrieve --wait 60 abc",
		"files process uploads --json",
		"files async uploads --json",
	} {
		for sig, want := range map[syscall.Signal]int{syscall.SIGTERM: 1, syscall.SIGINT: 1, syscall.SIGQUIT: 1, syscall.SIGHUP: 129} {
			if signal.Ignored(sig) {
				continue // sc inherits that, under nohup for one
			}
			t.Run(args+" "+sig.String(), func(t *testing.T) {
				t.Parallel()
				// the API takes the request and never answers
				asked := make(chan bool, 10)
				endpoint := api(t, func(_ http.ResponseWriter, r *http.Request) {
					// a server only notices that the client is gone once it read the body
					_, _ = new(bytes.Buffer).ReadFrom(r.Body)
					asked <- true
					<-r.Context().Done()
				})
				c := newCLI(t)
				c.createProfile(t, "", endpoint, "key:secret")
				writeFile(t, filepath.Join(c.home, "uploads", "a.txt"), "good")
				writeFile(t, filepath.Join(c.home, "uploads", "b.txt"), "good")

				cmd := c.command(t, strings.Fields(args)...)
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				select {
				case <-asked:
				case <-time.After(20 * time.Second):
					t.Fatal("no request")
				}
				if err := cmd.Process.Signal(sig); err != nil {
					t.Fatal(err)
				}
				_ = cmd.Wait()
				if code := cmd.ProcessState.ExitCode(); code != want {
					t.Errorf("%s: want exit code %d:\n%s", cmd.ProcessState, want, stdout.String()+stderr.String())
				}
				if sig == syscall.SIGINT || sig == syscall.SIGTERM {
					if !strings.Contains(stderr.String(), "Stopped by "+signalName(sig)+".") {
						t.Errorf("missing stop reason for %s:\n%s", sig, stderr.String())
					}
				}
				if strings.HasSuffix(args, "json") && stdout.Len() > 0 {
					t.Errorf("a stopped scan printed a result:\n%s", stdout.String())
				}
			})
		}
	}
}

// Being stopped is how a server ends: "docker stop" is not a failure.
func TestStoppedServerSucceeds(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	_ = l.Close()

	cmd := newCLI(t).command(t, "server", "--address", address)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if conn, err := net.Dial("tcp", address); err == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not start")
		}
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("want exit code 0: %s", err)
	}
	if !strings.Contains(stderr.String(), "Stopped by SIGTERM.") {
		t.Errorf("missing stop reason:\n%s", stderr.String())
	}
}
