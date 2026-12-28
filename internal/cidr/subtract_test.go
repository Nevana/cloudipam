package cidr

import (
	"fmt"
	"net/netip"
	"testing"
)

func TestSubtract(t *testing.T) {
	for _, c := range []struct {
		p    string
		used []string
		want string
	}{
		{"10.0.0.0/24", nil, "[10.0.0.0/24]"},
		{"10.0.0.0/24", []string{"10.0.0.0/16"}, "[]"},
		{"10.0.0.0/24", []string{"10.0.0.0/24"}, "[]"},
		{"10.0.0.0/24", []string{"10.0.0.64/26", "10.0.1.0/24"}, "[10.0.0.0/26 10.0.0.128/25]"},
		{"10.0.0.0/30", []string{"10.0.0.3/32"}, "[10.0.0.0/31 10.0.0.2/32]"},
		{"fd00::/62", []string{"fd00:0:0:1::/64"}, "[fd00::/64 fd00:0:0:2::/63]"},
	} {
		var used []netip.Prefix
		for _, u := range c.used {
			used = append(used, netip.MustParsePrefix(u))
		}
		if got := fmt.Sprint(Subtract(netip.MustParsePrefix(c.p), used)); got != c.want {
			t.Errorf("%s without %v = %s, want %s", c.p, c.used, got, c.want)
		}
	}
}
