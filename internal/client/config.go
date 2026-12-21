package client

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"printbridge/internal/winqueue"
)

var idFormat = regexp.MustCompile("^[a-f0-9]{32}$")
var tokenFormat = regexp.MustCompile("^[!-~]{24,512}$")

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type Settings struct {
	URL        string   `json:"url"`
	Name       string   `json:"name"`
	Printers   []string `json:"printers"`
	ID         string   `json:"id"`
	Configured bool     `json:"configured"`
}

type config struct {
	Queues []winqueue.Queue `json:"queues,omitempty"`
	Settings
	Token  string `json:"token"`
	Secret string `json:"secret"`
}

func validText(v string, maxLen int) bool {
	return strings.TrimSpace(v) != "" && utf8.ValidString(v) && utf8.RuneCountInString(v) <= maxLen && strings.IndexFunc(v, unicode.IsControl) < 0
}

func (c *config) validate() error {
	c.Name = strings.TrimSpace(c.Name)
	c.URL = strings.TrimRight(strings.TrimSpace(c.URL), "/")
	u, err := url.Parse(c.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return errors.New("请输入中转服务根地址，例如 https://print.example.com")
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	if u.Scheme != "https" && !(local && u.Scheme == "http") {
		return errors.New("公网中转必须使用 HTTPS")
	}
	if !validText(c.Name, 128) || !idFormat.MatchString(c.ID) {
		return errors.New("设备名须为 1–128 个字符，设备标识须有效")
	}
	if !tokenFormat.MatchString(c.Token) {
		return errors.New("中转令牌须为 24–512 个可见 ASCII 字符")
	}
	if !validText(c.Secret, 512) || utf8.RuneCountInString(c.Secret) < 16 || c.Secret == c.Token {
		return errors.New("请使用独立的 16–512 位文件密钥，不能与中转令牌相同")
	}
	if len(c.Printers) > 128 {
		return errors.New("最多共享 128 台打印机")
	}
	for _, p := range c.Printers {
		if !validText(p, 512) {
			return errors.New("打印机名无效")
		}
	}
	if c.Printers == nil {
		c.Printers = []string{}
	}
	c.Configured = true
	return nil
}

func readConfig(dir string) (config, error) {
	var c config
	if err := os.MkdirAll(dir, 0700); err != nil {
		return c, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if os.IsNotExist(err) {
		c.ID = newID()
		c.Name, _ = os.Hostname()
		if !validText(c.Name, 128) {
			c.Name = "我的电脑"
		}
		c.Printers = []string{}
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("无法读取配置文件：%w", err)
	}
	return c, c.validate()
}

func persist(dir string, c config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(dir, "config.json", b)
}

func atomicWrite(dir, name string, b []byte) error {
	f, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}
