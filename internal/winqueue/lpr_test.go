package winqueue

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type duplex struct {
	*strings.Reader
	out bytes.Buffer
}

func (c *duplex) Write(b []byte) (int, error) { return c.out.Write(b) }
func file(op byte, b string) string           { return fmt.Sprintf("%c%d file\n%s\x00", op, len(b), b) }

func TestLPR(t *testing.T) {
	const doc = "%PDF-1.7\nhello\n%%EOF\r\n"
	const queue = "\x02pb123\n"
	data := file(3, doc)
	ctrl := file(2, "HPC\nJ办公测试\n")
	for _, files := range []string{data + ctrl, ctrl + data} {
		calls := 0
		h := Handler{Known: func(q string) bool { return q == "pb123" }, Submit: func(q, title string, b []byte) error {
			calls++
			if q != "pb123" || title != "办公测试" || string(b) != doc {
				t.Fatal(q, title, string(b))
			}
			return nil
		}}
		wire := &duplex{Reader: strings.NewReader(queue + files)}
		if err := h.handle(wire); err != nil || calls != 1 || !bytes.Equal(wire.out.Bytes(), make([]byte, 5)) {
			t.Fatal(err, calls, wire.out.Bytes())
		}
		h.Submit = func(string, string, []byte) error { return errors.New("disk full") }
		wire = &duplex{Reader: strings.NewReader(queue + files)}
		if err := h.handle(wire); err == nil || wire.out.Len() != 4 {
			t.Fatal("failed write was acknowledged")
		}
	}
}

func TestLPRReject(t *testing.T) {
	h := Handler{Known: func(q string) bool { return q == "pb123" }, Submit: func(string, string, []byte) error { t.Fatal("unexpected submission"); return nil }}
	ctrl := file(2, "JTest\n")
	data := file(3, "%PDF-1.4\n%%EOF")
	for _, s := range []string{"\x02unknown\n" + ctrl + data, "\x05pb123\n", "\x02pb123\n" + ctrl + ctrl, "\x02pb123\n" + data + data,
		"\x02pb123\n" + ctrl + file(3, "%PDF-1.4"), "\x02pb123\n" + ctrl + file(3, "bad\n%%EOF"), "\x02pb123\n" + ctrl + data[:len(data)-1],
		"\x02pb123\n\x0326214401 huge\n", "\x02pb123\n\x02-1 invalid\n"} {
		if err := h.handle(&duplex{Reader: strings.NewReader(s)}); err == nil {
			t.Fatal("accepted malformed LPR job")
		}
	}
}

func TestDisplayName(t *testing.T) {
	name := Label("A/测试, `$[]*;"+strings.Repeat("超长", 400), "12345678")
	if !IsVirtual(name) || !strings.HasSuffix(name, "12345678") || strings.ContainsAny(name, "/,`$[]*;") || len([]rune(name)) > 70 {
		t.Fatal(name)
	}
}
