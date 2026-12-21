package relay

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"printbridge/internal/protocol"
)

const (
	token    = "test-token-only-for-this-test"
	deviceID = "11111111111111111111111111111111"
	jobID    = "22222222222222222222222222222222"
	otherID  = "33333333333333333333333333333333"
)

func openRelay(t *testing.T, dir string) *Relay {
	t.Helper()
	r, err := Open(dir, token)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func call(r *Relay, path string, payload any) *httptest.ResponseRecorder {
	b, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	method := "POST"
	if payload == nil {
		method = "GET"
		b = nil
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func expect(t *testing.T, r *Relay, path string, payload any, status int) []byte {
	t.Helper()
	w := call(r, path, payload)
	if w.Code != status {
		t.Fatalf("%s: want %d, got %d: %s", path, status, w.Code, w.Body)
	}
	return w.Body.Bytes()
}

func share(t *testing.T, r *Relay) {
	t.Helper()
	expect(t, r, "/v1/heartbeat", protocol.Device{ID: deviceID, Name: "客厅", Printers: []string{"LaserJet"}, LastSeen: 1}, 204)
}

func sample() protocol.Submission {
	return protocol.Submission{
		Job:  protocol.Job{ID: jobID, DeviceID: deviceID, Printer: "LaserJet", Title: "合同.pdf", Sender: "工作室", Copies: 2, Status: "submitted", CreatedAt: 1},
		Data: []byte("opaque payload"),
	}
}

func TestAuthorization(t *testing.T) {
	if _, err := Open(t.TempDir(), "weak"); err == nil {
		t.Fatal("accepted weak token")
	}
	r := openRelay(t, t.TempDir())
	for path, status := range map[string]int{"/healthz": 200, "/v1/jobs": 401, "/v1/devices": 401} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != status {
			t.Errorf("%s: got %d", path, w.Code)
		}
	}
	expect(t, r, "/v1/heartbeat", protocol.Device{ID: deviceID, Name: "a\nb"}, 400)
	expect(t, r, "/v1/heartbeat", protocol.Device{ID: deviceID, Name: strings.Repeat("x", 600<<10)}, 413)
	expect(t, r, "/v1/jobs", sample(), 404)
	share(t, r)
	for _, mutate := range []func(s *protocol.Submission){
		func(s *protocol.Submission) { s.ID = "../not-allowed" },
		func(s *protocol.Submission) { s.Copies = 100 },
		func(s *protocol.Submission) { s.Data = nil },
		func(s *protocol.Submission) { s.Title = "" },
	} {
		s := sample()
		mutate(&s)
		expect(t, r, "/v1/jobs", s, 400)
	}
	s := sample()
	s.Printer = "private"
	expect(t, r, "/v1/jobs", s, 404)
}

func TestPersistentQueue(t *testing.T) {
	dir := t.TempDir()
	r := openRelay(t, dir)
	share(t, r)
	s := sample()
	expect(t, r, "/v1/jobs", s, 204)
	expect(t, r, "/v1/jobs", s, 409)
	expect(t, r, "/v1/finish/"+jobID, protocol.Result{Status: "failed"}, 409)
	r = openRelay(t, dir)
	if r.Devices[0].LastSeen <= 1 || r.Jobs[0].CreatedAt <= 1 || r.Jobs[0].Status != "queued" {
		t.Fatal("client overrode server fields")
	}
	raw := expect(t, r, "/v1/jobs", nil, 200)
	if bytes.Contains(raw, []byte(`"data"`)) {
		t.Fatal("metadata leaked data")
	}
	expect(t, r, "/v1/claim/"+otherID, true, 204)
	expect(t, r, "/v1/heartbeat", protocol.Device{ID: deviceID, Name: "客厅"}, 204)
	expect(t, r, "/v1/claim/"+deviceID, true, 204)
	share(t, r)
	var claimed protocol.Submission
	raw = expect(t, r, "/v1/claim/"+deviceID, true, 200)
	if err := json.Unmarshal(raw, &claimed); err != nil {
		t.Fatal(err)
	}
	if claimed.ID != jobID || claimed.Status != "printing" || !bytes.Equal(s.Data, claimed.Data) {
		t.Fatal(claimed)
	}
	r = openRelay(t, dir)
	expect(t, r, "/v1/claim/"+deviceID, true, 204)
	expect(t, r, "/v1/cancel/"+jobID, true, 409)
	expect(t, r, "/v1/finish/"+jobID, protocol.Result{Status: "queued"}, 400)
	for i := 0; i < 2; i++ {
		expect(t, r, "/v1/finish/"+jobID, protocol.Result{Status: "submitted"}, 204)
	}
	if _, err := os.Stat(r.blob(jobID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("blob retained after completion")
	}
	r = openRelay(t, dir)
	if r.Jobs[0].Status != "submitted" {
		t.Fatal("lost result")
	}
}

func TestClaimOnce(t *testing.T) {
	r := openRelay(t, t.TempDir())
	share(t, r)
	expect(t, r, "/v1/jobs", sample(), 204)
	var wg sync.WaitGroup
	results := make(chan int, 16)
	for i := 0; i < cap(results); i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- call(r, "/v1/claim/"+deviceID, true).Code }()
	}
	wg.Wait()
	close(results)
	count := 0
	for code := range results {
		switch code {
		case 200:
			count++
		case 204, 503:
		default:
			t.Fatalf("unexpected status %d", code)
		}
	}
	if count != 1 {
		t.Fatalf("%d claims", count)
	}
}

func TestCleanupAndLateResult(t *testing.T) {
	r := openRelay(t, t.TempDir())
	now := time.Now()
	r.now = func() time.Time { return now }
	share(t, r)
	s := sample()
	expect(t, r, "/v1/jobs", s, 204)
	s.ID = otherID
	expect(t, r, "/v1/jobs", s, 204)
	expect(t, r, "/v1/claim/"+deviceID, true, 200)
	now = now.Add(24 * time.Hour)
	expect(t, r, "/v1/claim/"+deviceID, true, 204)
	if err := r.maintain(); err != nil {
		t.Fatal(err)
	}
	if len(r.sizes) != 0 || r.Jobs[0].Status != "unknown" || r.Jobs[1].Status != "expired" {
		t.Fatal(r.state)
	}
	expect(t, r, "/v1/finish/"+jobID, protocol.Result{Status: "submitted"}, 204)
	now = now.Add(8 * 24 * time.Hour)
	if err := r.maintain(); err != nil {
		t.Fatal(err)
	}
	if len(r.Jobs) != 0 || len(r.Devices) != 0 {
		t.Fatal(r.state)
	}
}

func TestCancelAndRollback(t *testing.T) {
	dir := t.TempDir()
	r := openRelay(t, dir)
	share(t, r)
	expect(t, r, "/v1/jobs", sample(), 204)
	if err := os.Mkdir(filepath.Join(dir, "blocked"), 0700); err != nil {
		t.Fatal(err)
	}
	r.dir = filepath.Join(dir, "blocked", "missing")
	expect(t, r, "/v1/cancel/"+jobID, true, 500)
	if r.Jobs[0].Status != "queued" {
		t.Fatal("lost queue after write failure")
	}
	r.dir = dir
	expect(t, r, "/v1/cancel/"+jobID, true, 204)
	expect(t, r, "/v1/claim/"+deviceID, true, 204)
	if len(r.sizes) != 0 || r.Jobs[0].Status != "canceled" {
		t.Fatal(r.state)
	}
}
