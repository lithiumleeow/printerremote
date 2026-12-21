package ipp

import (
	"strconv"
	"unicode/utf8"
)

func (p *response) job(j receipt, uptime int) {
	p.WriteByte(2)
	p.attribute(integer, "job-id", number(j.id))
	p.attribute(uri, "job-uri", j.printerURI+"/"+strconv.Itoa(j.id))
	p.attribute(uri, "job-printer-uri", j.printerURI)
	p.attribute(name, "job-name", j.title)
	p.attribute(name, "job-originating-user-name", j.user)
	// RFC 8011: the local forwarding service is done. The downstream
	// device may still be offline; only the relay knows its queue status.
	p.attribute(enum, "job-state", number(9))
	p.attribute(keyword, "job-state-reasons", "queued-in-device")
	p.attribute(text, "job-state-message", "Forwarded to PrintBridge. Check the relay queue for delivery status.")
	p.attribute(integer, "copies", number(j.copies))
	p.attribute(integer, "job-printer-up-time", number(uptime))
	for _, k := range []string{"time-at-creation", "time-at-processing", "time-at-completed"} {
		p.attribute(integer, k, number(j.when))
	}
}

func (p *response) printer(address, printer string, uptime int) {
	p.WriteByte(4)
	for len(printer) > 127 {
		_, size := utf8.DecodeLastRuneInString(printer)
		printer = printer[:len(printer)-size]
	}
	p.attribute(name, "printer-name", printer)
	p.attribute(text, "printer-info", "PrintBridge PDF relay")
	p.attribute(text, "printer-location", "PrintBridge")
	p.attribute(text, "printer-make-and-model", "PrintBridge PDF")
	p.attribute(uri, "printer-more-info", "http://127.0.0.1:18630/")
	p.attribute(uri, "printer-uri-supported", address)
	p.attribute(keyword, "uri-security-supported", "none")
	p.attribute(keyword, "uri-authentication-supported", "none")
	p.attribute(enum, "printer-state", number(3))
	p.attribute(keyword, "printer-state-reasons", "none")
	p.attribute(boolean, "printer-is-accepting-jobs", "\x01")
	p.attribute(integer, "printer-up-time", number(uptime))
	p.attribute(integer, "queued-job-count", number(0))
	p.attribute(charset, "charset-configured", "utf-8")
	p.attribute(charset, "charset-supported", "utf-8")
	p.attribute(language, "natural-language-configured", "en")
	p.attribute(language, "generated-natural-language-supported", "en")
	p.attribute(keyword, "ipp-versions-supported", "1.0", "1.1", "2.0")
	p.attribute(enum, "operations-supported", number(printJob), number(validateJob), number(cancelJob), number(getJob), number(getJobs), number(getPrinter))
	p.attribute(keyword, "pdl-override-supported", "not-attempted")
	p.attribute(mimeType, "document-format-default", "application/pdf")
	p.attribute(mimeType, "document-format-supported", "application/pdf", "application/octet-stream")
	p.attribute(keyword, "compression-supported", "none")
	p.attribute(0x33, "job-k-octets-supported", number(1)+number(maxPDF/1024))
	p.attribute(integer, "copies-default", number(1))
	p.attribute(0x33, "copies-supported", number(1)+number(99))
	p.attribute(boolean, "multiple-document-jobs-supported", "\x00")
	p.attribute(boolean, "page-ranges-supported", "\x00")
	// The virtual queue preserves PDF color and page sizes. The physical
	// printer applies its own media and color defaults when spooling.
	p.attribute(boolean, "color-supported", "\x01")
	const a4 = "iso_a4_210x297mm"
	p.attribute(keyword, "media-default", a4)
	p.attribute(keyword, "media-supported", a4, "na_letter_8.5x11in")
	if len(p.filter) == 0 || p.filter["all"] || p.filter["media-col-default"] {
		p.field(0x34, "media-col-default", "")
		p.field(0x4a, "", "media-size")
		p.field(0x34, "", "")
		p.field(0x4a, "", "x-dimension")
		p.field(integer, "", number(21000))
		p.field(0x4a, "", "y-dimension")
		p.field(integer, "", number(29700))
		p.field(0x37, "", "")
		p.field(0x37, "", "")
	}
}
