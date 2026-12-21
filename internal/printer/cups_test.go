//go:build !windows

package printer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A test-private PATH ensures tests can never print to a real Unix queue.
func fakeCUPS(t *testing.T, stat, lp string) string {
	t.Helper()
	dir := t.TempDir()
	for name, script := range map[string]string{"lpstat": stat, "lp": lp} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nset -eu\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("CAPTURE", dir)
	return dir
}

func TestCUPSListAndSubmit(t *testing.T) {
	dir := fakeCUPS(t, `
[ "$LC_ALL" = C ]
[ "$1" = "-p" ]
echo 'printer Z;Order disabled since Thursday'
echo '   Queue message.'
echo 'printer A is idle.'
echo 'printer A is idle.'
`, `
printf '%s\n' "$@" > "$CAPTURE/args"
/bin/cat > "$CAPTURE/job"`)
	names, err := List()
	if err != nil || !slices.Equal(names, []string{"A", "Z;Order"}) {
		t.Fatalf("List() = %q, %v", names, err)
	}
	pdf := "%PDF-1.7\n\x00\xffEOF"
	if err := Print("removed", []byte(pdf), 2); err == nil {
		t.Error("accepted a removed printer")
	}
	if _, err := os.Stat(filepath.Join(dir, "job")); !os.IsNotExist(err) {
		t.Fatal("submitted a job to an unintended queue")
	}
	if err := Print("Z;Order", []byte(pdf), 2); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "job"))
	if err != nil || string(got) != pdf {
		t.Fatalf("spool data = %q, %v", got, err)
	}
	args, err := os.ReadFile(filepath.Join(dir, "args"))
	if err != nil || !strings.HasPrefix(string(args), "-d\nZ;Order\n-n\n2\n") {
		t.Fatalf("args = %q, %v", args, err)
	}
}

func TestCUPSFailure(t *testing.T) {
	fakeCUPS(t, "echo 'printer X is idle'", "echo 'Queue unavailable' >&2; exit 1")
	if err := Print("X", []byte("%PDF-1.7"), 1); err == nil || !strings.Contains(err.Error(), "Queue unavailable") {
		t.Fatalf("spooler error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := list(ctx); err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("cancelled list = %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := List(); err == nil || !strings.Contains(err.Error(), "cups-client") {
		t.Fatalf("missing CUPS error = %v", err)
	}
}

func TestCUPSExcludesBridgeQueues(t *testing.T) {
	dir := fakeCUPS(t, `
[ "$1" = "-p" ] && [ "$2" = "-v" ] || exit 1
echo 'printer Local is idle.'
echo 'printer Virtual is idle.'
echo 'printer Alias is idle.'
echo 'device for Virtual: ipp://127.0.0.1:18631/printers/a/Office'
echo 'device for Alias: ipp://localhost:18631/printers/b/Office%20Two'
echo 'device for Local: ipp://localhost:631/printers/Office'
`, "echo unexpected > \"$CAPTURE/job\"")
	names, err := List()
	if err != nil || !slices.Equal(names, []string{"Local"}) {
		t.Fatalf("List() = %q, %v", names, err)
	}
	if err := Print("Virtual", []byte("%PDF-1.7"), 1); err == nil {
		t.Error("accepted a PrintBridge queue")
	}
	if _, err := os.Stat(filepath.Join(dir, "job")); !os.IsNotExist(err) {
		t.Fatal("submitted a job back to the relay")
	}
}
