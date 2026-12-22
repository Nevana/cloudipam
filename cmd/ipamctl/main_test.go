package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func exec(t *testing.T, stdin string, args ...string) (string, string, error) {
	t.Helper()
	var out, errb bytes.Buffer
	err := run(args, strings.NewReader(stdin), &out, &errb)
	return out.String(), errb.String(), err
}

// server answers like cloud-ipam for the few endpoints the tests use.
func server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	auth := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer ipam_t_secret" {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"UNAUTHENTICATED","detail":"token is invalid"}`))
			return false
		}
		return true
	}
	mux.HandleFunc("GET /v1/auth/me", func(w http.ResponseWriter, r *http.Request) {
		if auth(w, r) {
			_, _ = w.Write([]byte(`{"user":{"email":"ann@example.com"}}`))
		}
	})
	mux.HandleFunc("GET /v1/orgs", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		if r.URL.Query().Get("cursor") == "" {
			_, _ = w.Write([]byte(`{"items":[{"id":"1","name":"a.org"}],"next_cursor":"c1"}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[{"id":"2","name":"b.org"}],"next_cursor":null}`))
	})
	mux.HandleFunc("POST /v1/stages/{id}/subnetworks", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in["prefix_length"] != float64(24) || in["subnet_type"] != "internal" || in["labels"].(map[string]any)["team"] != "pay" {
			t.Errorf("unexpected body %v", in)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"n1","name":"app","cidr":"10.0.0.0/24"}`))
	})
	mux.HandleFunc("DELETE /v1/orgs/{id}", func(w http.ResponseWriter, r *http.Request) {
		if auth(w, r) {
			if r.Header.Get("If-Match") != `"3"` || r.URL.Query().Get("recursive") != "true" {
				t.Errorf("delete sent If-Match %q, query %q", r.Header.Get("If-Match"), r.URL.RawQuery)
			}
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("POST /v1/import", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		if r.URL.Query().Get("dry_run") != "true" || r.URL.Query().Get("filename") != "estate.yaml" {
			t.Errorf("import query %q", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"applied":false,"dry_run":true,"summary":{"create":1},"items":[{"kind":"org","path":"a.org","action":"create"}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestLoginStoresTheTokenPrivately(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "sub", "config.yaml")
	t.Setenv("IPAMCTL_CONFIG", cfg)
	t.Setenv("IPAM_URL", "")
	t.Setenv("IPAM_TOKEN", "")
	srv := server(t)
	out, errOut, err := exec(t, "ipam_t_secret\n", "login", "--url", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out+errOut, "ipam_t_secret") {
		t.Errorf("the token was printed: %q", out)
	}
	if !strings.Contains(out, "ann@example.com") {
		t.Errorf("login did not name the user: %q", out)
	}
	fi, err := os.Stat(cfg)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("config mode: %v %v", fi, err)
	}
	// Later commands use the stored URL and token.
	list, _, err := exec(t, "", "list", "org", "-o", "json")
	if err != nil || !strings.Contains(list, "b.org") || !strings.Contains(list, "a.org") {
		t.Fatalf("list across pages: %q %v", list, err)
	}
	if _, _, err := exec(t, "wrong\n", "login", "--url", srv.URL); err == nil {
		t.Error("a bad token logged in")
	}
}

func TestFlagsMayFollowArguments(t *testing.T) {
	t.Setenv("IPAMCTL_CONFIG", filepath.Join(t.TempDir(), "none.yaml"))
	srv := server(t)
	out, _, err := exec(t, "", "list", "org", "--url", srv.URL, "--token", "ipam_t_secret")
	if err != nil || !strings.Contains(out, "a.org") || !strings.Contains(out, "b.org") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestAllocateSubnetwork(t *testing.T) {
	t.Setenv("IPAMCTL_CONFIG", filepath.Join(t.TempDir(), "none.yaml"))
	t.Setenv("IPAM_URL", server(t).URL)
	t.Setenv("IPAM_TOKEN", "ipam_t_secret")
	out, _, err := exec(t, "", "allocate", "subnetwork", "--stage", "s1", "--prefix", "24", "--name", "app", "--type", "internal", "--label", "team=pay")
	if err != nil || !strings.Contains(out, "10.0.0.0/24") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestDeleteAsksFirstAndSendsIfMatch(t *testing.T) {
	t.Setenv("IPAMCTL_CONFIG", filepath.Join(t.TempDir(), "none.yaml"))
	t.Setenv("IPAM_URL", server(t).URL)
	t.Setenv("IPAM_TOKEN", "ipam_t_secret")
	if _, _, err := exec(t, "n\n", "delete", "org", "1"); err == nil {
		t.Error("deleted without confirmation")
	}
	if out, _, err := exec(t, "y\n", "delete", "org", "1", "--revision", "3", "--recursive"); err != nil || !strings.Contains(out, "Deleted") {
		t.Errorf("%q %v", out, err)
	}
}

func TestImportDryRunPrintsThePlan(t *testing.T) {
	t.Setenv("IPAMCTL_CONFIG", filepath.Join(t.TempDir(), "none.yaml"))
	t.Setenv("IPAM_URL", server(t).URL)
	t.Setenv("IPAM_TOKEN", "ipam_t_secret")
	file := filepath.Join(t.TempDir(), "estate.yaml")
	if err := os.WriteFile(file, []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, err := exec(t, "", "import", "--dry-run", "-f", file)
	if err != nil || !strings.Contains(out, "create") || !strings.Contains(out, "a.org") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestAPIErrorsAndUsageErrors(t *testing.T) {
	t.Setenv("IPAMCTL_CONFIG", filepath.Join(t.TempDir(), "none.yaml"))
	t.Setenv("IPAM_URL", server(t).URL)
	t.Setenv("IPAM_TOKEN", "wrong")
	_, _, err := exec(t, "", "list", "org")
	var ae *apiError
	if !errors.As(err, &ae) || ae.Status != 401 || !strings.Contains(err.Error(), "token is invalid") {
		t.Errorf("API error: %v", err)
	}
	for _, args := range [][]string{
		{}, {"nope"}, {"get", "org"}, {"get", "planet", "1"}, {"allocate", "subnetwork"}, {"next-available", "--prefix", "24"},
		{"list", "block"}, {"import"}, {"lookup"}, {"list", "org", "-o", "xml"},
	} {
		if _, _, err := exec(t, "", args...); !errors.As(err, new(usageError)) {
			t.Errorf("%v: %v, want a usage error", args, err)
		}
	}
	t.Setenv("IPAM_URL", "")
	if _, _, err := exec(t, "", "list", "org"); !errors.As(err, new(usageError)) {
		t.Errorf("no URL: %v", err)
	}
}
