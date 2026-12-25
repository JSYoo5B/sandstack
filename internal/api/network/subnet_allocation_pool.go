package network

import (
	"encoding/json"
	"errors"
	"net/netip"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var errInvalidSubnetPoolRequest = errors.New("expected an array of allocation pools with start and end IP addresses")

// Neutron reads an empty string or object as an empty list.
func isEmptyTextOrObject(value json.RawMessage) bool {
	text := pythonRepr(value)
	return text == "''" || text == "{}"
}

func parseSubnetAllocationPools(value json.RawMessage) ([]domain.AllocationPool, error) {
	if isEmptyTextOrObject(value) {
		return []domain.AllocationPool{}, nil
	}
	var entries []json.RawMessage
	if json.Unmarshal(value, &entries) != nil {
		return nil, errInvalidSubnetPoolRequest
	}
	pools := make([]domain.AllocationPool, 0, len(entries))
	for _, entry := range entries {
		fields, err := readObject(entry)
		var start, end string
		if err != nil || len(fields) != 2 || !decodeCreateField(fields["start"], &start) ||
			!decodeCreateField(fields["end"], &end) {
			return nil, errInvalidSubnetPoolRequest
		}
		first, firstErr := netip.ParseAddr(start)
		last, lastErr := netip.ParseAddr(end)
		if firstErr != nil || lastErr != nil || first.Zone() != "" || last.Zone() != "" {
			return nil, errInvalidSubnetPoolRequest
		}
		pools = append(pools, domain.AllocationPool{Start: first, End: last})
	}
	return pools, nil
}
