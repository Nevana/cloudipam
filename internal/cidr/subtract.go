package cidr

import "net/netip"

// Subtract returns the parts of p that none of used covers, lowest address
// first.
func Subtract(p netip.Prefix, used []netip.Prefix) []netip.Prefix {
	var inside []netip.Prefix
	for _, u := range used {
		if Contains(u, p) {
			return nil
		}
		if u.Overlaps(p) {
			inside = append(inside, u)
		}
	}
	if len(inside) == 0 {
		return []netip.Prefix{p}
	}
	lo, hi := halves(p)
	return append(Subtract(lo, inside), Subtract(hi, inside)...)
}

func halves(p netip.Prefix) (lo, hi netip.Prefix) {
	bits := p.Bits() + 1
	b := p.Masked().Addr().AsSlice()
	lo = p.Masked()
	b[p.Bits()/8] |= 0x80 >> (p.Bits() % 8)
	addr, _ := netip.AddrFromSlice(b)
	return netip.PrefixFrom(lo.Addr(), bits), netip.PrefixFrom(addr, bits)
}

// Clip returns the part of p inside parent: p itself, parent when p is wider,
// or the zero Prefix when they do not overlap.
func Clip(p, parent netip.Prefix) netip.Prefix {
	switch {
	case !p.Overlaps(parent):
		return netip.Prefix{}
	case p.Bits() < parent.Bits():
		return parent
	}
	return p
}
