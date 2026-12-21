package ipp

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Optional interoperability check against OpenPrinting CUPS. The local
// callback is a stub; the ipptool suite never submits a real print job.
func TestCUPS(t *testing.T) {
	tool := os.Getenv("IPPTOOL")
	if tool == "" {
		t.Skip("set IPPTOOL and IPPTESTS to run CUPS integration tests")
	}
	handler := Handler(func(id, printer string) bool { return printer == "Office" || printer == "办公室 A" }, func(_, _, _ string, _ int, _ []byte) (string, error) { return "ok", nil })
	l, err := net.Listen("tcp", "127.0.0.1:18631")
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: handler}
	go s.Serve(l)
	defer s.Close()
	file := filepath.Join(t.TempDir(), "sample.pdf")
	if err := os.WriteFile(file, []byte("%PDF-1.4\n%%EOF\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, suite := range []string{"get-printer-attributes", "validate-job", "print-job-and-wait", "ipp-1.1"} {
		t.Run(suite, func(t *testing.T) {
			cmd := exec.Command(tool, "-t", "-d", "NOPRINT=1", "-f", file, "ipp://127.0.0.1:18631/printers/11223344556677889900aabbccddeeff/Office", filepath.Join(os.Getenv("IPPTESTS"), suite+".test"))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s\n%v", out, err)
			}
		})
	}

	if backend := os.Getenv("IPPBACKEND"); backend != "" {
		t.Run("cups-backend", func(t *testing.T) {
			cmd := exec.Command(backend, "123", "testuser", "Test Job", "2", "media=A4", file)
			cmd.Env = append(os.Environ(), "DEVICE_URI=ipp://localhost:18631/printers/11223344556677889900aabbccddeeff/%E5%8A%9E%E5%85%AC%E5%AE%A4%20A", "CONTENT_TYPE=application/vnd.cups-pdf", "FINAL_CONTENT_TYPE=application/pdf")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s\n%v", out, err)
			}
		})
	}
}
