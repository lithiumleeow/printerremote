//go:build !windows

package printer

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

func cupsCommand(ctx context.Context, tool string, args ...string) (*exec.Cmd, error) {
	path, err := exec.LookPath(tool)
	if err != nil {
		return nil, fmt.Errorf("未找到 %s，请安装 CUPS 客户端（cups-client）并检查 PATH", tool)
	}
	return exec.CommandContext(ctx, path, args...), nil
}

func list(ctx context.Context) ([]string, error) {
	cmd, err := cupsCommand(ctx, "lpstat", "-p", "-v")
	if err != nil {
		return nil, err
	}
	// Make lpstat status text predictable even on localized desktops.
	cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C", "LANGUAGE=C")
	out, err := run(ctx, cmd, "读取 CUPS 打印机列表")
	if err != nil {
		return nil, err
	}
	names := []string{}
	virtual := make(map[string]bool)
	for _, line := range strings.Split(string(out), "\n") {
		if rest, ok := strings.CutPrefix(line, "printer "); ok {
			if fields := strings.Fields(rest); len(fields) > 0 {
				names = append(names, fields[0])
			}
		}
		// Re-sharing a locally installed PrintBridge destination can feed
		// incoming jobs back to the relay and create an endless print loop.
		if rest, ok := strings.CutPrefix(line, "device for "); ok {
			name, uri, ok := strings.Cut(rest, ": ")
			if !ok {
				continue
			}
			u, err := url.Parse(strings.TrimSpace(uri))
			if err == nil && u.Port() == "18631" && strings.HasPrefix(u.Path, "/printers/") {
				virtual[name] = true
			}
		}
	}
	return slices.DeleteFunc(names, func(name string) bool { return virtual[name] }), nil
}

func submit(ctx context.Context, name string, pdf []byte, copies int) error {
	cmd, err := cupsCommand(ctx, "lp", "-d", name, "-n", strconv.Itoa(copies),
		"-t", "PrintBridge", "-o", "fit-to-page", "-o", "document-format=application/pdf")
	if err != nil {
		return err
	}
	// No filenames on the command line: lp reads a single job from stdin.
	cmd.Stdin = bytes.NewReader(pdf)
	_, err = run(ctx, cmd, "提交到 CUPS")
	return err
}
