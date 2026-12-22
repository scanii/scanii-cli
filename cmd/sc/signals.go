package main

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/google/gops/agent"
)

// exitOnSignals ends sc on a signal, and cleans up after the gops agent. The
// agent has a handler of its own that exits 0 on SIGTERM, which makes a scan that
// was stopped halfway look like one that finished. Only a command that runs until
// it is stopped, as the server does, has nothing left undone then.
func exitOnSignals(untilStopped bool) {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)
	go func() {
		sig := <-c
		agent.Close()
		if sig == syscall.SIGTERM && untilStopped {
			os.Exit(0)
		}
		os.Exit(1)
	}()
}
