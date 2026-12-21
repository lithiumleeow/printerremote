package ipp

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const maxPDF = 25 << 20

type queue struct {
	lookup func(string, string) bool
	submit func(string, string, string, int, []byte) (string, error)
	start  time.Time
	slots  chan struct{}
	mu     sync.Mutex
	next   int
	recent []receipt
}

type receipt struct {
	id, when, copies        int
	printerURI, title, user string
}

// Handler must be served only on loopback behind Host and Origin checks.
// Any local user able to reach this port can submit to a known printer.
func Handler(lookup func(deviceID, printer string) bool, submit func(deviceID, printer, title string, copies int, pdf []byte) (string, error)) http.Handler {
	return &queue{lookup: lookup, submit: submit, start: time.Now(), slots: make(chan struct{}, 2)}
}

func (q *queue) uptime() int { return int(time.Since(q.start)/time.Second) + 1 }

func (q *queue) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/ipp" {
		w.WriteHeader(415)
		return
	}
	select {
	case q.slots <- struct{}{}:
		defer func() { <-q.slots }()
	default:
		w.WriteHeader(503)
		return
	}
	body := bufio.NewReader(http.MaxBytesReader(w, r.Body, maxPDF+65536+8))
	var header [8]byte
	if _, err := io.ReadFull(body, header[:]); err != nil {
		w.WriteHeader(400)
		return
	}
	var p response
	p.start(header[:])
	status := q.handle(&p, header[:], r.URL.Path, body)
	be.PutUint16(p.Bytes()[2:], uint16(status))
	p.WriteByte(3)
	w.Header().Set("Content-Type", "application/ipp")
	w.Header().Set("Content-Length", strconv.Itoa(p.Len()))
	w.Write(p.Bytes())
}

func (q *queue) handle(p *response, header []byte, path string, body io.Reader) int {
	switch be.Uint16(header) {
	case 0x100, 0x101, 0x200:
	default:
		be.PutUint16(p.Bytes(), 0x200)
		return badVersion
	}
	if int32(be.Uint32(header[4:])) <= 0 {
		return badRequest
	}
	op := be.Uint16(header[2:])
	a, status := parseAttributes(body)
	if status != 0 {
		return status
	}
	// Compare decoded paths to tolerate different percent encoding by CUPS.
	target := a.values["printer-uri"]
	if job := a.values["job-uri"]; job != "" {
		if target != "" || op != getJob && op != cancelJob {
			return badRequest
		}
		target = job
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "ipp" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Host != "localhost:18631" && u.Host != "127.0.0.1:18631" && u.Host != "[::1]:18631") {
		return badRequest
	}
	printerPath := u.Path
	jobID := a.intValue("job-id", -1)
	if a.values["job-uri"] != "" {
		idx := strings.LastIndex(u.Path, "/")
		if idx < 0 {
			return badRequest
		}
		jobID, err = strconv.Atoi(u.Path[idx+1:])
		if err != nil {
			return badRequest
		}
		printerPath = u.Path[:idx]
	}
	if path != u.Path && path != printerPath {
		return badRequest
	}
	id, printer, ok := strings.Cut(strings.TrimPrefix(printerPath, "/printers/"), "/")
	if !strings.HasPrefix(printerPath, "/printers/") || !ok || len(id) != 32 || len(printer) > 2048 || printer == "" || !utf8.ValidString(printer) {
		return notFound
	}
	if _, err := hex.DecodeString(id); err != nil || !q.lookup(id, printer) {
		return notFound
	}
	address := "ipp://localhost:18631/printers/" + id + "/" + url.PathEscape(printer)
	switch op {
	case getPrinter:
		p.filter = a.requested
		if p.filter["printer-description"] || p.filter["job-template"] {
			p.filter = nil
		}
		p.printer(address, printer, q.uptime())
		return 0
	case getJobs, getJob, cancelJob:
		return q.history(p, a, op, address, jobID)
	case printJob, validateJob:
	default:
		return unsupported
	}
	if compression := a.values["compression"]; compression != "" && compression != "none" {
		return badCompression
	}
	switch strings.ToLower(a.values["document-format"]) {
	case "", "application/pdf", "application/octet-stream":
	default:
		return badFormat
	}
	copies := a.intValue("copies", 1)
	if copies < 1 || copies > 99 {
		return badAttribute
	}
	// Never send a document marked confidential/held, or silently print a
	// whole document in place of selected pages.
	if hold := a.values["job-hold-until"]; hold != "" && hold != "no-hold" {
		return badAttribute
	}
	for _, key := range []string{"job-password", "page-ranges"} {
		if _, ok := a.values[key]; ok {
			return badAttribute
		}
	}
	if op == validateJob {
		return 0
	}
	pdf, err := io.ReadAll(io.LimitReader(body, maxPDF+1))
	if len(pdf) > maxPDF {
		return tooLarge
	}
	if err != nil {
		return badRequest
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		return badFormat
	}
	title := strings.TrimSpace(a.values["job-name"])
	if title == "" {
		title = strings.TrimSpace(a.values["document-name"])
	}
	if title == "" {
		title = "PrintBridge.pdf"
	}
	user := a.values["requesting-user-name"]
	if user == "" {
		user = "anonymous"
	}
	if _, err = q.submit(id, printer, title, copies, pdf); err != nil {
		return serverError
	}
	q.mu.Lock()
	q.next++
	j := receipt{q.next, q.uptime(), copies, address, title, user}
	q.recent = append(q.recent, j)
	if len(q.recent) > 128 {
		q.recent = q.recent[1:]
	}
	q.mu.Unlock()
	p.job(j, q.uptime())
	return 0
}

func (q *queue) history(p *response, a attributes, op uint16, address string, jobID int) int {
	p.filter = a.requested
	if p.filter["job-description"] || p.filter["job-template"] {
		p.filter = nil
	}
	if op == getJobs {
		switch a.values["which-jobs"] {
		case "completed", "all":
		default:
			return 0
		}
		if len(p.filter) == 0 {
			p.filter = map[string]bool{"job-id": true, "job-uri": true}
		}
	} else if jobID <= 0 {
		return badRequest
	}
	limit := a.intValue("limit", 128)
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := len(q.recent) - 1; i >= 0 && limit > 0; i-- {
		j := q.recent[i]
		if j.printerURI != address {
			continue
		}
		if op != getJobs {
			if j.id != jobID {
				continue
			}
			if op == cancelJob {
				return notPossible
			} // Already forwarded to the relay.
		} else if a.values["my-jobs"] == "\x01" && j.user != a.values["requesting-user-name"] {
			continue
		}
		p.job(j, q.uptime())
		if op != getJobs {
			return 0
		}
		limit--
	}
	if op != getJobs {
		return notFound
	}
	return 0
}
