package domain

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
)

func sharedNode(id, cidr string) OverlapNode {
	return OverlapNode{Level: LevelBlock, ID: id, Path: NodePath{Org: "o" + id, Block: id}, Org: "o" + id, Name: id, CIDR: netip.MustParsePrefix(cidr)}
}

func groupIDs(groups [][]OverlapNode) string {
	var out []string
	for _, g := range groups {
		var ids []string
		for _, n := range g {
			ids = append(ids, n.ID)
		}
		out = append(out, strings.Join(ids, ","))
	}
	return strings.Join(out, " ")
}

func TestGroupOverlaps(t *testing.T) {
	nodes := []OverlapNode{
		sharedNode("d", "10.1.2.0/24"), sharedNode("a", "10.0.0.0/8"), sharedNode("c", "10.1.0.0/16"),
		sharedNode("e", "172.31.0.0/16"), sharedNode("f", "172.31.0.0/16"), sharedNode("alone", "192.168.0.0/16"),
		sharedNode("v6a", "2001:db8::/32"), sharedNode("v6b", "2001:db8:1::/48"),
	}
	if got := groupIDs(GroupOverlaps(nodes)); got != "a,c,d e,f v6a,v6b" {
		t.Errorf("groups = %q", got)
	}
	accepted := []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("10.1.0.0/16")}
	if got := groupIDs(GroupOverlaps(WithoutAccepted(nodes, accepted))); got != "v6a,v6b" {
		t.Errorf("with accepted ranges = %q, want only the IPv6 group", got)
	}
	// Only part of 10.0.0.0/8 is accepted: an overlap outside that part stays.
	if got := groupIDs(GroupOverlaps(WithoutAccepted(nodes[:3], []netip.Prefix{netip.MustParsePrefix("10.1.2.0/23")}))); got != "a,c" {
		t.Errorf("with a part accepted = %q, want a,c", got)
	}

	var many []OverlapNode
	for i := range 50 {
		many = append(many, sharedNode(fmt.Sprintf("n%02d", i), "172.31.0.0/16"))
	}
	groups := GroupOverlaps(many)
	if len(groups) != 1 {
		t.Fatalf("50 orgs with one range = %d groups, want 1", len(groups))
	}
	a := CrossOrgOverlapAlert(groups[0], false)
	if s := a.Annotations["summary"]; s != "Overlap between orgs in 172.31.0.0/16: on00/n00 (172.31.0.0/16), on01/n01 (172.31.0.0/16), on02/n02 (172.31.0.0/16) and 47 more" {
		t.Errorf("summary = %q", s)
	}
	if a.Fingerprint() != CrossOrgOverlapAlert(groups[0][1:], false).Fingerprint() {
		t.Error("the alert changes its identity when an org leaves")
	}
}

func TestSilenceOverlapGroup(t *testing.T) {
	// a holds b and c, which do not overlap each other; d equals b.
	group := GroupOverlaps([]OverlapNode{sharedNode("a", "10.0.0.0/8"), sharedNode("b", "10.1.0.0/16"), sharedNode("d", "10.1.0.0/16"), sharedNode("c", "10.2.0.0/16")})[0]
	one := func(id, node, other string) SilenceRule {
		return SilenceRule{ID: id, Alertname: AlertCrossOrgOverlap, Node: node, OtherNode: other}
	}
	for _, c := range []struct {
		name     string
		rules    []SilenceRule
		silenced string // the nodes with every overlap hidden
		all      bool
	}{
		{"none", nil, "", false},
		{"another alertname", []SilenceRule{{ID: "1", Alertname: "IpamCapacityWarning", Node: "a"}}, "", false},
		{"one pair", []SilenceRule{one("1", "c", "a")}, "c", false},
		{"the widest block", []SilenceRule{one("1", "a", "")}, "a c", false}, // b and d still overlap
		{"two blocks", []SilenceRule{one("1", "a", ""), one("2", "d", "")}, "a b d c", true},
		{"every pair", []SilenceRule{one("1", "a", "b"), one("2", "d", "a"), one("3", "a", "c"), one("4", "b", "d")}, "a b d c", true},
	} {
		a := CrossOrgOverlapAlert(group, false)
		a.Silence(c.rules)
		var got []string
		for _, n := range a.Scope.Nodes {
			if n.SilencedBy != nil {
				got = append(got, n.ID)
			}
		}
		if s := strings.Join(got, " "); s != c.silenced || (a.Status != nil) != c.all {
			t.Errorf("%s: silenced %q (alert: %v), want %q (%v)", c.name, s, a.Status != nil, c.silenced, c.all)
		}
	}
	if group[0].SilencedBy != nil {
		t.Error("silencing changed the shared group")
	}
}

func TestSecondaryOverlapAlert(t *testing.T) {
	node := func(level Level, id, name, cidr string) OverlapNode {
		return OverlapNode{Level: level, ID: id, Path: NodePath{Org: "o", Block: "b"}, Org: "acme", Name: name, CIDR: netip.MustParsePrefix(cidr)}
	}
	group := []OverlapNode{
		node(LevelSecondaryRange, "p", "core/dev/a/pods", "10.4.0.0/16"),
		node(LevelSubnetwork, "n", "core/prod/web", "10.4.1.0/24"),
	}
	a := SecondaryOverlapAlert(group, false)
	if s := a.Annotations["summary"]; s != "Overlap with a secondary range in acme/core, 10.4.0.0/16: secondary range core/dev/a/pods (10.4.0.0/16) and subnetwork core/prod/web (10.4.1.0/24)" {
		t.Errorf("summary = %q", s)
	}
	if r := a.Regroup(group[1:]); strings.Contains(r.Annotations["summary"]+r.Annotations["description"], "pods") || r.Labels["cidr"] != "10.4.1.0/24" {
		t.Errorf("redacted alert = %+v", r)
	}
	for cidr, want := range map[string]bool{"10.4.0.0/16": true, "10.0.0.0/8": true, "10.5.0.0/16": false} {
		b := a
		b.Silence([]SilenceRule{{ID: "s", Alertname: AlertSecondaryOverlap, Node: "b", CIDR: netip.MustParsePrefix(cidr)}})
		if got := b.Status != nil; got != want {
			t.Errorf("silence of %s hides the alert: %v, want %v", cidr, got, want)
		}
	}
}
