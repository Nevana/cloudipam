package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// config is what `ipamctl login` stores.
type config struct {
	URL   string `yaml:"url"`
	Token string `yaml:"token"`
}

func configPath() (string, error) {
	if p := os.Getenv("IPAMCTL_CONFIG"); p != "" {
		return p, nil
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "ipamctl", "config.yaml"), nil
}

func loadConfig() config {
	var c config
	if p, err := configPath(); err == nil {
		if b, err := os.ReadFile(p); err == nil { //nolint:gosec // the config path is the user's own
			_ = yaml.Unmarshal(b, &c)
		}
	}
	return c
}

// saveConfig writes the file with mode 0600: it holds the token.
func saveConfig(c config) (string, error) {
	p, err := configPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	b, _ := yaml.Marshal(c)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return "", err
	}
	return p, os.Chmod(p, 0o600) // WriteFile keeps the mode of an existing file
}

// apiError is a problem+json answer.
type apiError struct {
	Status int
	Code   string
	Detail string
}

func (e *apiError) Error() string {
	s := e.Detail
	if s == "" {
		s = http.StatusText(e.Status)
	}
	if e.Code != "" {
		return fmt.Sprintf("%s (%s, HTTP %d)", s, e.Code, e.Status)
	}
	return fmt.Sprintf("%s (HTTP %d)", s, e.Status)
}

// client is a thin JSON client; the token never leaves the Authorization header.
type client struct {
	base, token string
	http        *http.Client
}

func newClient(o opts) (*client, error) {
	cfg := loadConfig()
	pick := func(flagV, env, file string) string {
		switch {
		case flagV != "":
			return flagV
		case os.Getenv(env) != "":
			return os.Getenv(env)
		}
		return file
	}
	base := strings.TrimRight(pick(o.url, "IPAM_URL", cfg.URL), "/")
	token := pick(o.token, "IPAM_TOKEN", cfg.Token)
	if base == "" {
		return nil, usageError("no server URL: use --url, IPAM_URL or `ipamctl login`")
	}
	if token == "" {
		return nil, usageError("no API token: use --token, IPAM_TOKEN or `ipamctl login`")
	}
	return &client{base: base, token: token, http: &http.Client{Timeout: 2 * time.Minute}}, nil
}

// do sends a request and returns the body of a 2xx answer.
func (c *client) do(method, path string, q url.Values, body []byte, contentType string, header map[string]string) ([]byte, http.Header, error) {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequest(method, u, bytes.NewReader(body)) //nolint:gosec // the server URL is the user's own
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req) //nolint:gosec // the server URL is the user's own
	if err != nil {
		return nil, nil, errors.New(strings.ReplaceAll(err.Error(), c.token, "***"))
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode/100 != 2 {
		e := &apiError{Status: resp.StatusCode}
		var p struct{ Code, Detail string }
		if json.Unmarshal(data, &p) == nil {
			e.Code, e.Detail = p.Code, p.Detail
		}
		return data, resp.Header, e
	}
	return data, resp.Header, nil
}

func (c *client) getJSON(path string, q url.Values) ([]byte, error) {
	b, _, err := c.do(http.MethodGet, path, q, nil, "", nil)
	return b, err
}

func (c *client) postJSON(path string, v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	data, _, err := c.do(http.MethodPost, path, nil, b, "application/json", nil)
	return data, err
}
