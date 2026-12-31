package main

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestTooManyRequests(t *testing.T) {
	for _, tc := range []struct {
		name, command         string
		files, limited, calls int32
		done                  int
	}{
		// fewer refusals than one file can take
		{"a folder", "process", 40, 7, 47, 40},
		{"async", "async", 40, 7, 47, 40},
		{"for good", "process", 1, 1000, 8, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			endpoint := api(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) > tc.limited {
					if tc.command == "async" {
						answer(http.StatusAccepted, map[string]string{"id": "abc"})(w, r)
						return
					}
					scanned(w, r)
					return
				}
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
			})
			c := newCLI(t)
			c.createProfile(t, "", endpoint, "key:secret")
			dir := filepath.Join(c.home, "files")
			for i := range tc.files {
				writeFile(t, filepath.Join(dir, fmt.Sprintf("%d.txt", i)), fmt.Sprint(i))
			}
			r := c.run(t, "files", tc.command, "--json", dir)
			if (r.code == 0) != (tc.done > 0) {
				t.Errorf("exit code %d: %s", r.code, r.stderr)
			}
			contains(t, r.stderr, "Scanii gets too many requests, so sc goes on more slowly.")
			scan, _ := r.scan(t)
			ok := 0
			for _, f := range scan.Files {
				if f.Result != "failed" {
					ok++
				}
			}
			if ok != tc.done || calls.Load() != tc.calls {
				t.Errorf("%d files done with %d requests, want %d with %d", ok, calls.Load(), tc.done, tc.calls)
			}
		})
	}
}

// Files that wait for their turn aren't sent once the credits are gone.
func TestOutOfCreditsWhileWaiting(t *testing.T) {
	var calls atomic.Int32
	endpoint := api(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if calls.Add(1) <= 4 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		answer(http.StatusForbidden, map[string]string{"error": "account is out of credits"})(w, r)
	})
	c := newCLI(t)
	c.createProfile(t, "", endpoint, "key:secret")
	dir := filepath.Join(c.home, "files")
	for i := range 40 {
		writeFile(t, filepath.Join(dir, fmt.Sprintf("%d.txt", i)), "x")
	}
	r := c.run(t, "files", "process", "-c", "4", dir)
	r.mustFail(t)
	contains(t, r.stderr, "out of credits", "0 of 40 files were scanned")
	// at most two are sent at once after the refusals
	if n := calls.Load(); n > 6 {
		t.Errorf("sent %d requests", n)
	}
}
