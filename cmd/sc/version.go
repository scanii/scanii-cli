package main

import (
	"runtime/debug"
	"slices"

	"github.com/uvasoftware/scanii-cli/internal/buildinfo"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

func printVersion() {
	title := buildinfo.Version()
	if built := terminal.FormatDate(buildinfo.Date()); built != "unknown" {
		title += ", built " + built
	}
	terminal.Header(title)
	terminal.Print("   https://www.scanii.com")

	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	rows := []terminal.Row{{Name: "Go", Value: bi.GoVersion}}
	// what a bug report needs comes first
	first := []string{"GOOS", "GOARCH", "vcs.revision"}
	for _, key := range first {
		for _, s := range bi.Settings {
			if s.Key == key {
				rows = append(rows, terminal.Row{Name: s.Key, Value: s.Value})
			}
		}
	}
	for _, s := range bi.Settings {
		if !slices.Contains(first, s.Key) {
			rows = append(rows, terminal.Row{Name: s.Key, Value: s.Value})
		}
	}
	width := 0
	for _, r := range rows {
		width = max(width, len(r.Name)+2)
	}
	terminal.Print()
	terminal.Print(terminal.Strong("Build"))
	terminal.Fields(width, rows)
}
