// Package client joins a local OS spooler to a private PrintBridge relay.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"printbridge/internal/printer"
	"printbridge/internal/protocol"
)

type Agent struct {
	native       windowsPrinting
	ippEnabled   bool
	dir          string
	mu           sync.RWMutex
	cfg          config // immutable snapshot, replaced atomically
	local        []string
	printerError string
	wake         chan struct{}
	slots        chan struct{}
	remote       *http.Client
	print        func(string, []byte, int) error
}

func New(dir string) (*Agent, error) {
	c, err := readConfig(dir)
	if err != nil {
		return nil, err
	}
	a := &Agent{dir: dir, cfg: c, local: []string{}, wake: make(chan struct{}, 1), slots: make(chan struct{}, 2),
		remote: &http.Client{Timeout: 165 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, print: printer.Print}
	return a, nil
}
func (a *Agent) current() config { a.mu.RLock(); defer a.mu.RUnlock(); return a.cfg }
func (a *Agent) refresh() {
	list, err := printer.List()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.printerError = ""
	if err != nil {
		a.printerError = err.Error()
	}
	if list == nil {
		list = []string{}
	}
	a.local = list
}

type relayError struct {
	status int
	body   string
}

func (e *relayError) Error() string {
	return fmt.Sprintf("中转服务返回 %d：%s", e.status, e.body)
}

func (a *Agent) request(ctx context.Context, c config, method, path string, in, out any) error {
	if !c.Configured {
		return errors.New("请先设置中转服务")
	}
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL+"/v1/"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.remote.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接中转服务：%w", err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return &relayError{res.StatusCode, strings.TrimSpace(string(raw))}
	}
	if res.StatusCode == 204 && out != nil {
		return io.EOF
	}
	if out == nil {
		if res.StatusCode != 204 {
			return errors.New("响应异常，请核对中转地址和版本")
		}
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 36<<20)).Decode(out)
}

func (a *Agent) heartbeat(ctx context.Context, c config) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	d := protocol.Device{ID: c.ID, Name: c.Name, Printers: c.Printers}
	return a.request(ctx, c, "POST", "heartbeat", d, nil)
}

func (a *Agent) Run(ctx context.Context) {
	go a.refresh()
	go a.receiver(ctx)
	for {
		c := a.current()
		if c.Configured {
			if err := a.heartbeat(ctx, c); err != nil && ctx.Err() == nil {
				log.Print(err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-a.wake:
		case <-time.After(12 * time.Second):
		}
	}
}

func (a *Agent) receiver(ctx context.Context) {
	for ctx.Err() == nil {
		c := a.current()
		if len(c.Printers) != 0 {
			var s protocol.Submission
			err := a.request(ctx, c, "POST", "claim/"+c.ID, nil, &s)
			if err == nil {
				result := protocol.Result{Status: "submitted"}
				if err := a.receive(c, s); err != nil {
					msg := []rune(err.Error())
					result = protocol.Result{Status: "failed", Message: string(msg[:min(len(msg), 1024)])}
				}
				if idFormat.MatchString(s.ID) {
					a.report(ctx, c, s.ID, result)
				}
				continue
			}
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				log.Print(err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (a *Agent) receive(c config, s protocol.Submission) error {
	if s.DeviceID != c.ID || !slices.Contains(c.Printers, s.Printer) {
		return errors.New("目标打印机未授权")
	}
	pdf, err := unseal(c.Secret, s)
	if err != nil {
		return err
	}
	now := a.current()
	if now.URL != c.URL || now.Token != c.Token || now.Secret != c.Secret || !slices.Contains(now.Printers, s.Printer) {
		return errors.New("共享设置已变更")
	}
	if err := reserve(a.dir, s.ID); err != nil {
		return err
	}
	return a.print(s.Printer, pdf, s.Copies)
}

// Retries only acknowledge an existing job, never resubmit its PDF.
func (a *Agent) report(ctx context.Context, c config, id string, r protocol.Result) {
	for i := 0; i < 6; i++ {
		timeout, cancel := context.WithTimeout(ctx, 12*time.Second)
		err := a.request(timeout, c, "POST", "finish/"+id, r, nil)
		cancel()
		if err == nil {
			return
		}
		log.Print("回传打印状态失败：", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second << i):
		}
	}
}

func (a *Agent) lookup(device, name string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var devices []protocol.Device
	if a.request(ctx, a.current(), "GET", "devices", nil, &devices) != nil {
		return false
	}
	for _, d := range devices {
		if d.ID == device && slices.Contains(d.Printers, name) {
			return true
		}
	}
	return false
}

func (a *Agent) submit(device, name, title string, copies int, pdf []byte) (string, error) {
	if !idFormat.MatchString(device) || !validText(name, 512) || !validText(title, 512) || copies < 1 || copies > 99 {
		return "", errors.New("无效的打印参数")
	}
	if len(pdf) > maxPDF || !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		return "", errors.New("请选择 25 MiB 以内的 PDF 文件")
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		return "", errors.New("正在上传其他任务，请稍后再试")
	}
	c := a.current()
	if !c.Configured {
		return "", errors.New("请先配置中转服务")
	}
	j := protocol.Job{ID: newID(), DeviceID: device, Printer: name, Title: title, Sender: c.Name, Copies: copies}
	data, err := seal(c.Secret, j, pdf)
	if err != nil {
		return "", err
	}
	if err = a.request(context.Background(), c, "POST", "jobs", protocol.Submission{Job: j, Data: data}, nil); err != nil {
		return "", fmt.Errorf("%w。重试前请先核对队列", err)
	}
	return j.ID, nil
}
