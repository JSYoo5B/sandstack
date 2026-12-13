package network

import (
	"cmp"
	"net/netip"
	"slices"
)

type addressRange struct {
	first netip.Addr
	last  netip.Addr
}

func lastPrefixAddress(prefix netip.Prefix) netip.Addr {
	address := prefix.Masked().Addr()
	bytes := address.AsSlice()
	for bit := prefix.Bits(); bit < len(bytes)*8; bit++ {
		bytes[bit/8] |= 0x80 >> (bit % 8)
	}
	last, _ := netip.AddrFromSlice(bytes)
	return last
}

func prefixRanges(prefixes []netip.Prefix) []addressRange {
	ranges := make([]addressRange, 0, len(prefixes))
	for _, prefix := range prefixes {
		ranges = append(ranges, addressRange{first: prefix.Masked().Addr(), last: lastPrefixAddress(prefix)})
	}
	slices.SortFunc(ranges, func(a, b addressRange) int {
		if order := a.first.Compare(b.first); order != 0 {
			return order
		}
		return a.last.Compare(b.last)
	})
	merged := []addressRange{}
	for _, current := range ranges {
		if len(merged) > 0 {
			previous := &merged[len(merged)-1]
			next := previous.last.Next()
			if previous.last.Compare(current.first) >= 0 || (next.IsValid() && next == current.first) {
				if current.last.Compare(previous.last) > 0 {
					previous.last = current.last
				}
				continue
			}
		}
		merged = append(merged, current)
	}
	return merged
}

func rangePrefixes(ranges []addressRange) []netip.Prefix {
	prefixes := []netip.Prefix{}
	for _, current := range ranges {
		start := current.first
		for {
			bits := start.BitLen()
			for candidate := 0; candidate <= start.BitLen(); candidate++ {
				prefix := netip.PrefixFrom(start, candidate)
				if prefix.Masked().Addr() == start && lastPrefixAddress(prefix).Compare(current.last) <= 0 {
					bits = candidate
					break
				}
			}
			prefix := netip.PrefixFrom(start, bits)
			prefixes = append(prefixes, prefix)
			last := lastPrefixAddress(prefix)
			if last == current.last {
				break
			}
			start = last.Next()
		}
	}
	return prefixes
}

func compactPrefixes(prefixes []netip.Prefix) []netip.Prefix {
	return rangePrefixes(prefixRanges(prefixes))
}

func subtractPrefixes(from, remove []netip.Prefix) []netip.Prefix {
	remaining := prefixRanges(from)
	for _, removed := range prefixRanges(remove) {
		var next []addressRange
		for _, current := range remaining {
			if removed.last.Compare(current.first) < 0 || removed.first.Compare(current.last) > 0 {
				next = append(next, current)
				continue
			}
			if removed.first.Compare(current.first) > 0 {
				next = append(next, addressRange{first: current.first, last: removed.first.Prev()})
			}
			if removed.last.Compare(current.last) < 0 {
				next = append(next, addressRange{first: removed.last.Next(), last: current.last})
			}
		}
		remaining = next
	}
	return rangePrefixes(remaining)
}

func prefixesOverlap(a, b []netip.Prefix) bool {
	for _, left := range a {
		for _, right := range b {
			if left.Addr().Is4() == right.Addr().Is4() && left.Overlaps(right) {
				return true
			}
		}
	}
	return false
}

func prefixesCover(outer, inner []netip.Prefix) bool {
	return len(subtractPrefixes(inner, outer)) == 0
}

func sortPrefixesByLength(prefixes []netip.Prefix) {
	slices.SortStableFunc(prefixes, func(a, b netip.Prefix) int {
		return cmp.Compare(b.Bits(), a.Bits())
	})
}
