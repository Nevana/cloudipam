package domain

import "testing"

func TestLabelSelectorMatches(t *testing.T) {
	labels := map[string]string{"team": "payments", "env": "prod"}
	for sel, want := range map[string]bool{
		"": true, "team=payments": true, "team=payments,env=prod": true, "team=other": false,
		"owner": false, "team": true, "env!=dev": true, "env!=prod": false, "owner!=x": true,
	} {
		s, err := ParseLabelSelector(sel)
		if err != nil {
			t.Fatal(sel, err)
		}
		if got := s.Matches(labels); got != want {
			t.Errorf("%q: got %v, want %v", sel, got, want)
		}
	}
}
