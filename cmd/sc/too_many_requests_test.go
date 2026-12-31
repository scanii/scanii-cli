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
		name                  string
		files, limited, calls int32
		scanned               int
	}{
		// fewer refusals than one file can take
		{"a folder", 40, 7, 47, 40},
		{"for good", 1, 1000, 8, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			endpoint := api(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) > tc.limited {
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
			r := c.run(t, "files", "process", "--json", dir)
			if (r.code == 0) != (tc.scanned > 0) {
				t.Errorf("exit code %d: %s", r.code, r.stderr)
			}
			scan, _ := r.scan(t)
			ok := 0
			for _, f := range scan.Files {
				if f.Result != "failed" {
					ok++
				}
			}
			if ok != tc.scanned || calls.Load() != tc.calls {
				t.Errorf("%d files scanned with %d requests, want %d with %d", ok, calls.Load(), tc.scanned, tc.calls)
			}
		})
	}
}
