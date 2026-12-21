package client

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"printbridge/internal/protocol"
	"printbridge/internal/relay"
	"printbridge/internal/winqueue"
)

func TestOutboxRestart(t *testing.T) {
	r, err := relay.Open(t.TempDir(), token)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r)
	defer srv.Close()
	a, b := newClient(t), newClient(t)
	ctx := context.Background()
	q := winqueue.Queue{DeviceID: b.cfg.ID, Printer: "Laser", Key: newID()[:24]}
	q.Name = winqueue.Label(q.Printer, q.Key)
	cfg := config{Settings: Settings{URL: srv.URL, Name: "A"}, Token: token, Secret: secret}
	if err = a.save(cfg); err != nil {
		t.Fatal(err)
	}
	a.cfg.Queues = []winqueue.Queue{q}
	if err = a.save(cfg); err != nil {
		t.Fatal(err)
	}
	pdf := []byte("%PDF-1.4\nCONFIDENTIAL\n%%EOF")
	if err = a.enqueue("wrong", "x", pdf); err == nil {
		t.Fatal("unknown destination accepted")
	}
	if err = a.enqueue("pb"+q.Key, "demo", pdf); err != nil {
		t.Fatal(err)
	}
	ids, err := a.pending()
	if err != nil || len(ids) != 1 {
		t.Fatal(err, ids)
	}
	file := a.outboxFile(ids[0])
	raw, err := os.ReadFile(file)
	if err != nil || bytes.Contains(raw, pdf) || bytes.Contains(raw, []byte(secret)) {
		t.Fatal("unencrypted outbox", err)
	}
	if err = a.forward(ctx, ids[0]); err == nil {
		t.Fatal("target not yet shared")
	}
	cfg.Secret += "change"
	if a.save(cfg) == nil {
		t.Fatal("changed key while pending")
	}
	a, err = New(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.cfg.Queues) != 1 || a.cfg.Queues[0] != q {
		t.Fatal("missing saved route")
	}
	cfg.Secret = secret
	cfg.Printers = []string{q.Printer}
	b.local = cfg.Printers
	if err = b.save(cfg); err != nil {
		t.Fatal(err)
	}
	if err = b.heartbeat(ctx, b.cfg); err != nil {
		t.Fatal(err)
	}
	// One invalid local file must not starve a healthy second job.
	badID := newID()
	badPath := a.outboxFile(badID)
	if err = os.WriteFile(badPath, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	first := time.Now().Add(-time.Hour)
	if err = os.Chtimes(badPath, first, first); err != nil {
		t.Fatal(err)
	}
	if err = a.flushPending(ctx); err == nil || !strings.Contains(err.Error(), badID[:8]) {
		t.Fatal(err)
	}
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("healthy job was blocked")
	}
	if err = os.Remove(badPath); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	// Simulate a power loss after the relay accepted the job but before cleanup.
	if err = a.forward(ctx, ids[0]); err != nil {
		t.Fatal(err)
	}
	if ids, err := a.pending(); err != nil || len(ids) != 0 {
		t.Fatal(err, ids)
	}
	var jobs []protocol.Job
	if err = a.request(ctx, a.cfg, "GET", "jobs", nil, &jobs); err != nil || len(jobs) != 1 {
		t.Fatal("lost or duplicated", jobs, err)
	}
	var s protocol.Submission
	if err = b.request(ctx, b.cfg, "POST", "claim/"+b.cfg.ID, nil, &s); err != nil {
		t.Fatal(err)
	}
	got, err := unseal(secret, s)
	if err != nil || !bytes.Equal(got, pdf) {
		t.Fatal("bad spool data", err)
	}
}
func TestWindowsQueueGuards(t *testing.T) {
	a := newClient(t)
	a.native.enabled = true
	a.cfg.Configured = true
	a.cfg.URL = "https://example.com"
	a.cfg.Token = token
	a.cfg.Secret = secret
	for _, params := range [][3]string{{"add", a.cfg.ID, "target"}, {"add", newID(), "印桥 - x"}, {"remove", newID(), "unknown"}, {"discard", "", ""}, {"other", "", ""}} {
		if err := a.manageQueue(params[0], params[1], params[2], "../../bad"); err == nil {
			t.Fatal(params)
		}
	}
	id := newID()
	old, _ := json.Marshal(protocol.Submission{Job: protocol.Job{ID: id, CreatedAt: time.Now().Add(-25 * time.Hour).Unix()}})
	if err := os.Mkdir(a.dir+"/outbox", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.outboxFile(id), old, 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.forward(context.Background(), id); err == nil || !strings.Contains(err.Error(), "过期") {
		t.Fatal(err)
	}
	a.native.sending = id
	if err := a.manageQueue("discard", "", "", id); err == nil {
		t.Fatal("discarded inflight job")
	}
	a.native.sending = ""
	if err := a.manageQueue("discard", "", "", id); err != nil {
		t.Fatal(err)
	}
}
