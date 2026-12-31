//go:build !linux

package passwords

import "runtime"

// exists: Keychain and Credential Manager are part of the system.
func exists() (bool, error) { return runtime.GOOS == "darwin" || runtime.GOOS == "windows", nil }
