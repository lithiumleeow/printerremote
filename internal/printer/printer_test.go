package printer

import (
	"strings"
	"testing"
)

func TestInvalidPrintArguments(t *testing.T) {
	for _, test := range []struct {
		name   string
		pdf    string
		copies int
		want   string
	}{
		{"\n", "%PDF-1.5", 1, "名称"},
		{"Queue\x00Name", "%PDF-1.5", 1, "名称"},
		{"Queue", "%PDF-1.5", 0, "份数"},
		{"Queue", "%PDF-1.5", 100, "份数"},
		{"Queue", "PCL data", 1, "PDF"},
	} {
		err := Print(test.name, []byte(test.pdf), test.copies)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Print(%+v) returned %v", test, err)
		}
	}
}
