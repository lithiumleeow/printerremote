package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"printbridge/internal/client"
)

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Run(); err != nil {
		log.Printf("请手动打开 %s", url)
	}
}
func serve(l net.Listener, h http.Handler) {
	s := http.Server{Handler: h, ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 180 * time.Second, WriteTimeout: 4 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	if err := s.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Print(err)
	}
}

func main() {
	dir, err := os.UserConfigDir()
	if err != nil {
		startupError(err)
		return
	}
	folder := flag.String("config-dir", filepath.Join(dir, "PrintBridge"), "本机配置目录")
	port := flag.Int("port", 18630, "本机网页端口")
	headless := flag.Bool("no-browser", false, "不自动打开浏览器")
	noIPP := flag.Bool("no-ipp", false, "关闭本机 IPP 接口")
	flag.Parse()
	addr := "127.0.0.1:" + strconv.Itoa(*port)
	url := "http://" + addr + "/"
	a, err := client.New(*folder)
	if err != nil {
		startupError(err)
		return
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) || (runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(10048))) {
			if !*headless {
				openBrowser(url)
			}
			return
		}
		startupError(err)
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go a.Run(ctx)
	go serve(l, a.Web(strconv.Itoa(*port)))
	if runtime.GOOS == "windows" {
		a.StartWindows(ctx)
	} else if !*noIPP {
		if ipp, err := net.Listen("tcp", "127.0.0.1:18631"); err != nil {
			log.Printf("IPP 未启动：%v", err)
		} else {
			go serve(ipp, a.IPP())
		}
	}
	if !*headless {
		go openBrowser(url)
	}
	runDesktop(ctx, url)
}
