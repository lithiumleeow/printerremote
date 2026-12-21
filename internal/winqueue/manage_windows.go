package winqueue

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
	"unicode/utf16"
)

//go:embed manage.ps1
var script string

func encoded(s string) string {
	b := utf16.Encode([]rune(s))
	out := make([]byte, 2*len(b))
	for i, u := range b {
		binary.LittleEndian.PutUint16(out[i*2:], u)
	}
	return base64.StdEncoding.EncodeToString(out)
}

// Only fixed operations on locally generated, namespaced queues are elevated.
// Pass the display name as data, never interpret printer names as shell code.
func Manage(q Queue, remove bool) error {
	if !regexp.MustCompile("^[a-f0-9]{24}$").MatchString(q.Key) || q.Name != Label(q.Printer, q.Key) {
		return errors.New("无效队列")
	}
	root := os.Getenv("SystemRoot")
	if !filepath.IsAbs(root) {
		return errors.New("无效系统目录")
	}
	ps := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	prefix := fmt.Sprintf("$name=[Text.Encoding]::Unicode.GetString([Convert]::FromBase64String('%s'))\n$key='%s'\n$remove=$%t\n", encoded(q.Name), q.Key, remove)
	payload := encoded(prefix + script)
	wrapper := `$ErrorActionPreference='Stop'
if (([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
 & "$PSHOME\powershell.exe" -NoProfile -NonInteractive -EncodedCommand ` + payload + `
 exit $LASTEXITCODE
}
try {
 $p=Start-Process -FilePath "$PSHOME\powershell.exe" -Verb RunAs -Wait -PassThru -WindowStyle Hidden -ArgumentList '-NoProfile -NonInteractive -EncodedCommand ` + payload + `'
 exit $p.ExitCode
} catch { exit 38 }`
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-Command", wrapper)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	b, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return errors.New("操作超时，请检查系统打印队列")
	}
	messages := map[int]string{30: "无效安装参数", 31: "同名队列已存在且不属于印桥", 32: "端口配置不匹配，未改动系统队列", 33: "请先完成或取消该打印机的待处理作业", 34: "请在 Windows 功能中启用 Microsoft Print to PDF", 35: "无法创建本地 LPR 端口，请检查打印服务", 36: "无法创建打印机，请检查打印驱动及权限", 37: "无法管理队列，请检查 Print Spooler 服务", 38: "未获得管理员授权", 39: "队列已移除，Windows 仍占用端口。请稍后再次点击移除"}
	if cmd.ProcessState != nil {
		if msg := messages[cmd.ProcessState.ExitCode()]; msg != "" {
			return fmt.Errorf("%s %.240s", msg, b)
		}
	}
	return fmt.Errorf("无法调用 Windows 打印管理：%w", err)
}
