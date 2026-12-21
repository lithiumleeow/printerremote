package winqueue

import (
	"strings"
	"unicode"
)

type Queue struct {
	Key      string `json:"key"`
	DeviceID string `json:"deviceId"`
	Printer  string `json:"printer"`
	Name     string `json:"name"`
}

func Label(printer, key string) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" ._-()", r) {
			return r
		}
		return '-'
	}, printer)
	r := []rune(strings.TrimSpace(s))
	return "印桥 - " + string(r[:min(len(r), 48)]) + " - " + key[:8]
}

func IsVirtual(p string) bool { return strings.HasPrefix(p, "印桥 - ") }
