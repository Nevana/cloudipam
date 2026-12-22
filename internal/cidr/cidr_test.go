package cidr

import (
	"net/netip"
	"slices"
	"testing"
)

func prefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

func TestParse(t *testing.T) {
	tests := []struct {
		in        string
		want      string
		canonical bool
		wantErr   bool
	}{
		{in: "10.0.0.0/16", want: "10.0.0.0/16", canonical: true},
		{in: " 10.0.0.1/16 ", want: "10.0.0.0/16", canonical: false},
		{in: "fd00:10::1/48", want: "fd00:10::/48", canonical: false},
		{in: "10.0.0.0", wantErr: true},
		{in: "10.0.0.0/33", wantErr: true},
		{in: "::ffff:10.0.0.0/104", wantErr: true},
	}
	for _, tt := range tests {
		got, canonical, err := Parse(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("Parse(%q): want error, got %s", tt.in, got)
			}
			continue
		}
		if err != nil || got.String() != tt.want || canonical != tt.canonical {
			t.Errorf("Parse(%q) = %s, %v, %v; want %s, %v", tt.in, got, canonical, err, tt.want, tt.canonical)
		}
	}
}

func TestParseQuery(t *testing.T) {
	for in, want := range map[string]string{
		"10.0.4.17":   "10.0.4.17/32",
		"fd00::1":     "fd00::1/128",
		"10.0.4.9/24": "10.0.4.0/24",
	} {
		got, err := ParseQuery(in)
		if err != nil || got.String() != want {
			t.Errorf("ParseQuery(%q) = %s, %v; want %s", in, got, err, want)
		}
	}
}

func TestContainsAndRelation(t *testing.T) {
	p := netip.MustParsePrefix
	if !Contains(p("10.0.0.0/16"), p("10.0.0.0/16")) {
		t.Error("prefix must contain itself")
	}
	if !Contains(p("10.0.0.0/16"), p("10.0.255.0/24")) {
		t.Error("10.0.0.0/16 must contain 10.0.255.0/24")
	}
	if Contains(p("10.0.0.0/24"), p("10.0.0.0/16")) {
		t.Error("child larger than parent must not be contained")
	}
	if Contains(p("0.0.0.0/0"), p("::/0")) {
		t.Error("families must not mix")
	}
	if r := Relation(p("10.0.5.0/24"), p("10.0.4.0/23")); r != "contained_by" {
		t.Errorf("Relation = %s, want contained_by", r)
	}
	if r := Relation(p("10.0.0.0/8"), p("10.0.4.0/23")); r != "contains" {
		t.Errorf("Relation = %s, want contains", r)
	}
}

func TestSize(t *testing.T) {
	if got := Size(netip.MustParsePrefix("10.0.0.0/16")).String(); got != "65536" {
		t.Errorf("Size(/16) = %s", got)
	}
	if got := Size(netip.MustParsePrefix("::/0")).String(); got != "340282366920938463463374607431768211456" {
		t.Errorf("Size(::/0) = %s", got)
	}
}

func TestFreeBlocks(t *testing.T) {
	tests := []struct {
		name   string
		parent string
		used   []string
		bits   int
		count  int
		want   []string
	}{
		{"empty parent", "10.0.0.0/16", nil, 18, 2, []string{"10.0.0.0/18", "10.0.64.0/18"}},
		{"skips used", "10.0.0.0/16", []string{"10.0.0.0/18"}, 18, 1, []string{"10.0.64.0/18"}},
		{"aligns past small allocation", "10.0.0.0/16", []string{"10.0.0.0/24"}, 20, 1, []string{"10.0.16.0/20"}},
		{"fills hole before allocation", "10.0.0.0/16", []string{"10.0.64.0/18"}, 18, 3, []string{"10.0.0.0/18", "10.0.128.0/18", "10.0.192.0/18"}},
		{"full", "10.0.0.0/24", []string{"10.0.0.0/25", "10.0.0.128/25"}, 26, 1, nil},
		{"ignores foreign prefixes", "10.0.0.0/24", []string{"192.168.0.0/16"}, 24, 1, []string{"10.0.0.0/24"}},
		{"ipv6", "fd00::/48", []string{"fd00::/64"}, 64, 2, []string{"fd00:0:0:1::/64", "fd00:0:0:2::/64"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FreeBlocks(netip.MustParsePrefix(tt.parent), prefixes(tt.used...), tt.bits, tt.count)
			if err != nil {
				t.Fatal(err)
			}
			var gotS []string
			for _, p := range got {
				gotS = append(gotS, p.String())
			}
			if !slices.Equal(gotS, tt.want) {
				t.Errorf("got %v, want %v", gotS, tt.want)
			}
		})
	}
	if _, err := FreeBlocks(netip.MustParsePrefix("10.0.0.0/16"), nil, 8, 1); err == nil {
		t.Error("prefix length shorter than parent must fail")
	}
}

func TestLargestFree(t *testing.T) {
	tests := []struct {
		parent string
		used   []string
		bits   int
		ok     bool
	}{
		{"10.0.0.0/16", nil, 16, true},
		{"10.0.0.0/16", []string{"10.0.0.0/18"}, 17, true},
		{"10.0.0.0/16", []string{"10.0.0.0/24"}, 17, true},
		{"10.0.0.0/16", []string{"10.0.128.0/24"}, 17, true},
		{"10.0.0.0/24", []string{"10.0.0.0/25", "10.0.0.128/26"}, 26, true},
		{"10.0.0.0/24", []string{"10.0.0.0/24"}, 0, false},
	}
	for _, tt := range tests {
		bits, ok := LargestFree(netip.MustParsePrefix(tt.parent), prefixes(tt.used...))
		if bits != tt.bits || ok != tt.ok {
			t.Errorf("LargestFree(%s, %v) = %d, %v; want %d, %v", tt.parent, tt.used, bits, ok, tt.bits, tt.ok)
		}
	}
}

func TestParseErrorsArePlain(t *testing.T) {
	for in, want := range map[string]string{
		"10.0.96.0":    "add a prefix length, such as /24",
		"10.0.96.0/33": "/33 is not a prefix length for IPv4; use 0 to 32",
		"fd00::/129":   "/129 is not a prefix length for IPv6; use 0 to 128",
		"10.0.x.0/24":  `"10.0.x.0" is not an IP address`,
	} {
		if _, _, err := Parse(in); err == nil || err.Error() != want {
			t.Errorf("Parse(%q) error = %v, want %q", in, err, want)
		}
	}
}
