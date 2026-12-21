// Package ipp implements a loopback, single-document PDF queue. It forwards
// complete documents to the relay and never opens a client-supplied URI.
package ipp

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"unicode/utf8"
)

const (
	printJob    = 2
	validateJob = 4
	cancelJob   = 8
	getJob      = 9
	getJobs     = 10
	getPrinter  = 11

	badRequest     = 0x400
	notPossible    = 0x404
	notFound       = 0x406
	tooLarge       = 0x408
	badFormat      = 0x40a
	badAttribute   = 0x40b
	badCharset     = 0x40d
	badCompression = 0x40f
	serverError    = 0x500
	unsupported    = 0x501
	badVersion     = 0x503

	integer  = 0x21
	boolean  = 0x22
	enum     = 0x23
	text     = 0x41
	name     = 0x42
	keyword  = 0x44
	uri      = 0x45
	charset  = 0x47
	language = 0x48
	mimeType = 0x49
)

var be = binary.BigEndian

func number(n int) string {
	return string(be.AppendUint32(nil, uint32(n)))
}

type attributes struct {
	values    map[string]string
	requested map[string]bool
}

func (a attributes) intValue(key string, fallback int) int {
	s, ok := a.values[key]
	if !ok {
		return fallback
	}
	if len(s) != 4 {
		return -1
	}
	return int(int32(be.Uint32([]byte(s))))
}

func readString(r io.Reader) (string, bool) {
	var size [2]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return "", false
	}
	data := make([]byte, be.Uint16(size[:]))
	_, err := io.ReadFull(r, data)
	return string(data), err == nil
}

// An IPP header is followed by attribute groups and the raw PDF. Bound
// parsing separately so thousands of tiny attributes cannot exhaust memory.
func parseAttributes(r io.Reader) (attributes, int) {
	a := attributes{map[string]string{}, map[string]bool{}}
	rd := io.LimitReader(r, 64<<10)
	var t [1]byte
	group, depth := byte(0), 0
	prev := ""
	for i := 0; i < 1024; i++ {
		if _, err := io.ReadFull(rd, t[:]); err != nil {
			return a, badRequest
		}
		tag := t[0]
		if tag == 3 {
			if depth != 0 || i < 4 || (a.values["printer-uri"] == "" && a.values["job-uri"] == "") {
				return a, badRequest
			}
			if !strings.EqualFold(a.values["attributes-charset"], "utf-8") {
				return a, badCharset
			}
			return a, 0
		}
		if tag == 1 && i == 0 || tag == 2 && i >= 4 && group == 1 && depth == 0 {
			group, prev = tag, ""
			continue
		}
		if group == 0 || tag < 0x10 {
			return a, badRequest
		}
		key, ok := readString(rd)
		if !ok || len(key) > 255 {
			return a, badRequest
		}
		v, ok := readString(rd)
		if !ok {
			return a, badRequest
		}
		if depth > 0 {
			if key != "" {
				return a, badRequest
			}
			switch tag {
			case 0x34:
				depth++
			case 0x37:
				depth--
			}
			continue
		}
		if tag == 0x34 {
			depth++
		}
		if (i == 1 && (key != "attributes-charset" || tag != charset)) ||
			(i == 2 && (key != "attributes-natural-language" || tag != language || v == "")) ||
			(i == 3 && ((key != "printer-uri" && key != "job-uri") || tag != uri)) {
			return a, badRequest
		}
		if key == "" {
			if prev == "" {
				return a, badRequest
			}
			key = prev
			switch key {
			case "requested-attributes":
				a.requested[v] = true
			case "copies", "printer-uri", "job-uri", "job-id", "document-format", "compression":
				return a, badRequest
			}
			continue
		}
		// The CUPS 2.4 backend can append its generic streaming MIME type
		// after the PDF type on a chunked Print-Job. Keep the specific type.
		if key == "document-format" && a.values[key] == "application/pdf" &&
			tag == mimeType && (v == "application/octet-stream" || v == "application/pdf") {
			continue
		}
		if _, exists := a.values[key]; exists {
			return a, badRequest
		}
		prev = key
		switch key {
		case "copies", "job-id", "limit":
			if tag != integer || len(v) != 4 {
				return a, badRequest
			}
		case "job-name", "document-name", "requesting-user-name":
			if !utf8.ValidString(v) || len(v) > 255 || strings.ContainsAny(v, "\x00\n\r") {
				return a, badRequest
			}
		case "requested-attributes":
			a.requested[v] = true
		}
		a.values[key] = v
	}
	return a, tooLarge
}

type response struct {
	bytes.Buffer
	filter map[string]bool
}

func (p *response) attribute(tag byte, key string, values ...string) {
	if len(p.filter) > 0 && !p.filter["all"] && !p.filter[key] {
		return
	}
	for _, v := range values {
		p.field(tag, key, v)
		key = ""
	}
}
func (p *response) field(tag byte, key, v string) {
	p.WriteByte(tag)
	for _, s := range []string{key, v} {
		p.Write(be.AppendUint16(nil, uint16(len(s))))
		p.WriteString(s)
	}
}
func (p *response) start(header []byte) {
	p.Write(header)
	p.WriteByte(1)
	p.attribute(charset, "attributes-charset", "utf-8")
	p.attribute(language, "attributes-natural-language", "en")
}
