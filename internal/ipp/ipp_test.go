package ipp

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

const (
	device      = "11223344556677889900aabbccddeeff"
	printerName = "办公室 A/B + PDF"
	pdfSample   = "%PDF-1.4\n%%EOF\n"
)

var testPath = "/printers/" + device + "/" + url.PathEscape(printerName)

func packet(op byte, modify func(*response), pdf string) []byte {
	var req response
	req.start([]byte{2, 0, 0, op, 0, 0, 0, 1})
	req.attribute(uri, "printer-uri", "ipp://localhost:18631"+testPath)
	if modify != nil {
		modify(&req)
	}
	req.WriteByte(3)
	req.WriteString(pdf)
	return req.Bytes()
}
func call(t *testing.T, h http.Handler, pkt []byte) []byte {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "http://localhost:18631"+testPath, bytes.NewReader(pkt))
	r.Header.Set("Content-Type", "application/ipp")
	h.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/ipp" || w.Body.Len() < 9 {
		t.Fatalf("invalid HTTP response %v", w)
	}
	return w.Body.Bytes()
}
func TestForward(t *testing.T) {
	count := 0
	h := Handler(func(id, name string) bool { return id == device && name == printerName }, func(id, printer, title string, copies int, pdf []byte) (string, error) {
		if id != device || printer != printerName || title != "测试" || copies != 2 || string(pdf) != pdfSample {
			t.Fatal("incorrect forwarded document or metadata")
		}
		count++
		return "receipt", nil
	})
	attrs := func(p *response) {
		p.attribute(name, "job-name", "测试")
		p.attribute(mimeType, "document-format", "application/pdf")
		p.attribute(mimeType, "document-format", "application/octet-stream")
		p.WriteByte(2)
		p.attribute(integer, "copies", number(2))
	}
	for _, pkt := range [][]byte{
		packet(getPrinter, nil, ""),
		packet(validateJob, attrs, ""),
		packet(printJob, attrs, pdfSample),
		packet(getJob, func(p *response) { p.attribute(integer, "job-id", number(1)) }, ""),
		packet(getJobs, func(p *response) { p.attribute(keyword, "which-jobs", "completed") }, ""),
	} {
		out := call(t, h, pkt)
		if be.Uint16(out[2:]) != 0 || be.Uint32(out[4:]) != 1 {
			t.Fatalf("op %d failed, header %x", pkt[3], out[:8])
		}
		if pkt[3] == getJob && !bytes.Contains(out, []byte("queued-in-device")) {
			t.Fatal("missing receipt")
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
}
func TestReject(t *testing.T) {
	h := Handler(func(id, name string) bool { return id == device && name == printerName }, func(_, _, _ string, _ int, _ []byte) (string, error) { t.Fatal("unsafe submission"); return "", nil })
	pkt := packet(printJob, nil, pdfSample)
	for _, b := range [][]byte{
		pkt[:len(pkt)-len(pdfSample)-1],
		bytes.ReplaceAll(pkt, []byte(device), []byte("11223344556677889900aabbccddeef0")),
		packet(printJob, nil, "plain text"),
		packet(printJob, func(p *response) { p.attribute(integer, "copies", number(100)) }, pdfSample),
		packet(printJob, func(p *response) { p.attribute(integer, "copies", number(0)) }, pdfSample),
		packet(printJob, func(p *response) { p.attribute(integer, "copies", "invalid") }, pdfSample),
		packet(printJob, func(p *response) { p.attribute(keyword, "job-hold-until", "indefinite") }, pdfSample),
		packet(printJob, func(p *response) { p.attribute(mimeType, "document-format", "image/jpeg") }, pdfSample),
		packet(printJob, func(p *response) { p.attribute(0x33, "page-ranges", number(1)+number(2)) }, pdfSample),
		packet(printJob, func(p *response) { p.attribute(uri, "printer-uri", "ipp://localhost:18631"+testPath) }, pdfSample),
		packet(3, nil, pdfSample),
	} {
		if out := call(t, h, b); be.Uint16(out[2:]) < 0x400 {
			t.Fatalf("unsafe request accepted: %x", b)
		}
	}
}
func FuzzAttributes(f *testing.F) {
	f.Add(packet(printJob, nil, pdfSample)[8:])
	f.Fuzz(func(t *testing.T, b []byte) { parseAttributes(bytes.NewReader(b)) })
}
