package main

import (
	"strings"
	"testing"
)

func TestLoadConfigMaxConns(t *testing.T) {
	for _, tc := range []struct {
		value string
		ok    bool
	}{
		{"1", true},
		{"2147483647", true},
		{"0", false},
		{"-1", false},
		{"2147483648", false},
		{"many", false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv("IPAM_DB_MAX_CONNS", tc.value)
			_, err := loadConfig()
			if tc.ok {
				if err != nil {
					t.Fatalf("loadConfig() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "IPAM_DB_MAX_CONNS") {
				t.Fatalf("loadConfig() error = %v, want IPAM_DB_MAX_CONNS error", err)
			}
		})
	}
}
