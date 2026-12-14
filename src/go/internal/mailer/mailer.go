// Package mailer skickar e-post via SMTP över TLS.
package mailer

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

// Config beskriver SMTP-anslutningen.
type Config struct {
	// Addr är serverns adress, t.ex. stalwart-stalwart.stalwart.svc:465.
	Addr string

	// Username och Password används för SMTP AUTH. Tomma värden hoppar över
	// autentiseringen.
	Username string
	Password string

	// From är avsändaradressen.
	From string

	// ReplyTo läggs som Reply-To när den är satt.
	ReplyTo string

	// To är mottagarna.
	To []string

	// InsecureTLS hoppar över certifikatkontrollen. Används för interna
	// servrar med självsignerat certifikat.
	InsecureTLS bool
}

// Mailer skickar e-post.
type Mailer struct {
	config Config
}

// New skapar en mailer.
func New(config Config) *Mailer {
	return &Mailer{config: config}
}

// Enabled avgör om mailern har tillräcklig konfiguration för att skicka.
func (m *Mailer) Enabled() bool {
	return m != nil &&
		strings.TrimSpace(m.config.Addr) != "" &&
		strings.TrimSpace(m.config.From) != "" &&
		len(m.config.To) > 0
}

// Send skickar ett meddelande.
func (m *Mailer) Send(ctx context.Context, subject, body string) error {
	if !m.Enabled() {
		return fmt.Errorf("mailer: SMTP är inte konfigurerad")
	}

	message := buildMessage(m.config, subject, body, time.Now())

	if err := m.deliver(ctx, message); err != nil {
		return fmt.Errorf("mailer: skicka: %w", err)
	}

	return nil
}

// deliver ansluter med implicit TLS och skickar meddelandet.
func (m *Mailer) deliver(ctx context.Context, message string) error {
	host, _, err := net.SplitHostPort(m.config.Addr)
	if err != nil {
		host = m.config.Addr
	}

	dialer := &net.Dialer{Timeout: 15 * time.Second}
	tlsConfig := &tls.Config{
		ServerName:         host,
		InsecureSkipVerify: m.config.InsecureTLS,
		MinVersion:         tls.VersionTLS12,
	}

	conn, err := tls.DialWithDialer(dialer, "tcp", m.config.Addr, tlsConfig)
	if err != nil {
		return err
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()

		return err
	}
	defer client.Close()

	if m.config.Username != "" {
		auth := smtp.PlainAuth("", m.config.Username, m.config.Password, host)
		if err := client.Auth(auth); err != nil {
			return err
		}
	}

	// SMTP-envelopen tar bara adressen - visningsnamnet hör till headern.
	if err := client.Mail(envelopeAddress(m.config.From)); err != nil {
		return err
	}

	for _, recipient := range m.config.To {
		if err := client.Rcpt(envelopeAddress(recipient)); err != nil {
			return err
		}
	}

	writer, err := client.Data()
	if err != nil {
		return err
	}

	if _, err := writer.Write([]byte(message)); err != nil {
		_ = writer.Close()

		return err
	}

	if err := writer.Close(); err != nil {
		return err
	}

	return client.Quit()
}

// envelopeAddress tar fram den rena adressen ur "Namn <adress>".
func envelopeAddress(value string) string {
	address, err := mail.ParseAddress(value)
	if err != nil {
		return strings.TrimSpace(value)
	}

	return address.Address
}

// buildMessage bygger ett MIME-meddelande med UTF-8-text.
func buildMessage(config Config, subject, body string, now time.Time) string {
	var builder strings.Builder

	builder.WriteString("From: " + config.From + "\r\n")
	builder.WriteString("To: " + strings.Join(config.To, ", ") + "\r\n")
	if config.ReplyTo != "" {
		builder.WriteString("Reply-To: " + config.ReplyTo + "\r\n")
	}
	builder.WriteString("Subject: " + subject + "\r\n")
	builder.WriteString("Date: " + now.Format(time.RFC1123Z) + "\r\n")
	builder.WriteString("MIME-Version: 1.0\r\n")
	builder.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	builder.WriteString("Content-Transfer-Encoding: 8bit\r\n")
	builder.WriteString("\r\n")
	builder.WriteString(strings.ReplaceAll(body, "\n", "\r\n"))

	return builder.String()
}
