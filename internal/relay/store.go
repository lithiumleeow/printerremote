package relay

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"printbridge/internal/protocol"
)

const (
	maxDevices    = 128
	maxActive     = 500
	maxHistory    = 2000
	maxQueueBytes = 1 << 30
	maxPayload    = (25 << 20) + 64
	queuedTTL     = 24 * time.Hour
	printingTTL   = 30 * time.Minute
	retention     = 7 * 24 * time.Hour
)

var validID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type state struct {
	Devices []protocol.Device `json:"devices"`
	Jobs    []protocol.Job    `json:"jobs"` // Insertion order, oldest first.
}

// A single relay owns this directory. Metadata is replaced atomically. A payload
// is written before its queue entry and removed only after a terminal commit.
type Relay struct {
	dir       string
	auth      [sha256.Size]byte
	mux       *http.ServeMux
	transfers chan struct{}
	now       func() time.Time
	mu        sync.Mutex
	state
	sizes map[string]int
}

func Open(dir, token string) (*Relay, error) {
	if len(token) < 24 || len(token) > 512 || strings.IndexFunc(token, func(c rune) bool { return c < 33 || c > 126 }) >= 0 {
		return nil, errors.New("RELAY_TOKEN must be 24–512 printable ASCII characters without spaces")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	r := &Relay{
		dir: dir, auth: sha256.Sum256([]byte("Bearer " + token)),
		mux: http.NewServeMux(), transfers: make(chan struct{}, 2),
		now: time.Now, sizes: make(map[string]int),
	}
	b, err := os.ReadFile(filepath.Join(dir, "queue.json"))
	if err == nil {
		if err = json.Unmarshal(b, &r.state); err != nil {
			return nil, fmt.Errorf("read queue.json: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// An interrupted claim can already be printing on a computer. Never
	// return it to the queue, even after a relay restart.
	for i := range r.Jobs {
		j := &r.Jobs[i]
		if !validID.MatchString(j.ID) {
			return nil, errors.New("invalid ID in queue.json")
		}
		if active(*j) {
			fi, err := os.Stat(r.blob(j.ID))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			if err != nil || fi.Size() <= 0 || fi.Size() > maxPayload {
				j.Status = "failed"
				j.Message = "文件丢失或损坏，请先核实打印机状态"
				j.UpdatedAt = r.now().Unix()
			} else {
				r.sizes[j.ID] = int(fi.Size())
			}
		}
	}
	r.prune()
	for _, j := range r.Jobs {
		if !active(j) {
			delete(r.sizes, j.ID)
		}
	}
	if err := r.save(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		id, ok := strings.CutSuffix(name, ".blob")
		if !entry.IsDir() && (strings.HasPrefix(name, ".printbridge-tmp-") || ok && validID.MatchString(id) && r.sizes[id] == 0) {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				return nil, err
			}
		}
	}
	r.routes()
	return r, nil
}

func active(j protocol.Job) bool       { return j.Status == "queued" || j.Status == "printing" }
func (r *Relay) blob(id string) string { return filepath.Join(r.dir, id+".blob") }

func (r *Relay) write(path string, data []byte) error {
	f, err := os.CreateTemp(r.dir, ".printbridge-tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	if dir, err := os.Open(r.dir); err == nil {
		if err := dir.Sync(); err != nil {
			log.Printf("sync data directory: %v", err)
		}
		dir.Close()
	}
	return nil
}

func (r *Relay) save() error {
	b, err := json.Marshal(r.state)
	if err != nil {
		return err
	}
	return r.write(filepath.Join(r.dir, "queue.json"), b)
}

func (r *Relay) snapshot() state {
	return state{Devices: slices.Clone(r.Devices), Jobs: slices.Clone(r.Jobs)}
}

// commit requires the mutex. On failure restore the previous in-memory queue.
func (r *Relay) commit(prev state) error {
	if err := r.save(); err != nil {
		r.state = prev
		return err
	}
	return nil
}

func (r *Relay) removeBlob(id string) {
	if err := os.Remove(r.blob(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("delete job payload: %v", err)
		return
	}
	delete(r.sizes, id)
}

func (r *Relay) prune() bool {
	now := r.now()
	changed := false
	terminal := 0
	keep := make(map[string]bool)
	for i := len(r.Jobs) - 1; i >= 0; i-- {
		j := &r.Jobs[i]
		if j.Status == "queued" && j.CreatedAt <= now.Add(-queuedTTL).Unix() {
			j.Status, j.Message, j.UpdatedAt = "expired", "等待超过 24 小时，任务已过期", now.Unix()
			changed = true
		}
		if j.Status == "printing" && j.UpdatedAt <= now.Add(-printingTTL).Unix() {
			j.Status, j.Message, j.UpdatedAt = "unknown", "打印端未回报结果，请先核实打印机状态，避免重复打印", now.Unix()
			changed = true
		}
		if active(*j) {
			keep[j.DeviceID] = true
			continue
		}
		if j.UpdatedAt <= now.Add(-retention).Unix() || terminal >= maxHistory {
			j.ID = ""
			changed = true
			continue
		}
		terminal++
	}
	r.Jobs = slices.DeleteFunc(r.Jobs, func(j protocol.Job) bool { return j.ID == "" })
	n := len(r.Devices)
	r.Devices = slices.DeleteFunc(r.Devices, func(d protocol.Device) bool {
		return !keep[d.ID] && d.LastSeen <= now.Add(-retention).Unix()
	})
	return changed || n != len(r.Devices)
}

func (r *Relay) maintain() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev := r.snapshot()
	if r.prune() {
		if err := r.commit(prev); err != nil {
			return err
		}
	}
	live := map[string]bool{}
	for _, j := range r.Jobs {
		if active(j) {
			live[j.ID] = true
		}
	}
	for id := range r.sizes {
		if !live[id] {
			r.removeBlob(id)
		}
	}
	return nil
}

func (r *Relay) Maintain(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := r.maintain(); err != nil {
				log.Printf("maintain queue: %v", err)
			}
		}
	}
}
