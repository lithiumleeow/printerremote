package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"printbridge/internal/protocol"
	"printbridge/internal/winqueue"
)

type windowsPrinting struct {
	manage                                   sync.Mutex // serializes settings and queue installation, never held on a status poll
	mu                                       sync.Mutex
	enabled                                  bool
	startupErr, printErr, uploadErr, sending string
	wake                                     chan struct{}
}

func (a *Agent) StartWindows(ctx context.Context) {
	w := &a.native
	w.mu.Lock()
	defer w.mu.Unlock()
	w.enabled = true
	w.wake = make(chan struct{}, 1)
	go a.flushLoop(ctx, w.wake)
	l, err := net.Listen("tcp4", winqueue.Address)
	if err != nil {
		w.startupErr = fmt.Sprintf("无法监听本机 515 端口，请检查端口占用后重启印桥：%v", err)
		return
	}
	h := winqueue.Handler{
		Known:  func(key string) bool { _, ok := route(a.current(), key); return ok },
		Submit: a.enqueue,
		Error:  func(err error) { w.mu.Lock(); defer w.mu.Unlock(); w.printErr = err.Error() },
	}
	go func() {
		if err := h.Serve(ctx, l); err != nil && ctx.Err() == nil {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.startupErr = err.Error()
		}
	}()
}

func route(c config, key string) (winqueue.Queue, bool) {
	for _, q := range c.Queues {
		if key == "pb"+q.Key && idFormat.MatchString(q.DeviceID) && q.DeviceID != c.ID && !winqueue.IsVirtual(q.Printer) {
			return q, true
		}
	}
	return winqueue.Queue{}, false
}

func (a *Agent) windowsState(c config) any {
	w := &a.native
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.enabled {
		return nil
	}
	queues := []map[string]string{}
	for _, q := range c.Queues {
		queues = append(queues, map[string]string{"deviceId": q.DeviceID, "printer": q.Printer, "name": q.Name})
	}
	pending, err := a.pending()
	msg := w.uploadErr
	if err != nil {
		msg = err.Error()
	}
	return map[string]any{"queues": queues, "startupError": w.startupErr, "printError": w.printErr, "uploadError": msg, "pending": pending, "sending": w.sending}
}

func (a *Agent) queueAPI(w http.ResponseWriter, r *http.Request) {
	var v struct{ Action, DeviceID, Printer, ID string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&v); err != nil {
		http.Error(w, "参数无效", 400)
		return
	}
	if err := a.manageQueue(v.Action, v.DeviceID, v.Printer, v.ID); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	w.WriteHeader(204)
}

func (a *Agent) manageQueue(action, target, printer, id string) error {
	n := &a.native
	if !n.manage.TryLock() {
		return errors.New("正在修改打印机，请稍后再试")
	}
	defer n.manage.Unlock()
	n.mu.Lock()
	enabled, problem := n.enabled, n.startupErr
	n.mu.Unlock()
	if !enabled {
		return errors.New("仅 Windows 支持此操作")
	}
	if action == "discard" {
		if !idFormat.MatchString(id) {
			return errors.New("无效任务编号")
		}
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.sending == id {
			return errors.New("任务正在上传，请稍后核对打印记录")
		}
		if err := os.Remove(a.outboxFile(id)); err != nil {
			return err
		}
		n.uploadErr = ""
		return nil
	}
	if action != "add" && action != "remove" {
		return errors.New("无效操作")
	}
	c := a.current()
	if !c.Configured || !idFormat.MatchString(target) || target == c.ID || !validText(printer, 512) || winqueue.IsVirtual(printer) {
		return errors.New("请选另一台电脑上的实体打印机")
	}
	idx := slices.IndexFunc(c.Queues, func(q winqueue.Queue) bool { return q.DeviceID == target && q.Printer == printer })
	if action == "add" {
		if problem != "" {
			return errors.New(problem)
		}
		if !a.lookup(target, printer) {
			return errors.New("无法确认对端共享，请检查中转连接和设备")
		}
		if idx >= 0 {
			return winqueue.Manage(c.Queues[idx], false)
		}
		if len(c.Queues) >= 32 {
			return errors.New("本机最多可添加 32 个远程队列")
		}
		key := newID()[:24]
		q := winqueue.Queue{Key: key, Name: winqueue.Label(printer, key), Printer: printer, DeviceID: target}
		if err := winqueue.Manage(q, false); err != nil {
			return err
		}
		c.Queues = append(slices.Clone(c.Queues), q)
	} else {
		if idx < 0 {
			return errors.New("队列不存在")
		}
		if err := winqueue.Manage(c.Queues[idx], true); err != nil {
			return err
		}
		c.Queues = slices.Delete(slices.Clone(c.Queues), idx, idx+1)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := persist(a.dir, c); err != nil {
		return fmt.Errorf("Windows 已执行操作，写入本机配置失败：%w", err)
	}
	a.cfg = c
	return nil
}

// Local spool entries use the same end-to-end encrypted envelope and job ID
// as the relay. Never assign a new ID after a transport timeout.
func (a *Agent) outboxFile(id string) string { return filepath.Join(a.dir, "outbox", id+".json") }

func (a *Agent) pending() ([]string, error) {
	ids := []string{}
	entries, err := os.ReadDir(filepath.Join(a.dir, "outbox"))
	if os.IsNotExist(err) {
		return ids, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if ok && idFormat.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (a *Agent) enqueue(key, title string, pdf []byte) error {
	c := a.current()
	q, ok := route(c, key)
	if !ok || !c.Configured {
		return errors.New("找不到此打印机的转发设置")
	}
	if !validText(title, 512) {
		title = "Windows 打印任务.pdf"
	}
	j := protocol.Job{ID: newID(), DeviceID: q.DeviceID, Printer: q.Printer, Title: title, Sender: c.Name, Copies: 1, CreatedAt: time.Now().Unix()}
	data, err := seal(c.Secret, j, pdf)
	if err != nil {
		return err
	}
	b, err := json.Marshal(protocol.Submission{Job: j, Data: data})
	if err != nil {
		return err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if _, ok = route(a.cfg, key); !ok || a.cfg.URL != c.URL || a.cfg.Secret != c.Secret {
		return errors.New("设置已更改，请重新打印")
	}
	w := &a.native
	w.mu.Lock()
	defer w.mu.Unlock()
	ids, err := a.pending()
	if err != nil {
		return err
	}
	if len(ids) >= 20 {
		return errors.New("本机等待队列已满，请检查中转连接")
	}
	dir := filepath.Join(a.dir, "outbox")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err = atomicWrite(dir, j.ID+".json", b); err != nil {
		return err
	}
	w.printErr = ""
	select {
	case w.wake <- struct{}{}:
	default:
	}
	return nil
}

func (a *Agent) flushLoop(ctx context.Context, wake <-chan struct{}) {
	for ctx.Err() == nil {
		err := a.flushPending(ctx)
		a.native.mu.Lock()
		a.native.uploadErr = ""
		if err != nil {
			a.native.uploadErr = err.Error()
		}
		a.native.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-time.After(12 * time.Second):
		}
	}
}

// Only errors affecting the whole relay should stop unrelated queues.
// Keep a rejected or expired job visible until its owner discards it.
var errOutboxItem = errors.New("本机任务")

func (a *Agent) flushPending(ctx context.Context) error {
	ids, err := a.pending()
	if err != nil {
		return err
	}
	times := map[string]time.Time{}
	for _, id := range ids {
		if st, e := os.Stat(a.outboxFile(id)); e == nil {
			times[id] = st.ModTime()
		}
	}
	slices.SortStableFunc(ids, func(i, j string) int { return times[i].Compare(times[j]) })
	var first error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := a.forward(ctx, id); err != nil {
			if first == nil {
				first = err
			}
			if !errors.Is(err, errOutboxItem) {
				return err
			}
		}
	}
	return first
}

func (a *Agent) forward(ctx context.Context, id string) error {
	n := &a.native
	n.mu.Lock()
	n.sending = id
	n.mu.Unlock()
	defer func() { n.mu.Lock(); n.sending = ""; n.mu.Unlock() }()
	path := a.outboxFile(id)
	c := a.current()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var s protocol.Submission
	if json.Unmarshal(b, &s) != nil || s.ID != id {
		return fmt.Errorf("%w %s 已损坏，请移除", errOutboxItem, id[:8])
	}
	if time.Since(time.Unix(s.CreatedAt, 0)) >= 24*time.Hour {
		return fmt.Errorf("%w %s 已过期，请核对打印记录后移除", errOutboxItem, id[:8])
	}
	if err = a.request(ctx, c, "POST", "jobs", s, nil); err != nil {
		var problem *relayError
		if errors.As(err, &problem) {
			switch problem.status {
			case 400, 404, 413, 422:
				return fmt.Errorf("%w %s 暂未投递：%v", errOutboxItem, id[:8], err)
			case 409:
			// The relay might already have accepted this ID before a lost receipt.
			default:
				return err
			}
		}
		var jobs []protocol.Job
		if a.request(ctx, c, "GET", "jobs", nil, &jobs) != nil || !slices.ContainsFunc(jobs, func(j protocol.Job) bool { return j.ID == id && j.DeviceID == s.DeviceID && j.Printer == s.Printer }) {
			return fmt.Errorf("任务 %s 未确认，稍后重试：%w", id[:8], err)
		}
	}
	return os.Remove(path)
}
