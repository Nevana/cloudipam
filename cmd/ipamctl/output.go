package main

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"

	"gopkg.in/yaml.v3"
)

// writeYAML converts a JSON body to YAML.
func writeYAML(w io.Writer, body []byte) error {
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return err
	}
	return yaml.NewEncoder(w).Encode(v)
}

// fields prints the scalar fields of a JSON object as `name: value` lines.
func (c *cli) fields(body []byte) {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		_, _ = fmt.Fprintln(c.stdout, string(body))
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch v := m[k].(type) {
		case map[string]any, []any:
			b, _ := json.Marshal(v)
			_, _ = fmt.Fprintf(c.stdout, "%s: %s\n", k, b)
		default:
			_, _ = fmt.Fprintf(c.stdout, "%s: %v\n", k, v)
		}
	}
}
