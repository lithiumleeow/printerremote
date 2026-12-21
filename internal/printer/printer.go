// Package printer sends PDFs to installed OS queues. A successful Print means
// the spooler accepted the job. It cannot guarantee that paper has come out.
package printer

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	listTimeout  = 15 * time.Second
	printTimeout = 5 * time.Minute
)

func validName(name string) bool {
	return strings.TrimSpace(name) != "" && utf8.ValidString(name) &&
		strings.IndexFunc(name, unicode.IsControl) == -1
}

// List returns the local printer queue names in stable order.
func List() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
	defer cancel()
	names, err := list(ctx)
	if err != nil {
		return nil, err
	}
	names = slices.DeleteFunc(names, func(name string) bool { return !validName(name) })
	slices.Sort(names)
	return slices.Compact(names), nil
}

// Print validates the destination again immediately before submission. Never
// silently use the default printer if a shared queue has been removed.
func Print(name string, pdf []byte, copies int) error {
	if !validName(name) {
		return fmt.Errorf("打印机名称无效")
	}
	if copies < 1 || copies > 99 {
		return fmt.Errorf("打印份数应为 1 到 99")
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		return fmt.Errorf("仅支持 PDF 文件")
	}
	names, err := List()
	if err != nil {
		return err
	}
	if !slices.Contains(names, name) {
		return fmt.Errorf("本机找不到打印机 %q，请检查打印机设置", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), printTimeout)
	defer cancel()
	return submit(ctx, name, pdf, copies)
}

func run(ctx context.Context, cmd *exec.Cmd, operation string) ([]byte, error) {
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s超时，请检查系统打印队列后再重试", operation)
	}
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			if reason := strings.TrimSpace(string(exit.Stderr)); reason != "" {
				return nil, fmt.Errorf("%s失败：%.500s", operation, reason)
			}
		}
		return nil, fmt.Errorf("%s失败：%w", operation, err)
	}
	return out, nil
}
