package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"mime"
	"net"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"
	"time"
)

// server is a tiny SMTP server for one connection. It refuses recipients that
// start with "bad".
type server struct {
	ln       net.Listener
	cert     tls.Certificate
	starttls bool
	mech     string // the AUTH mechanism it offers
	lines    []string
	data     string
	done     chan struct{}
}

func start(t *testing.T, implicit, starttls bool, mech string) (*server, *x509.CertPool) {
	t.Helper()
	ts := httptest.NewUnstartedServer(nil) // only for its certificate, valid for 127.0.0.1
	ts.StartTLS()
	t.Cleanup(ts.Close)
	pool := x509.NewCertPool()
	pool.AddCert(ts.Certificate())
	s := &server{cert: ts.TLS.Certificates[0], starttls: starttls, mech: mech, done: make(chan struct{})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.ln = ln
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		defer close(s.done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		if implicit {
			conn = tls.Server(conn, s.tls())
		}
		s.serve(conn)
	}()
	return s, pool
}

func (s *server) tls() *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{s.cert}, MinVersion: tls.VersionTLS12}
}

func (s *server) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(conn)
	say := func(l string) { _, _ = io.WriteString(conn, l+"\r\n") }
	read := func() string {
		l, _ := r.ReadString('\n')
		l = strings.TrimRight(l, "\r\n")
		s.lines = append(s.lines, l)
		return l
	}
	say("220 test")
	for {
		l := read()
		switch cmd, _, _ := strings.Cut(l, " "); cmd {
		case "":
			return
		case "EHLO":
			say("250-test")
			if s.starttls {
				say("250-STARTTLS")
			}
			say("250 AUTH " + s.mech)
		case "STARTTLS":
			say("220 go")
			conn = tls.Server(conn, s.tls())
			r = bufio.NewReader(conn)
			s.starttls = false
		case "AUTH":
			if s.mech == "LOGIN" {
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Username:")))
				read()
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Password:")))
				read()
			}
			say("235 ok")
		case "RCPT":
			if strings.Contains(l, "<bad") {
				say("550 no such user")
			} else {
				say("250 ok")
			}
		case "DATA":
			say("354 go")
			for l := read(); l != "."; l = read() {
				s.data += l + "\r\n"
			}
			say("250 ok")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (s *server) mailer(t *testing.T, mode, user string, pool *x509.CertPool) *Mailer {
	t.Helper()
	host, port, _ := net.SplitHostPort(s.ln.Addr().String())
	c := Config{Host: host, Port: port, From: "ipam@example.com", TLS: mode, Username: user}
	if user != "" {
		c.Password = "s3cret"
	}
	m, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	m.tls.RootCAs = pool
	return m
}

func TestSend(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	for _, tc := range []struct{ mode, user, mech, wantLine string }{
		{NoTLS, "", "PLAIN", "MAIL FROM:<ipam@example.com>"},
		{StartTLS, "u", "PLAIN LOGIN", "AUTH PLAIN " + b64("\x00u\x00s3cret")},
		{ImplicitTLS, "u", "LOGIN", b64("s3cret")},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			s, pool := start(t, tc.mode == ImplicitTLS, tc.mode == StartTLS, tc.mech)
			refused, err := s.mailer(t, tc.mode, tc.user, pool).Send(context.Background(), Message{
				To: []string{"ops@example.com", "bad@example.com"}, Subject: "Bereich voll: Büro\r\nBcc: evil@example.com", Text: "ü\n.\nend",
			})
			if err != nil || len(refused) != 1 || refused[0] != "bad@example.com" {
				t.Fatalf("refused = %v, err = %v", refused, err)
			}
			<-s.done
			if !strings.Contains(strings.Join(s.lines, "\n"), tc.wantLine) {
				t.Errorf("no %q in %q", tc.wantLine, s.lines)
			}
			m, err := mail.ReadMessage(strings.NewReader(s.data))
			if err != nil {
				t.Fatal(err)
			}
			subject, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
			if subject != "Bereich voll: Büro Bcc: evil@example.com" || m.Header.Get("Bcc") != "" {
				t.Errorf("headers = %v", m.Header)
			}
			if body, _ := io.ReadAll(m.Body); !strings.HasPrefix(string(body), "=C3=BC\r\n..\r\nend\r\n") { // the dot is escaped on the wire
				t.Errorf("body = %q", body)
			}
		})
	}
}

func TestSendFailsClosed(t *testing.T) {
	// A server without STARTTLS never sees the password.
	s, pool := start(t, false, false, "PLAIN")
	if _, err := s.mailer(t, StartTLS, "u", pool).Send(context.Background(), Message{To: []string{"a@example.com"}}); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("no STARTTLS: %v", err)
	}
	<-s.done
	if strings.Contains(strings.Join(s.lines, "\n"), "AUTH") {
		t.Errorf("sent %q", s.lines)
	}
	// An unknown certificate is refused.
	s, _ = start(t, true, false, "PLAIN")
	if _, err := s.mailer(t, ImplicitTLS, "u", x509.NewCertPool()).Send(context.Background(), Message{To: []string{"a@example.com"}}); err == nil {
		t.Error("an untrusted certificate must fail")
	}
	s, pool = start(t, false, false, "PLAIN")
	if _, err := s.mailer(t, NoTLS, "", pool).Send(context.Background(), Message{To: []string{"bad@example.com"}}); err == nil || !strings.Contains(err.Error(), "every recipient") {
		t.Errorf("all refused: %v", err)
	}
	if _, err := (*Mailer)(nil).Send(context.Background(), Message{}); err != ErrOff { //nolint:errorlint // returned as is
		t.Errorf("off: %v", err)
	}
}

func TestNewChecksSettings(t *testing.T) {
	if m, err := New(Config{From: "x"}); m != nil || err != nil {
		t.Errorf("no host means off: %v %v", m, err)
	}
	ok := Config{Host: "smtp.example.com", From: "Net Ops <ipam@example.com>"}
	if m, err := New(ok); err != nil || m.cfg.Port != "587" || m.cfg.TLS != StartTLS || m.domain() != "example.com" {
		t.Errorf("defaults: %+v %v", m, err)
	}
	for want, change := range map[string]func(*Config){
		"IPAM_SMTP_FROM":     func(c *Config) { c.From = "" },
		"IPAM_SMTP_PORT":     func(c *Config) { c.Port = "smtp" },
		"must be starttls":   func(c *Config) { c.TLS = "ssl" },
		"set together":       func(c *Config) { c.Username = "u" },
		"password unencrypt": func(c *Config) { c.Username, c.Password, c.TLS = "u", "p", NoTLS },
	} {
		c := ok
		change(&c)
		if _, err := New(c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}
