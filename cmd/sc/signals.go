package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// holdLimit is how long a signal waits for sc to save what only it knows.
const holdLimit = 10 * time.Second

// exitOnSignals ends sc on a signal and cleans up after it. Only a command that
// runs until it is stopped, as the server does, has nothing left undone then.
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
		cli.WaitForHold(holdLimit, func() { terminal.Say("Saving your sign-in first, one moment.") })
		terminal.RestoreForExit()
		fmt.Fprintf(os.Stderr, "Stopped by %s.\n", signalName(sig))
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

func signalName(sig os.Signal) string {
	switch sig {
	case syscall.SIGINT:
		return "SIGINT"
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGQUIT:
		return "SIGQUIT"
	case syscall.SIGHUP:
		return "SIGHUP"
	default:
		return sig.String()
	}
}
