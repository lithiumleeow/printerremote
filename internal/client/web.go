package client

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"printbridge/internal/ipp"
	"printbridge/internal/protocol"
)

//go:embed web
var files embed.FS

// Restrict both listeners to the matching loopback Host (DNS rebinding),
// and reject cross-origin browser requests, including simple form POSTs.
func protect(port string, web bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; img-src 'self' data:")
		origin := r.Header.Get("Origin")
		if (r.Host != "127.0.0.1:"+port && r.Host != "localhost:"+port && r.Host != "[::1]:"+port) ||
			(origin != "" && (!web || origin != "http://"+r.Host)) ||
			(web && strings.HasPrefix(r.URL.Path, "/api/") && r.Header.Get("X-PrintBridge") != "1") {
			http.Error(w, "禁止跨站访问", 403)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *Agent) IPP() http.Handler {
	a.mu.Lock()
	a.ippEnabled = true
	a.mu.Unlock()
	return protect("18631", false, ipp.Handler(a.lookup, a.submit))
}

func (a *Agent) Web(port string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/windows", a.queueAPI)
	dir, _ := fs.Sub(files, "web")
	mux.Handle("GET /", http.FileServer(http.FS(dir)))
	mux.HandleFunc("GET /api/state", a.state)
	mux.HandleFunc("GET /api/local", func(w http.ResponseWriter, r *http.Request) {
		a.refresh()
		a.mu.RLock()
		local, msg := a.local, a.printerError
		a.mu.RUnlock()
		sendJSON(w, map[string]any{"local": local, "printerError": msg})
	})
	mux.HandleFunc("POST /api/config", func(w http.ResponseWriter, r *http.Request) {
		var next config
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&next); err != nil {
			http.Error(w, "无法读取设置", 400)
			return
		}
		if err := a.save(next); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /api/jobs", a.upload)
	mux.HandleFunc("POST /api/cancel/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !idFormat.MatchString(id) {
			http.Error(w, "无效任务", 400)
			return
		}
		if err := a.request(r.Context(), a.current(), "POST", "cancel/"+id, nil, nil); err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		w.WriteHeader(204)
	})
	return protect(port, true, mux)
}

func (a *Agent) save(next config) error {
	a.native.manage.Lock()
	defer a.native.manage.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	next.ID = a.cfg.ID
	next.Queues = a.cfg.Queues
	if next.Token == "" {
		if strings.TrimRight(strings.TrimSpace(next.URL), "/") != a.cfg.URL {
			return errors.New("更换中转地址时须重新填写令牌")
		}
		next.Token = a.cfg.Token
	}
	if next.Secret == "" {
		next.Secret = a.cfg.Secret
	}
	if err := next.validate(); err != nil {
		return err
	}
	if a.cfg.URL != next.URL && len(next.Queues) > 0 {
		return errors.New("请先移除本机的印桥虚拟打印机，再更换中转地址")
	}
	if a.cfg.URL != next.URL || a.cfg.Secret != next.Secret {
		pending, err := a.pending()
		if err != nil {
			return err
		}
		if len(pending) > 0 {
			return errors.New("本机还有待发送任务，请先处理完再更改中转或密钥")
		}
	}
	for _, p := range next.Printers {
		if !slices.Contains(a.local, p) && !slices.Contains(a.cfg.Printers, p) {
			return errors.New("本机找不到所选打印机，请刷新列表")
		}
	}
	if err := persist(a.dir, next); err != nil {
		return err
	}
	a.cfg = next
	select {
	case a.wake <- struct{}{}:
	default:
	}
	return nil
}

func sendJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (a *Agent) state(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	c, local, msg, enabled := a.cfg, a.local, a.printerError, a.ippEnabled
	a.mu.RUnlock()
	devices, jobs := []protocol.Device{}, []protocol.Job{}
	status := ""
	if c.Configured {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		err := a.request(ctx, c, "GET", "devices", nil, &devices)
		if err == nil {
			err = a.request(ctx, c, "GET", "jobs", nil, &jobs)
		}
		if err != nil {
			status = err.Error()
		}
	}
	sendJSON(w, map[string]any{"windows": a.windowsState(c), "ipp": enabled, "config": c.Settings, "local": local, "printerError": msg, "online": c.Configured && status == "", "error": status, "devices": devices, "jobs": jobs})
}

func (a *Agent) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPDF+(64<<10))
	if err := r.ParseMultipartForm(maxPDF + (64 << 10)); err != nil {
		http.Error(w, "上传格式无效或文件超过 25 MiB", 400)
		return
	}
	defer r.MultipartForm.RemoveAll()
	f, h, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "请选择一个 PDF 文件", 400)
		return
	}
	defer f.Close()
	pdf, err := io.ReadAll(io.LimitReader(f, maxPDF+1))
	if err != nil {
		http.Error(w, "无法读取文件", 400)
		return
	}
	copies, _ := strconv.Atoi(r.PostFormValue("copies"))
	if _, err := a.submit(r.PostFormValue("deviceId"), r.PostFormValue("printer"), h.Filename, copies, pdf); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	w.WriteHeader(204)
}
