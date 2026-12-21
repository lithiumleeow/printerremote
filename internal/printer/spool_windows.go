package printer

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"unicode/utf16"
)

//go:embed spool.ps1
var script string

func powershell(ctx context.Context, operation string, variables ...string) ([]byte, error) {
	// Windows PowerShell expects UTF-16LE for -EncodedCommand. Only the static
	// script is encoded. Printer names, paths and counts are never code.
	units := utf16.Encode([]rune(script))
	buf := make([]byte, len(units)*2)
	for i, unit := range units {
		binary.LittleEndian.PutUint16(buf[2*i:], unit)
	}
	root := os.Getenv("SystemRoot")
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("未找到 Windows 系统目录")
	}
	exe := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, exe, "-NoLogo", "-NoProfile", "-NonInteractive",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(buf))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), variables...)
	return run(ctx, cmd, operation)
}

func list(ctx context.Context) ([]string, error) {
	out, err := powershell(ctx, "读取 Windows 打印机列表", "PB_ACTION=list")
	if err != nil {
		return nil, err
	}
	names := []string{}
	if err := json.Unmarshal(out, &names); err != nil {
		return nil, fmt.Errorf("Windows 打印机列表解析失败：%w", err)
	}
	return names, nil
}

func submit(ctx context.Context, name string, pdf []byte, copies int) error {
	dir, err := os.MkdirTemp("", "PrintBridge-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "job.pdf")
	if err := os.WriteFile(path, pdf, 0600); err != nil {
		return err
	}
	_, err = powershell(ctx, "提交到 Windows 打印队列",
		"PB_ACTION=print", "PB_PRINTER="+name, "PB_PDF="+path, "PB_COPIES="+strconv.Itoa(copies))
	return err
}
