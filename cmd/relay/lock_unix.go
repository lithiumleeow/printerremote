//go:build linux || darwin

package main

import (
	"fmt"
	"os"
	"syscall"
)

// Containers sharing a volume must not concurrently replace the queue.
func lockDirectory(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot lock %q; run only one relay per data directory: %w", dir, err)
	}
	return func() { f.Close() }, nil
}
