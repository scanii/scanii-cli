package main

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/google/gops/agent"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// exitOnSignals ends sc on a signal, and cleans up after it. The gops agent has a
// handler of its own, which would not give the terminal back, and exits 0 on
// SIGTERM: that makes a scan that was stopped halfway look like one that finished.
// Only a command that runs until it is stopped, as the server does, has nothing
// left undone then.
func exitOnSignals(untilStopped bool) {
	signals := []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT}
	// nohup ignores it, and asking for it would undo that
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	c := make(chan os.Signal, 1)
	signal.Notify(c, signals...)
	go func() {
		sig := <-c
		terminal.RestoreForExit()
		agent.Close()
		switch {
		case sig == syscall.SIGTERM && untilStopped:
			os.Exit(0)
		case sig == syscall.SIGHUP:
			os.Exit(129) // what a shell reports when nothing handles it
		default:
			os.Exit(1)
		}
	}()
}
