package cli

var beforeExit []func()

// BeforeExit has f run once the command is over and has said how it went,
// errors included. A signal that ends sc skips it.
func BeforeExit(f func()) { beforeExit = append(beforeExit, f) }

// RunBeforeExit runs what BeforeExit was given.
func RunBeforeExit() {
	for _, f := range beforeExit {
		f()
	}
	beforeExit = nil
}
