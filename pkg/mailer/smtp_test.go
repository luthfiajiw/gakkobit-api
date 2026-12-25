package mailer

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
)

func TestBuildMIMESanitizesHeadersAndEncodesUTF8(t *testing.T) {
	raw, err := buildMIME(
		"noreply@gakkobit.id\r\nBcc: evil@attacker.com",
		"student@example.com\r\nCc: leak@attacker.com",
		"Pengingat Belajar 日本語\r\nX-Injected: bad",
		"Halo 日本語 belajar setiap hari!",
		"<p>Halo <strong>日本語</strong></p>",
		[]Attachment{
			{
				Filename:    "logo\"\r\nX-Bad: 1.png",
				ContentType: "image/png\r\nX-Type: bad",
				ContentID:   "gakkobit-logo\r\nX-CID: bad",
				Data:        []byte("pngdata"),
				Inline:      true,
			},
		},
		map[string]string{
			"List-Unsubscribe\r\nX-Evil": "<https://gakkobit.id/unsub>\r\nInjected: yes",
		},
	)
	if err != nil {
		t.Fatalf("buildMIME failed: %v", err)
	}

	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("mail.ReadMessage failed: %v", err)
	}
	if msg.Header.Get("Bcc") != "" || msg.Header.Get("Cc") != "" || msg.Header.Get("X-Injected") != "" || msg.Header.Get("X-Evil") != "" {
		t.Fatalf("header injection succeeded: %#v", msg.Header)
	}
	if strings.Contains(msg.Header.Get("Subject"), "\r") || strings.Contains(msg.Header.Get("Subject"), "\n") {
		t.Fatalf("subject contains raw newline: %q", msg.Header.Get("Subject"))
	}
	dec := new(mime.WordDecoder)
	decodedSubject, err := dec.DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatalf("DecodeHeader failed: %v", err)
	}
	if !strings.Contains(decodedSubject, "日本語") {
		t.Fatalf("decoded subject = %q, want Japanese text preserved", decodedSubject)
	}

	mediaType, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/related" {
		t.Fatalf("Content-Type = %q, err = %v", msg.Header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	altPart, err := mr.NextPart()
	if err != nil {
		t.Fatalf("expected alternative part: %v", err)
	}
	altType, altParams, err := mime.ParseMediaType(altPart.Header.Get("Content-Type"))
	if err != nil || altType != "multipart/alternative" {
		t.Fatalf("alt Content-Type = %q, err = %v", altPart.Header.Get("Content-Type"), err)
	}
	altReader := multipart.NewReader(altPart, altParams["boundary"])
	textPart, err := altReader.NextRawPart()
	if err != nil {
		t.Fatalf("expected text part: %v", err)
	}
	if textPart.Header.Get("Content-Transfer-Encoding") != "quoted-printable" {
		t.Fatalf("expected quoted-printable encoding, got %q", textPart.Header.Get("Content-Transfer-Encoding"))
	}
	textBytes, err := io.ReadAll(quotedprintable.NewReader(textPart))
	if err != nil || !strings.Contains(string(textBytes), "日本語") {
		t.Fatalf("text part = %q, err = %v", string(textBytes), err)
	}
}
