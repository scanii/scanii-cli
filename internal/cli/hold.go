package cli

import (
	"sync"
	"time"
)

var held sync.Mutex

// Hold keeps a signal from ending sc until the function it returns is called. It
// is for the moment when only sc knows about something it has to save.
func Hold() (release func()) {
	held.Lock()
	return held.Unlock
}

// WaitForHold waits until nothing is held, at most for limit. Nothing can be held
// again after it, so sc has to end. It calls waiting first if it has to wait.
func WaitForHold(limit time.Duration, waiting func()) {
	if held.TryLock() {
		return
	}
	waiting()
	for deadline := time.Now().Add(limit); !held.TryLock() && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
}
