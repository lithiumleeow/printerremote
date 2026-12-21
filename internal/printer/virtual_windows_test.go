package printer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"printbridge/internal/winqueue"
)

// Run only on an isolated Windows test machine with the PDF feature enabled.
// The PDF goes through the real spooler into a loopback-only test destination.
func TestWindowsSpooler(t *testing.T) {
	if os.Getenv("PRINTBRIDGE_TEST_SPOOLER") != "1" {
		t.Skip("requires an isolated Windows host")
	}
	key := make([]byte, 12)
	rand.Read(key)
	q := winqueue.Queue{Key: hex.EncodeToString(key), Printer: "QA 激光打印机"}
	q.Name = winqueue.Label(q.Printer, q.Key)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	l, err := net.Listen("tcp4", winqueue.Address)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	done := make(chan int, 1)
	h := winqueue.Handler{Known: func(s string) bool { return s == "pb"+q.Key }, Submit: func(_, title string, data []byte) error { done <- len(data); return nil }, Error: func(e error) { t.Log(e) }}
	go h.Serve(ctx, l)
	if err = winqueue.Manage(q, false); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := winqueue.Manage(q, true); err != nil {
			t.Error(err)
		}
	}()
	p := exec.Command("powershell.exe", "-NoProfile", "-Command", "Get-PrinterPort -Name PrintBridge_"+q.Key+" | Format-List *")
	b, _ := p.CombinedOutput()
	t.Log(string(b))
	pdf, err := os.ReadFile("../../Test-Page.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if err = submit(ctx, q.Name, pdf, 1); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-done:
		t.Logf("Windows spooler delivered a %d byte PDF", n)
	case <-ctx.Done():
		t.Fatal("no document received")
	}
	time.Sleep(2 * time.Second)
	if err = winqueue.Manage(q, false); err != nil {
		t.Error(err)
	}
}
