// Package mail sends plain-text mail through the operator's SMTP server
// (IPAM_SMTP_*). cloudipam runs no mail service of its own.
package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Nevana/cloudipam/internal/auth"
)

// How the connection is encrypted (IPAM_SMTP_TLS).
const (
	StartTLS    = "starttls" // upgrade a plain connection; fails when the server offers none
	ImplicitTLS = "tls"
	NoTLS       = "none"
)

const timeout = 20 * time.Second

var defaultPorts = map[string]string{StartTLS: "587", ImplicitTLS: "465", NoTLS: "25"}

// Config is the SMTP server. An empty Host turns mail off.
type Config struct {
	Host, Port, Username, Password, From, TLS string
	URL                                       string // of this cloudipam, named at the end of every mail
}

// Message is one plain-text mail.
type Message struct {
	To            []string
	Subject, Text string
}

// Mailer sends mail. A nil Mailer is valid: mail is off.
type Mailer struct {
	cfg  Config
	from *mail.Address
	tls  *tls.Config
}

// ErrOff is returned while no SMTP server is set.
var ErrOff = errors.New("mail is off: environment variable IPAM_SMTP_HOST is not set on the server")

// New checks the settings; it returns nil when mail is off.
func New(c Config) (*Mailer, error) {
	if c.Host == "" {
		return nil, nil
	}
	if c.TLS == "" {
		c.TLS = StartTLS
	}
	if defaultPorts[c.TLS] == "" {
		return nil, errors.New("IPAM_SMTP_TLS must be starttls, tls or none")
	}
	if c.Port == "" {
		c.Port = defaultPorts[c.TLS]
	}
	if n, err := strconv.Atoi(c.Port); err != nil || n < 1 || n > 65535 {
		return nil, errors.New("IPAM_SMTP_PORT must be a port number")
	}
	from, err := mail.ParseAddress(c.From)
	if err != nil {
		return nil, errors.New(`IPAM_SMTP_FROM must be an email address, e.g. "cloudipam <ipam@example.com>"`)
	}
	if from.Name == "" {
		from.Name = "cloudipam"
	}
	if (c.Username == "") != (c.Password == "") {
		return nil, errors.New("IPAM_SMTP_USERNAME and IPAM_SMTP_PASSWORD must be set together")
	}
	if c.Username != "" && c.TLS == NoTLS {
		return nil, errors.New("IPAM_SMTP_TLS=none would send the SMTP password unencrypted; use starttls or tls")
	}
	return &Mailer{cfg: c, from: from, tls: &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}}, nil
}

// Send delivers m to every recipient the server accepts and returns the ones
// it refused. It fails when nobody would get the mail.
func (m *Mailer) Send(ctx context.Context, msg Message) (refused []string, err error) {
	if m == nil {
		return nil, ErrOff
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c, err := m.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("SMTP server: %w", err)
	}
	defer func() { _ = c.Close() }()
	// The envelope sender's domain, since a container's hostname is rarely a valid one.
	if err := c.Hello(m.domain()); err != nil {
		return nil, fmt.Errorf("SMTP server: %w", err)
	}
	if m.cfg.TLS == StartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return nil, errors.New("the SMTP server offers no STARTTLS; set IPAM_SMTP_TLS to tls or none")
		}
		if err := c.StartTLS(m.tls); err != nil {
			return nil, fmt.Errorf("SMTP STARTTLS: %w", err)
		}
	}
	if m.cfg.Username != "" {
		a, err := m.auth(c)
		if err != nil {
			return nil, err
		}
		if err := c.Auth(a); err != nil {
			return nil, fmt.Errorf("SMTP sign-in: %w", err)
		}
	}
	if err := c.Mail(m.from.Address); err != nil {
		return nil, fmt.Errorf("SMTP sender refused: %w", err)
	}
	var last error
	for _, to := range msg.To {
		if err := c.Rcpt(to); err != nil {
			refused, last = append(refused, to), err
		}
	}
	if len(refused) == len(msg.To) {
		return refused, fmt.Errorf("SMTP server refused every recipient: %w", last)
	}
	w, err := c.Data()
	if err != nil {
		return refused, fmt.Errorf("SMTP server: %w", err)
	}
	if _, err := w.Write(m.encode(msg, time.Now())); err != nil {
		return refused, fmt.Errorf("SMTP server: %w", err)
	}
	if err := w.Close(); err != nil {
		return refused, fmt.Errorf("SMTP server refused the mail: %w", err)
	}
	_ = c.Quit() // the server has the mail already
	return refused, nil
}

func (m *Mailer) dial(ctx context.Context) (*smtp.Client, error) {
	addr := net.JoinHostPort(m.cfg.Host, m.cfg.Port)
	var conn net.Conn
	var err error
	if m.cfg.TLS == ImplicitTLS {
		conn, err = (&tls.Dialer{Config: m.tls}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	if t, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(t)
	}
	c, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		_ = conn.Close()
	}
	return c, err
}

func (m *Mailer) domain() string {
	return m.from.Address[strings.LastIndexByte(m.from.Address, '@')+1:]
}

func (m *Mailer) auth(c *smtp.Client) (smtp.Auth, error) {
	_, offered := c.Extension("AUTH")
	switch mechs := strings.Fields(strings.ToUpper(offered)); {
	case slices.Contains(mechs, "PLAIN"):
		return smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, m.cfg.Host), nil
	case slices.Contains(mechs, "LOGIN"):
		return &loginAuth{m.cfg.Username, m.cfg.Password}, nil
	}
	return nil, errors.New("the SMTP server offers neither AUTH PLAIN nor AUTH LOGIN")
}

// loginAuth is AUTH LOGIN, the only password mechanism of Microsoft's servers;
// net/smtp has just PLAIN and CRAM-MD5.
type loginAuth struct{ username, password string }

func (a *loginAuth) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !s.TLS {
		return "", nil, errors.New("unencrypted connection")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(prompt []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(string(prompt))) {
	case "username:":
		return []byte(a.username), nil
	case "password:":
		return []byte(a.password), nil
	}
	return nil, errors.New("unexpected AUTH LOGIN prompt")
}

// encode builds the message. Names from the database end up in the subject:
// line breaks become spaces, so they cannot start another header.
func (m *Mailer) encode(msg Message, now time.Time) []byte {
	to := make([]string, len(msg.To))
	for i, a := range msg.To {
		to[i] = (&mail.Address{Address: a}).String()
	}
	var b bytes.Buffer
	for _, h := range [][2]string{
		{"From", m.from.String()},
		{"To", strings.Join(to, ",\r\n ")},
		{"Subject", mime.QEncoding.Encode("utf-8", strings.Join(strings.Fields(msg.Subject), " "))},
		{"Date", now.Format(time.RFC1123Z)},
		{"Message-ID", "<" + auth.RandomString(18) + "@" + m.domain() + ">"},
		{"Auto-Submitted", "auto-generated"}, // keeps out-of-office replies away
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	q := quotedprintable.NewWriter(&b) // a bytes.Buffer cannot fail
	_, _ = q.Write([]byte(strings.TrimRight(msg.Text, "\n") + "\n\n-- \nSent by cloudipam, " + m.cfg.URL + "\n"))
	_ = q.Close()
	return b.Bytes()
}
