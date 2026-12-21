package client

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"printbridge/internal/protocol"
	"printbridge/internal/relay"
)

const token = "test-client-relay-0123456789"
const secret = "a-distinct-random-secret"

func newClient(t *testing.T) *Agent {
	t.Helper()
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestConfigAndLocalSecurity(t *testing.T) {
	a := newClient(t)
	h := a.Web("18630")
	for _, host := range []string{"localhost:18630", "danger.example:18630"} {
		for _, origin := range []string{"http://localhost:18630", "https://example.com"} {
			for _, header := range []string{"1", ""} {
				req := httptest.NewRequest("GET", "http://"+host+"/api/state", nil)
				req.Header.Set("Origin", origin)
				req.Header.Set("X-PrintBridge", header)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if (w.Code == 200) != (host == "localhost:18630" && origin == "http://localhost:18630" && header == "1") {
					t.Error(host, origin, header, w.Code)
				}
			}
		}
	}
	c := config{Settings: Settings{URL: "http://example.com", Name: "A"}, Token: token, Secret: secret}
	if a.save(c) == nil {
		t.Error("accepted insecure internet transport")
	}
	c.URL = "https://example.com"
	c.Printers = []string{"not-installed"}
	if a.save(c) == nil {
		t.Error("shared missing queue")
	}
	c.Printers = nil
	if err := a.save(c); err != nil {
		t.Fatal(err)
	}
	c.Token = ""
	c.Secret = ""
	c.Name = "B"
	if err := a.save(c); err != nil {
		t.Fatal(err)
	}
	c.URL = "https://different.example"
	if a.save(c) == nil {
		t.Error("reused token for a different server")
	}
	b, err := New(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	if b.cfg.Token != token || b.cfg.Secret != secret || b.cfg.Name != "B" || b.cfg.ID != a.cfg.ID {
		t.Error("config roundtrip")
	}
}

func TestPair(t *testing.T) {
	dir := t.TempDir()
	r, err := relay.Open(dir, token)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r)
	defer srv.Close()
	ctx := context.Background()
	a, b := newClient(t), newClient(t)
	for _, agent := range []*Agent{a, b} {
		c := config{Settings: Settings{URL: srv.URL, Name: "笔记本"}, Token: token, Secret: secret}
		if agent == b {
			agent.local = []string{"测试 A4"}
			c.Printers = agent.local
			c.Name = "办公室"
		}
		if err = agent.save(c); err != nil {
			t.Fatal(err)
		}
		if err = agent.heartbeat(ctx, agent.current()); err != nil {
			t.Fatal(err)
		}
	}
	if !a.lookup(b.cfg.ID, "测试 A4") {
		t.Fatal("missing printer")
	}
	doc := []byte("%PDF-1.4\nsome private print content")
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	form.WriteField("deviceId", b.cfg.ID)
	form.WriteField("printer", "测试 A4")
	form.WriteField("copies", "3")
	f, _ := form.CreateFormFile("file", "测试.pdf")
	f.Write(doc)
	form.Close()
	req := httptest.NewRequest("POST", "http://127.0.0.1:18630/api/jobs", &buf)
	req.Header.Set("X-PrintBridge", "1")
	req.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	a.Web("18630").ServeHTTP(w, req)
	if w.Code != 204 {
		t.Fatal(w.Body.String())
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil || bytes.Contains(data, doc) || bytes.Contains(data, []byte(secret)) {
			t.Fatal("unencrypted queue", err)
		}
	}
	var s protocol.Submission
	if err = b.request(ctx, b.cfg, "POST", "claim/"+b.cfg.ID, nil, &s); err != nil {
		t.Fatal(err)
	}
	if err = b.request(ctx, b.cfg, "POST", "claim/"+b.cfg.ID, nil, &protocol.Submission{}); err != io.EOF {
		t.Fatal("duplicate claim", err)
	}
	calls := 0
	b.print = func(name string, pdf []byte, copies int) error {
		calls++
		if name != "测试 A4" || !bytes.Equal(pdf, doc) || copies != 3 {
			t.Fatal("incorrect print data")
		}
		return nil
	}
	bad := s
	bad.Copies++
	if b.receive(b.cfg, bad) == nil {
		t.Fatal("altered copies")
	}
	bad = s
	bad.Data = slices.Clone(bad.Data)
	bad.Data[len(bad.Data)-1] ^= 1
	if b.receive(b.cfg, bad) == nil {
		t.Fatal("altered file")
	}
	wrong := b.cfg
	wrong.Secret += "other"
	if b.receive(wrong, s) == nil {
		t.Fatal("wrong key")
	}
	if err = b.receive(b.cfg, s); err != nil {
		t.Fatal(err)
	}
	if b.receive(b.cfg, s) == nil || calls != 1 {
		t.Fatal("duplicate local print")
	}
	b.report(ctx, b.cfg, s.ID, protocol.Result{Status: "submitted"})
	w = httptest.NewRecorder()
	a.state(w, httptest.NewRequest("GET", "/api/state", nil))
	var view struct{ Jobs []protocol.Job }
	if json.Unmarshal(w.Body.Bytes(), &view) != nil || len(view.Jobs) != 1 || view.Jobs[0].Status != "submitted" {
		t.Fatal(w.Body.String())
	}
	if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), token) {
		t.Fatal("exposed credentials")
	}
}

func TestNoRedirect(t *testing.T) {
	a := newClient(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/devices" {
			t.Error("followed redirect")
		}
		http.Redirect(w, r, "/other", 307)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	if err := a.save(config{Settings: Settings{URL: u.String(), Name: "A"}, Token: token, Secret: secret}); err != nil {
		t.Fatal(err)
	}
	if a.lookup("anything", "any") {
		t.Fatal("redirect was accepted")
	}
}
