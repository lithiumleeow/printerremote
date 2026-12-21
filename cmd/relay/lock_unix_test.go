//go:build linux || darwin

package main

import "testing"

func TestExclusiveDirectory(t *testing.T) {
	dir := t.TempDir()
	release, err := lockDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if releaseSecond, err := lockDirectory(dir); err == nil {
		releaseSecond()
		t.Fatal("second relay acquired same data directory")
	}
	release()
	release, err = lockDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	release()
}
