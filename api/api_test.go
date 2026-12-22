package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestJSON(t *testing.T) {
	out, err := JSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OpenAPI    string                     `json:"openapi"`
		Paths      map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(doc.OpenAPI, "3.") || doc.Paths["/v1/orgs"] == nil || doc.Components.Schemas["Org"] == nil {
		t.Fatalf("unexpected document: openapi=%q, %d paths, %d schemas", doc.OpenAPI, len(doc.Paths), len(doc.Components.Schemas))
	}
	// Keys keep the YAML order.
	if i, j := strings.Index(string(out), `"/v1/orgs"`), strings.Index(string(out), `"/v1/tree"`); i < 0 || j < i {
		t.Fatal("paths are not in file order")
	}
}
