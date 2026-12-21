//go:build !linux && !darwin

package main

// The supported Docker target is Linux. Other platforms require a single
// process per directory and do not use flock.
func lockDirectory(dir string) (func(), error) {
	return func() {}, nil
}
