package relay

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"printbridge/internal/protocol"
)

func (r *Relay) routes() {
	r.mux.HandleFunc("POST /v1/heartbeat", r.heartbeat)
	r.mux.HandleFunc("GET /v1/devices", r.devices)
	r.mux.HandleFunc("GET /v1/jobs", r.jobs)
	r.mux.HandleFunc("POST /v1/jobs", r.submit)
	r.mux.HandleFunc("POST /v1/claim/{deviceID}", r.claim)
	r.mux.HandleFunc("POST /v1/finish/{jobID}", r.finish)
	r.mux.HandleFunc("POST /v1/cancel/{jobID}", r.cancel)
}

func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if req.URL.Path == "/healthz" && (req.Method == "GET" || req.Method == "HEAD") {
		w.Write([]byte("ok\n"))
		return
	}
	sum := sha256.Sum256([]byte(req.Header.Get("Authorization")))
	if subtle.ConstantTimeCompare(sum[:], r.auth[:]) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "中转服务令牌无效", 401)
		return
	}
	r.mux.ServeHTTP(w, req)
}

func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("send response: %v", err)
	}
}

func decode(w http.ResponseWriter, req *http.Request, v any, limit int64) bool {
	if req.ContentLength > limit {
		http.Error(w, "请求过大", 413)
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, limit))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		err = dec.Decode(new(struct{}))
		if err == io.EOF {
			return true
		}
	}
	var sizeErr *http.MaxBytesError
	if errors.As(err, &sizeErr) {
		http.Error(w, "请求过大", 413)
	} else {
		http.Error(w, "请求格式错误", 400)
	}
	return false
}

func storageError(w http.ResponseWriter, err error) {
	log.Printf("queue storage: %v", err)
	http.Error(w, "无法读写中转队列", 500)
}

func validName(s string, size int) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= size && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (r *Relay) deviceIndex(id string) int {
	return slices.IndexFunc(r.Devices, func(d protocol.Device) bool { return d.ID == id })
}

func (r *Relay) heartbeat(w http.ResponseWriter, req *http.Request) {
	var d protocol.Device
	if !decode(w, req, &d, 512<<10) {
		return
	}
	if !validID.MatchString(d.ID) || !validName(d.Name, 128) || len(d.Printers) > 128 {
		http.Error(w, "设备信息无效", 400)
		return
	}
	for _, printer := range d.Printers {
		if !validName(printer, 512) {
			http.Error(w, "打印机名称无效", 400)
			return
		}
	}
	if d.Printers == nil {
		d.Printers = []string{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	d.LastSeen = r.now().Unix()
	idx := r.deviceIndex(d.ID)
	if idx < 0 && len(r.Devices) >= maxDevices {
		http.Error(w, "设备数量已达上限", 409)
		return
	}
	// The same device needs no disk write on each heartbeat. Persist its
	// approximate last-seen time at least once per minute.
	if idx >= 0 {
		old := r.Devices[idx]
		if old.Name == d.Name && slices.Equal(old.Printers, d.Printers) && old.LastSeen/60 == d.LastSeen/60 {
			r.Devices[idx] = d
			w.WriteHeader(204)
			return
		}
	}
	prev := r.snapshot()
	if idx < 0 {
		r.Devices = append(r.Devices, d)
	} else {
		r.Devices[idx] = d
	}
	if err := r.commit(prev); err != nil {
		storageError(w, err)
		return
	}
	w.WriteHeader(204)
}

func (r *Relay) devices(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	devices := append([]protocol.Device{}, r.Devices...)
	r.mu.Unlock()
	respond(w, devices)
}

func (r *Relay) jobs(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	jobs := append([]protocol.Job{}, r.Jobs...)
	r.mu.Unlock()
	slices.Reverse(jobs)
	respond(w, jobs)
}

func (r *Relay) acquire(w http.ResponseWriter) bool {
	select {
	case r.transfers <- struct{}{}:
		return true
	default:
		w.Header().Set("Retry-After", "3")
		http.Error(w, "中转服务正忙，请稍后重试", 503)
		return false
	}
}

func (r *Relay) submit(w http.ResponseWriter, req *http.Request) {
	if !r.acquire(w) {
		return
	}
	defer func() { <-r.transfers }()
	var s protocol.Submission
	if !decode(w, req, &s, 35<<20) {
		return
	}
	j := s.Job
	if len(s.Data) > maxPayload {
		http.Error(w, "文件过大", 413)
		return
	}
	if len(s.Data) == 0 || !validID.MatchString(j.ID) || !validID.MatchString(j.DeviceID) || j.Copies < 1 || j.Copies > 99 ||
		!validName(j.Printer, 512) || !validName(j.Title, 512) || !validName(j.Sender, 128) {
		http.Error(w, "打印任务参数无效", 400)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.Jobs {
		if j.ID == existing.ID {
			http.Error(w, "任务已存在，请查看队列", 409)
			return
		}
	}
	idx := r.deviceIndex(j.DeviceID)
	if idx < 0 || !slices.Contains(r.Devices[idx].Printers, j.Printer) {
		http.Error(w, "目标打印机未共享", 404)
		return
	}
	total := len(s.Data)
	for _, n := range r.sizes {
		total += n
	}
	if len(r.sizes) >= maxActive || total > maxQueueBytes {
		http.Error(w, "中转队列已满", 507)
		return
	}
	j.Status, j.Message = "queued", ""
	j.CreatedAt = r.now().Unix()
	j.UpdatedAt = j.CreatedAt
	if err := r.write(r.blob(j.ID), s.Data); err != nil {
		storageError(w, err)
		return
	}
	r.sizes[j.ID] = len(s.Data)
	prev := r.snapshot()
	r.Jobs = append(r.Jobs, j)
	if err := r.commit(prev); err != nil {
		r.removeBlob(j.ID)
		storageError(w, err)
		return
	}
	w.WriteHeader(204)
}

func (r *Relay) claim(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("deviceID")
	if !validID.MatchString(id) {
		http.Error(w, "设备 ID 无效", 400)
		return
	}
	if !r.acquire(w) {
		return
	}
	defer func() { <-r.transfers }()
	s, err := r.next(id)
	if err != nil {
		storageError(w, err)
		return
	}
	if s == nil {
		w.WriteHeader(204)
		return
	}
	// A broken response may still have reached the print host. Leave the job
	// in printing state until reporting or timeout, never auto-requeue.
	respond(w, s)
}

func (r *Relay) next(id string) (*protocol.Submission, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.deviceIndex(id)
	if idx < 0 {
		return nil, nil
	}
	now := r.now()
	for i := range r.Jobs {
		j := &r.Jobs[i]
		if j.DeviceID != id || j.Status != "queued" || j.CreatedAt <= now.Add(-queuedTTL).Unix() || !slices.Contains(r.Devices[idx].Printers, j.Printer) {
			continue
		}
		data, err := os.ReadFile(r.blob(j.ID))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		prev := r.snapshot()
		j.UpdatedAt = now.Unix()
		if len(data) == 0 || len(data) != r.sizes[j.ID] {
			j.Status, j.Message = "failed", "文件丢失或损坏"
			if err := r.commit(prev); err != nil {
				return nil, err
			}
			r.removeBlob(j.ID)
			continue
		}
		j.Status = "printing"
		if err := r.commit(prev); err != nil {
			return nil, err
		}
		return &protocol.Submission{Job: *j, Data: data}, nil
	}
	return nil, nil
}

func (r *Relay) finish(w http.ResponseWriter, req *http.Request) {
	var result protocol.Result
	if !decode(w, req, &result, 16<<10) {
		return
	}
	if (result.Status != "submitted" && result.Status != "failed" && result.Status != "unknown") || utf8.RuneCountInString(result.Message) > 2048 {
		http.Error(w, "任务结果无效", 400)
		return
	}
	r.complete(w, req.PathValue("jobID"), "printing", result)
}

func (r *Relay) cancel(w http.ResponseWriter, req *http.Request) {
	r.complete(w, req.PathValue("jobID"), "queued", protocol.Result{Status: "canceled"})
}

func (r *Relay) complete(w http.ResponseWriter, id, from string, result protocol.Result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.Jobs {
		j := &r.Jobs[i]
		if j.ID != id {
			continue
		}
		if j.Status == result.Status {
			w.WriteHeader(204)
			return
		}
		// Late feedback can resolve an unknown result after the 30 min timeout.
		if j.Status != from && !(j.Status == "unknown" && from == "printing") {
			http.Error(w, "任务状态已变更", 409)
			return
		}
		prev := r.snapshot()
		j.Status, j.Message, j.UpdatedAt = result.Status, result.Message, r.now().Unix()
		if err := r.commit(prev); err != nil {
			storageError(w, err)
			return
		}
		r.removeBlob(id)
		w.WriteHeader(204)
		return
	}
	http.Error(w, "找不到打印任务", 404)
}
