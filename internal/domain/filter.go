package domain

import (
	"encoding/json"
	"fmt"
	"strings"
)

// LabelSelector is a Kubernetes-style equality selector: all terms must match.
type LabelSelector struct {
	Equals map[string]string // key=value
	Exists []string          // key
	Not    []string          // key!=value, as JSON objects: also matches nodes without the key
}

// ListFilter narrows a list before its page limit and cursor apply.
type ListFilter struct {
	Labels    LabelSelector
	Region    string // subnetworks
	StageType string // stages
	Family    int    // 4 or 6, 0 for both
}

const maxSelectorTerms = 16

// ParseLabelSelector reads `team=payments,env!=dev,owner`. An empty string is
// no selector.
func ParseLabelSelector(s string) (LabelSelector, error) {
	var sel LabelSelector
	if strings.TrimSpace(s) == "" {
		return sel, nil
	}
	terms := strings.Split(s, ",")
	if len(terms) > maxSelectorTerms {
		return sel, fmt.Errorf("a label selector has at most %d terms", maxSelectorTerms)
	}
	for _, t := range terms {
		t = strings.TrimSpace(t)
		var key, val, op string
		switch {
		case strings.Contains(t, "!="):
			key, val, _ = strings.Cut(t, "!=")
			op = "!="
		case strings.Contains(t, "=="):
			key, val, _ = strings.Cut(t, "==")
			op = "="
		case strings.Contains(t, "="):
			key, val, _ = strings.Cut(t, "=")
			op = "="
		default:
			key, op = t, "exists"
		}
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		if key == "" || len(key) > 63 || len(val) > 256 || strings.ContainsAny(key, " !") {
			return sel, fmt.Errorf("invalid label selector term %q: use key, key=value or key!=value", t)
		}
		switch op {
		case "exists":
			sel.Exists = append(sel.Exists, key)
		case "=":
			if old, ok := sel.Equals[key]; ok && old != val {
				return sel, fmt.Errorf("label %q is required to be both %q and %q", key, old, val)
			}
			if sel.Equals == nil {
				sel.Equals = map[string]string{}
			}
			sel.Equals[key] = val
		default:
			b, _ := json.Marshal(map[string]string{key: val})
			sel.Not = append(sel.Not, string(b))
		}
	}
	return sel, nil
}

// EqualsJSON is the `@>` operand for the equality terms.
func (s LabelSelector) EqualsJSON() string {
	if len(s.Equals) == 0 {
		return "{}"
	}
	b, _ := json.Marshal(s.Equals)
	return string(b)
}

// Matches reports whether labels satisfy every term.
func (s LabelSelector) Matches(labels map[string]string) bool {
	for k, v := range s.Equals {
		if got, ok := labels[k]; !ok || got != v {
			return false
		}
	}
	for _, k := range s.Exists {
		if _, ok := labels[k]; !ok {
			return false
		}
	}
	for _, j := range s.Not {
		var term map[string]string
		_ = json.Unmarshal([]byte(j), &term) // built by ParseLabelSelector
		for k, v := range term {
			if got, ok := labels[k]; ok && got == v {
				return false
			}
		}
	}
	return true
}

// Empty reports whether no filter is set.
func (f ListFilter) Empty() bool {
	l := f.Labels
	return len(l.Equals) == 0 && len(l.Exists) == 0 && len(l.Not) == 0 && f.Region == "" && f.StageType == "" && f.Family == 0
}
