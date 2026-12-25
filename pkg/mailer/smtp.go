package mailer

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"net/textproto"
	"sort"
	"strings"
	"time"
)

const defaultSMTPTimeout = 30 * time.Second

type SMTPConfig struct {
	Host     string
	Port     string
	Username string
	Password string
	From     string
}

type smtpMailer struct {
	cfg SMTPConfig
}

func NewSMTPMailer(cfg SMTPConfig) Mailer {
	if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.Port) == "" || strings.TrimSpace(cfg.From) == "" {
		return nil
	}
	return &smtpMailer{cfg: cfg}
}

func (m *smtpMailer) Send(ctx context.Context, to string, subject string, textBody string, htmlBody string) error {
	return m.SendWithAttachments(ctx, to, subject, textBody, htmlBody, nil)
}

func (m *smtpMailer) SendWithAttachments(ctx context.Context, to string, subject string, textBody string, htmlBody string, attachments []Attachment) error {
	return m.SendWithHeaders(ctx, to, subject, textBody, htmlBody, attachments, nil)
}

func sanitizeHeaderValue(value string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(value, "\r", ""), "\n", ""))
}

func sanitizeHeaderParam(value string) string {
	v := sanitizeHeaderValue(value)
	return strings.ReplaceAll(strings.ReplaceAll(v, `"`, ""), `\`, "")
}

func buildMIME(from, to, subject, textBody, htmlBody string, attachments []Attachment, headers map[string]string) ([]byte, error) {
	cleanFrom := sanitizeHeaderValue(from)
	cleanTo := sanitizeHeaderValue(to)
	if cleanFrom == "" || cleanTo == "" {
		return nil, errors.New("smtp sender and recipient must not be empty")
	}
	cleanSubject := mime.QEncoding.Encode("utf-8", sanitizeHeaderValue(subject))

	var bodyBuf bytes.Buffer
	var rootContentType string

	writeAltParts := func(w *multipart.Writer) error {
		if textBody != "" {
			h := make(textproto.MIMEHeader)
			h.Set("Content-Type", `text/plain; charset="UTF-8"`)
			h.Set("Content-Transfer-Encoding", "quoted-printable")
			part, err := w.CreatePart(h)
			if err != nil {
				return err
			}
			qp := quotedprintable.NewWriter(part)
			if _, err := qp.Write([]byte(textBody)); err != nil {
				_ = qp.Close()
				return err
			}
			if err := qp.Close(); err != nil {
				return err
			}
		}
		if htmlBody != "" {
			h := make(textproto.MIMEHeader)
			h.Set("Content-Type", `text/html; charset="UTF-8"`)
			h.Set("Content-Transfer-Encoding", "quoted-printable")
			part, err := w.CreatePart(h)
			if err != nil {
				return err
			}
			qp := quotedprintable.NewWriter(part)
			if _, err := qp.Write([]byte(htmlBody)); err != nil {
				_ = qp.Close()
				return err
			}
			if err := qp.Close(); err != nil {
				return err
			}
		}
		return nil
	}

	if len(attachments) > 0 {
		relWriter := multipart.NewWriter(&bodyBuf)
		rootContentType = fmt.Sprintf(`multipart/related; boundary="%s"`, relWriter.Boundary())

		var altBuf bytes.Buffer
		altWriter := multipart.NewWriter(&altBuf)
		if err := writeAltParts(altWriter); err != nil {
			return nil, err
		}
		if err := altWriter.Close(); err != nil {
			return nil, err
		}

		altHeader := make(textproto.MIMEHeader)
		altHeader.Set("Content-Type", fmt.Sprintf(`multipart/alternative; boundary="%s"`, altWriter.Boundary()))
		altPart, err := relWriter.CreatePart(altHeader)
		if err != nil {
			return nil, err
		}
		if _, err := altPart.Write(altBuf.Bytes()); err != nil {
			return nil, err
		}

		for _, att := range attachments {
			ctype := sanitizeHeaderValue(att.ContentType)
			if ctype == "" {
				ctype = "application/octet-stream"
			}
			filename := sanitizeHeaderParam(att.Filename)
			contentID := sanitizeHeaderParam(att.ContentID)

			attHeader := make(textproto.MIMEHeader)
			attHeader.Set("Content-Type", fmt.Sprintf(`%s; name="%s"`, ctype, filename))
			attHeader.Set("Content-Transfer-Encoding", "base64")
			if att.Inline && contentID != "" {
				attHeader.Set("Content-ID", fmt.Sprintf("<%s>", contentID))
				attHeader.Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, filename))
			} else {
				attHeader.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
			}

			attPart, err := relWriter.CreatePart(attHeader)
			if err != nil {
				return nil, err
			}
			encoded := base64.StdEncoding.EncodeToString(att.Data)
			for i := 0; i < len(encoded); i += 76 {
				end := min(i+76, len(encoded))
				if _, err := attPart.Write([]byte(encoded[i:end] + "\r\n")); err != nil {
					return nil, err
				}
			}
		}

		if err := relWriter.Close(); err != nil {
			return nil, err
		}
	} else {
		altWriter := multipart.NewWriter(&bodyBuf)
		rootContentType = fmt.Sprintf(`multipart/alternative; boundary="%s"`, altWriter.Boundary())
		if err := writeAltParts(altWriter); err != nil {
			return nil, err
		}
		if err := altWriter.Close(); err != nil {
			return nil, err
		}
	}

	var msg bytes.Buffer
	fmt.Fprintf(&msg, "From: %s\r\n", cleanFrom)
	fmt.Fprintf(&msg, "To: %s\r\n", cleanTo)
	fmt.Fprintf(&msg, "Subject: %s\r\n", cleanSubject)
	if len(headers) > 0 {
		keys := make([]string, 0, len(headers))
		for k := range headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			kClean := sanitizeHeaderValue(k)
			vClean := sanitizeHeaderValue(headers[k])
			if kClean != "" && vClean != "" {
				fmt.Fprintf(&msg, "%s: %s\r\n", kClean, vClean)
			}
		}
	}
	msg.WriteString("MIME-Version: 1.0\r\n")
	fmt.Fprintf(&msg, "Content-Type: %s\r\n\r\n", rootContentType)
	msg.Write(bodyBuf.Bytes())
	return msg.Bytes(), nil
}

func (m *smtpMailer) SendWithHeaders(ctx context.Context, to string, subject string, textBody string, htmlBody string, attachments []Attachment, headers map[string]string) error {
	cleanFrom := sanitizeHeaderValue(m.cfg.From)
	cleanTo := sanitizeHeaderValue(to)
	payload, err := buildMIME(cleanFrom, cleanTo, subject, textBody, htmlBody, attachments, headers)
	if err != nil {
		return err
	}

	addr := net.JoinHostPort(m.cfg.Host, m.cfg.Port)
	host := m.cfg.Host

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tlsConfig := &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
	}

	var conn net.Conn
	if m.cfg.Port == "465" {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: tlsConfig}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("failed to dial smtp server: %w", err)
	}
	defer conn.Close()

	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(defaultSMTPTimeout)
	}
	_ = conn.SetDeadline(deadline)

	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Now())
	})
	defer stopCancel()

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("failed to create smtp client: %w", err)
	}
	defer client.Close()

	if m.cfg.Port != "465" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsConfig); err != nil {
				return fmt.Errorf("failed to start tls: %w", err)
			}
		}
	}

	if m.cfg.Username != "" {
		auth := smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth failed: %w", err)
		}
	}

	if err := client.Mail(cleanFrom); err != nil {
		return fmt.Errorf("smtp MAIL FROM failed: %w", err)
	}
	if err := client.Rcpt(cleanTo); err != nil {
		return fmt.Errorf("smtp RCPT TO failed: %w", err)
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp DATA failed: %w", err)
	}

	if _, err := w.Write(payload); err != nil {
		_ = w.Close()
		return fmt.Errorf("smtp write body failed: %w", err)
	}

	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp close writer failed: %w", err)
	}

	return client.Quit()
}
