package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"testing"
	"time"

	"printbridge/internal/printer"
	"printbridge/internal/protocol"
	"printbridge/internal/relay"
)

// Two clients, a TLS relay and two real Windows queues. A private local
// RAW loopback port is the sink so the test can never print on the default printer.
func TestWindowsPair(t *testing.T) {
	if os.Getenv("PRINTBRIDGE_TEST_SPOOLER") != "1" {
		t.Skip("requires an isolated Windows print host")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dst := "PB_Test_" + newID()[:8]
	sink, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	port := strconv.Itoa(sink.Addr().(*net.TCPAddr).Port)
	output := make(chan []byte, 1)
	go func() {
		for {
			c, err := sink.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(20 * time.Second))
			data, _ := io.ReadAll(io.LimitReader(c, 25<<20))
			c.Close()
			if len(data) > 0 {
				output <- data
				return
			}
		}
	}()
	ps := func(code, src string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'\n"+code)
		cmd.Env = append(os.Environ(), "PB_TARGET="+dst, "PB_OUT="+port, "PB_SOURCE="+src)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("PowerShell: %v %s", err, out)
		}
	}
	ps(`Add-PrinterPort -Name $env:PB_TARGET -PrinterHostAddress 127.0.0.1 -PortNumber ([int]$env:PB_OUT)`, "")
	defer ps(`for ($i=0; $i -lt 20; $i++) {
        Start-Sleep -Milliseconds 800
        $tcp = Get-CimInstance Win32_TCPIPPrinterPort | Where-Object { $_.Name -eq $env:PB_TARGET }
        if (!$tcp) {break}
        try {$tcp | Remove-CimInstance} catch {if ($i -eq 19) {throw}}
    }
    if (Get-CimInstance Win32_TCPIPPrinterPort | Where-Object { $_.Name -eq $env:PB_TARGET }) {throw 'test sink still installed'}`, "")
	ps(`Add-Printer -Name $env:PB_TARGET -PortName $env:PB_TARGET -DriverName 'Microsoft Print To PDF'`, "")
	defer ps(`Remove-Printer -Name $env:PB_TARGET`, "")
	r, err := relay.Open(t.TempDir(), token)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(r)
	defer srv.Close()
	sender, receiver := newClient(t), newClient(t)
	sender.remote = srv.Client()
	receiver.remote = srv.Client()
	receiver.refresh()
	if !slices.Contains(receiver.local, dst) {
		t.Fatalf("queue missing: %v %s", receiver.local, receiver.printerError)
	}
	for _, a := range []*Agent{sender, receiver} {
		cfg := config{Settings: Settings{URL: srv.URL, Name: "Office"}, Token: token, Secret: secret}
		if a == receiver {
			cfg.Printers = []string{dst}
		}
		if err = a.save(cfg); err != nil {
			t.Fatal(err)
		}
		if err = a.heartbeat(ctx, a.current()); err != nil {
			t.Fatal(err)
		}
	}
	sender.StartWindows(ctx)
	web := sender.Web("18630")
	manage := func(action string) {
		t.Helper()
		req := httptest.NewRequest("POST", "http://127.0.0.1:18630/api/windows", bytes.NewBufferString(fmt.Sprintf(`{"action":"%s","deviceId":"%s","printer":"%s"}`, action, receiver.current().ID, dst)))
		req.Header.Set("X-PrintBridge", "1")
		res := httptest.NewRecorder()
		web.ServeHTTP(res, req)
		if res.Code != 204 {
			t.Fatalf("%s: %d %s", action, res.Code, res.Body.String())
		}
	}
	manage("add")
	defer manage("remove")
	q := sender.current().Queues[0]
	if names, err := printer.List(); err != nil || slices.Contains(names, q.Name) {
		t.Fatalf("virtual queue exposed: %v %v", names, err)
	}
	// This application uses standard Windows printing; it never creates a PDF.
	ps(`Add-Type -AssemblyName System.Drawing
 $doc = New-Object System.Drawing.Printing.PrintDocument
 $doc.PrinterSettings.PrinterName=$env:PB_SOURCE
 if (!$doc.PrinterSettings.IsValid) {throw 'No virtual printer'}
 $doc.PrintController=New-Object System.Drawing.Printing.StandardPrintController
 $doc.DocumentName='Test document'
 $doc.add_PrintPage({
   param($sender,$e)
   $e.Graphics.DrawString('PrintBridge integration test', [Drawing.SystemFonts]::DefaultFont, [Drawing.Brushes]::Black, 40,40)
   $e.Graphics.FillRectangle([Drawing.Brushes]::SeaGreen,40,100,160,90)
 })
 $doc.Print()
 $doc.Dispose()`, q.Name)
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); receiver.receiver(run) }()
	defer func() { stop(); <-done }()
	var jobs []protocol.Job
	var b []byte
	for i := 0; i < 75; i++ {
		time.Sleep(time.Second)
		if err = sender.request(ctx, sender.current(), "GET", "jobs", nil, &jobs); err != nil {
			t.Fatal(err)
		}
		if len(jobs) > 1 {
			t.Fatal("duplicate jobs")
		}
		if len(jobs) == 1 {
			if jobs[0].Status == "failed" {
				t.Fatal(jobs[0].Message)
			}
			select {
			case b = <-output:
			default:
			}
			if bytes.HasPrefix(b, []byte("%PDF-")) && bytes.Contains(b, []byte("%%EOF")) && jobs[0].Status == "submitted" && jobs[0].Printer == dst {
				t.Logf("Windows application -> virtual queue -> encrypted TLS relay -> Windows destination: %d bytes, one job", len(b))
				return
			}
		}
	}
	view, _ := json.Marshal(sender.windowsState(sender.current()))
	t.Fatalf("Windows pair timed out: %s %v", view, jobs)
}
