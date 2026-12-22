package domain

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// readDocs returns the text of every Markdown file under docs/.
func readDocs(t *testing.T, root string) string {
	t.Helper()
	var sb strings.Builder
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".md") {
			b, rerr := os.ReadFile(p) //nolint:gosec // p comes from walking the repo's own docs/ tree
			sb.Write(b)
			err = rerr
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return sb.String()
}

// Every environment variable the binaries read must appear in the docs.
func TestDocsListEveryEnvVar(t *testing.T) {
	root := filepath.Join("..", "..")
	docs := readDocs(t, root)
	re := regexp.MustCompile(`"(IPAM_[A-Z0-9_]+)"`)
	for _, dir := range []string{"cmd", "internal"} {
		_ = filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			// Test files and the test database helper read test-only variables.
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.Contains(p, "testdb") {
				return nil
			}
			b, _ := os.ReadFile(p) //nolint:gosec // p comes from walking the repo's own source tree
			for _, m := range re.FindAllStringSubmatch(string(b), -1) {
				if !strings.Contains(docs, m[1]) {
					t.Errorf("%s is read in %s but not documented under docs/", m[1], p)
				}
			}
			return nil
		})
	}
}

// Every permission must appear on the permissions page.
func TestDocsListEveryPermission(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "permissions-and-roles.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range AllPermissions() {
		if !strings.Contains(string(b), "`"+string(p)+"`") {
			t.Errorf("permission %s is missing from docs/reference/permissions-and-roles.md", p)
		}
	}
}
