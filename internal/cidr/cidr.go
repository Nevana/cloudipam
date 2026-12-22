// Package cidr holds the pure prefix arithmetic behind the IPAM rules:
// canonicalisation, containment, overlap, address counts and free-space search.
// Everything here works for IPv4 and IPv6 alike; counts use math/big because
// IPv6 sizes overflow uint64.
package cidr

import (
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"slices"
	"strings"
)

// Parse parses s as a prefix and returns its canonical (masked) form together
// with whether s was already canonical. "10.0.0.1/16" parses to 10.0.0.0/16
// with canonical=false.
func Parse(s string) (p netip.Prefix, canonical bool, err error) {
	s = strings.TrimSpace(s)
	p, err = netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, false, parseError(s)
	}
	if p.Addr().Is4In6() {
		return netip.Prefix{}, false, errors.New("IPv4-mapped IPv6 prefixes are not supported; use the IPv4 form")
	}
	m := p.Masked()
	return m, m == p, nil
}

// parseError says in plain words why s is not a prefix, instead of the
// net/netip message, which names Go functions.
func parseError(s string) error {
	addr, bits, ok := strings.Cut(s, "/")
	if !ok {
		return errors.New("add a prefix length, such as /24")
	}
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return fmt.Errorf("%q is not an IP address", addr)
	}
	return fmt.Errorf("/%s is not a prefix length for %s; use 0 to %d", bits, map[bool]string{true: "IPv4", false: "IPv6"}[a.Is4()], a.BitLen())
}

// ParseQuery accepts either an address ("10.0.4.17") or a prefix and returns
// a canonical prefix; a bare address becomes a host prefix (/32 or /128).
func ParseQuery(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "/") {
		p, _, err := Parse(s)
		return p, err
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()), nil
}

// Contains reports whether child lies entirely within parent (equal counts).
func Contains(parent, child netip.Prefix) bool {
	return parent.Addr().BitLen() == child.Addr().BitLen() &&
		parent.Bits() <= child.Bits() &&
		parent.Contains(child.Addr())
}

// Relation describes how existing relates to requested, using the API's
// vocabulary: equal, contains, contained_by or overlaps. Two CIDRs that
// overlap always nest, so "overlaps" only appears for non-overlapping input.
func Relation(existing, requested netip.Prefix) string {
	switch {
	case existing == requested:
		return "equal"
	case Contains(existing, requested):
		return "contains"
	case Contains(requested, existing):
		return "contained_by"
	default:
		return "overlaps"
	}
}

// Size returns the number of addresses in p.
func Size(p netip.Prefix) *big.Int {
	return new(big.Int).Lsh(big.NewInt(1), uint(p.Addr().BitLen()-p.Bits()))
}

// SumSizes returns the total number of addresses across ps.
func SumSizes(ps []netip.Prefix) *big.Int {
	sum := new(big.Int)
	for _, p := range ps {
		sum.Add(sum, Size(p))
	}
	return sum
}

// FreeBlocks returns up to count free, aligned prefixes of length bits inside
// parent, lowest address first. used holds the prefixes already allocated in
// parent; entries outside parent are ignored.
func FreeBlocks(parent netip.Prefix, used []netip.Prefix, bits, count int) ([]netip.Prefix, error) {
	if err := checkBits(parent, bits); err != nil {
		return nil, err
	}
	is4 := parent.Addr().Is4()
	size := new(big.Int).Lsh(big.NewInt(1), uint(parent.Addr().BitLen()-bits))
	pStart, pEnd := bounds(parent)
	ivs := intervals(parent, used)

	var out []netip.Prefix
	cur := new(big.Int).Set(pStart)
	i := 0
	for len(out) < count {
		alignUp(cur, size)
		last := new(big.Int).Add(cur, size)
		last.Sub(last, one)
		if last.Cmp(pEnd) > 0 {
			break
		}
		for i < len(ivs) && ivs[i].end.Cmp(cur) < 0 {
			i++
		}
		if i < len(ivs) && ivs[i].start.Cmp(last) <= 0 {
			cur.Add(ivs[i].end, one)
			continue
		}
		out = append(out, netip.PrefixFrom(fromInt(cur, is4), bits))
		cur.Add(last, one)
	}
	return out, nil
}

// LargestFree returns the shortest prefix length (largest block) that still
// fits, aligned, in the free space of parent. ok is false when parent is full.
func LargestFree(parent netip.Prefix, used []netip.Prefix) (bits int, ok bool) {
	bitLen := parent.Addr().BitLen()
	pStart, pEnd := bounds(parent)
	best := bitLen + 1

	gap := func(a, b *big.Int) {
		for n := parent.Bits(); n < best; n++ {
			size := new(big.Int).Lsh(big.NewInt(1), uint(bitLen-n))
			s := new(big.Int).Set(a)
			alignUp(s, size)
			e := new(big.Int).Add(s, size)
			e.Sub(e, one)
			if e.Cmp(b) <= 0 {
				best = n
				return
			}
		}
	}

	cur := new(big.Int).Set(pStart)
	for _, iv := range intervals(parent, used) {
		if iv.start.Cmp(cur) > 0 {
			gap(cur, new(big.Int).Sub(iv.start, one))
		}
		if next := new(big.Int).Add(iv.end, one); next.Cmp(cur) > 0 {
			cur = next
		}
	}
	if cur.Cmp(pEnd) <= 0 {
		gap(cur, pEnd)
	}
	if best > bitLen {
		return 0, false
	}
	return best, true
}

func checkBits(parent netip.Prefix, bits int) error {
	if bits < parent.Bits() || bits > parent.Addr().BitLen() {
		return fmt.Errorf("prefix length must be between %d and %d for parent %s",
			parent.Bits(), parent.Addr().BitLen(), parent)
	}
	return nil
}

var one = big.NewInt(1)

type interval struct{ start, end *big.Int }

// intervals returns the address ranges of used that fall inside parent, sorted
// by start address.
func intervals(parent netip.Prefix, used []netip.Prefix) []interval {
	out := make([]interval, 0, len(used))
	for _, u := range used {
		if !Contains(parent, u) {
			continue
		}
		s, e := bounds(u)
		out = append(out, interval{s, e})
	}
	slices.SortFunc(out, func(a, b interval) int { return a.start.Cmp(b.start) })
	return out
}

func bounds(p netip.Prefix) (start, end *big.Int) {
	start = toInt(p.Masked().Addr())
	end = new(big.Int).Add(start, Size(p))
	end.Sub(end, one)
	return start, end
}

// alignUp rounds x up, in place, to the next multiple of size (a power of two).
func alignUp(x, size *big.Int) {
	mask := new(big.Int).Sub(size, one)
	x.Add(x, mask)
	x.AndNot(x, mask)
}

func toInt(a netip.Addr) *big.Int {
	return new(big.Int).SetBytes(a.AsSlice())
}

func fromInt(i *big.Int, is4 bool) netip.Addr {
	n := 16
	if is4 {
		n = 4
	}
	buf := make([]byte, n)
	i.FillBytes(buf)
	a, _ := netip.AddrFromSlice(buf)
	return a
}
