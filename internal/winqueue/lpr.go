// Package winqueue connects a Windows Standard TCP/IP port in LPR mode
// to PrintBridge. The only supported transport is IPv4 loopback.
package winqueue

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const Address = "127.0.0.1:515"
const MaxPDF = 25 << 20

// Submit must durably accept the document before the final LPR acknowledgement.
type Handler struct {
	Known  func(queue string) bool
	Submit func(queue, title string, pdf []byte) error
	Error  func(error)
}

func (h Handler) Serve(ctx context.Context, l net.Listener) error {
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	slots := make(chan struct{}, 3)
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				defer c.Close()
				c.SetDeadline(time.Now().Add(3 * time.Minute))
				if err := h.handle(c); err != nil {
					c.Write([]byte{1})
					if h.Error != nil {
						h.Error(err)
					}
				}
			}()
		default:
			c.Close()
		}
	}
}

func readCommand(r *bufio.Reader) (byte, string, error) {
	line, err := r.ReadSlice('\n')
	if err != nil || len(line) < 2 {
		return 0, "", errors.New("LPR 指令不完整")
	}
	return line[0], strings.TrimSpace(string(line[1:])), nil
}

func (h Handler) handle(c io.ReadWriter) error {
	r := bufio.NewReader(c)
	op, arg, err := readCommand(r)
	if err != nil {
		return nil
	} // port probe
	queue, _, _ := strings.Cut(arg, " ")
	if queue == "" || !h.Known(queue) {
		return errors.New("未配置此打印端口")
	}
	if op == 3 || op == 4 {
		_, err = c.Write([]byte("no entries\n"))
		return err
	}
	if op != 2 {
		return errors.New("不支持该 LPR 指令")
	}
	var pdf, ctrl []byte
	for i := 0; i < 2; i++ {
		if _, err = c.Write([]byte{0}); err != nil {
			return err
		}
		op, arg, err = readCommand(r)
		if err != nil {
			return err
		}
		if op == 1 {
			_, err = c.Write([]byte{0})
			return err
		}
		if (op != 2 && op != 3) || (op == 2 && ctrl != nil) || (op == 3 && pdf != nil) {
			return errors.New("LPR 任务格式错误")
		}
		count, _, ok := strings.Cut(arg, " ")
		n, err := strconv.Atoi(count)
		if !ok || err != nil || n <= 0 || n > MaxPDF || (op == 2 && n > 64<<10) {
			return fmt.Errorf("打印数据大小无效，最大 25 MiB，请检查是否已启用 LPR 字节计数")
		}
		if _, err = c.Write([]byte{0}); err != nil {
			return err
		}
		data := make([]byte, n)
		if _, err = io.ReadFull(r, data); err != nil {
			return errors.New("打印数据传输中断")
		}
		if end, err := r.ReadByte(); err != nil || end != 0 {
			return errors.New("打印数据缺少结束标记")
		}
		if op == 2 {
			ctrl = data
		} else {
			pdf = data
		}
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(pdf), []byte("%%EOF")) {
		return errors.New("未收到完整 PDF，请检查 Microsoft Print to PDF 驱动")
	}
	title := "Windows 打印任务.pdf"
	for _, line := range strings.Split(string(ctrl), "\n") {
		if strings.HasPrefix(line, "J") && len(line) > 1 && utf8.ValidString(line) {
			name := strings.TrimSpace(line[1:])
			if name != "" && len(name) <= 512 && !strings.ContainsAny(name, "\x00\r") {
				title = name
			}
			break
		}
	}
	if err = h.Submit(queue, title, pdf); err != nil {
		return err
	}
	_, err = c.Write([]byte{0})
	return err
}
