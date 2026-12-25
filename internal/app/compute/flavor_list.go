package compute

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var ErrFlavorMarkerNotFound = errors.New("compute flavor list marker not found")

// FlavorPage orders a flavor list by one column, then by internal ID, and
// starts it after the marker. A negative limit returns every flavor.
type FlavorPage struct {
	SortKey    string
	Descending bool
	Marker     *string
	Limit      int
}

func (s *Service) ListFlavors(access FlavorAccess, filter FlavorFilter) []domain.Flavor {
	flavors, _ := s.ListFlavorPage(access, filter, FlavorPage{Limit: -1})
	return flavors
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/flavor.py#L277-L289
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/flavor.py#L600-L653
func (s *Service) ListFlavorPage(
	access FlavorAccess, filter FlavorFilter, page FlavorPage,
) ([]domain.Flavor, error) {
	s.flavors.mu.RLock()
	defer s.flavors.mu.RUnlock()

	order := func(a, b *flavorRecord) int {
		result := cmp.Or(compareFlavorColumn(page.SortKey, a, b), cmp.Compare(a.internalID, b.internalID))
		if page.Descending {
			return -result
		}
		return result
	}
	var anchor *flavorRecord
	if page.Marker != nil {
		anchor = s.flavors.find(*page.Marker)
		if anchor == nil || !access.sees(anchor) {
			return nil, ErrFlavorMarkerNotFound
		}
	}

	flavors := []domain.Flavor{}
	for _, record := range slices.SortedFunc(slices.Values(s.flavors.records), order) {
		if page.Limit >= 0 && len(flavors) == page.Limit {
			break
		}
		if (anchor == nil || order(record, anchor) > 0) && filter.matches(access, record) {
			flavors = append(flavors, cloneFlavor(record.flavor))
		}
	}
	return flavors, nil
}

func (f FlavorFilter) matches(access FlavorAccess, record *flavorRecord) bool {
	flavor := record.flavor
	if !access.sees(record) || flavor.RAMMiB < f.MinRAM || flavor.DiskGiB < f.MinDisk ||
		(f.EnabledOnly && flavor.Disabled) ||
		(f.Name != nil && !f.Name.MatchString(flavor.Name)) {
		return false
	}
	if f.Public == nil {
		return true
	}
	if *f.Public {
		return flavor.Public || (access.ProjectID != "" && slices.Contains(record.projects, access.ProjectID))
	}
	return !flavor.Public
}

// compareFlavorColumn orders by flavor ID when no column is named. The internal
// ID follows creation, and columns no flavor sets compare as equal.
func compareFlavorColumn(column string, a, b *flavorRecord) int {
	x, y := a.flavor, b.flavor
	switch column {
	case "", "flavorid":
		return strings.Compare(x.ID, y.ID)
	case "name":
		return strings.Compare(x.Name, y.Name)
	case "description":
		switch {
		case x.Description == nil || y.Description == nil:
			return compareBool(x.Description != nil, y.Description != nil)
		}
		return strings.Compare(*x.Description, *y.Description)
	case "memory_mb":
		return cmp.Compare(x.RAMMiB, y.RAMMiB)
	case "root_gb":
		return cmp.Compare(x.DiskGiB, y.DiskGiB)
	case "ephemeral_gb":
		return cmp.Compare(x.EphemeralGiB, y.EphemeralGiB)
	case "swap":
		return cmp.Compare(x.SwapMiB, y.SwapMiB)
	case "vcpus":
		return cmp.Compare(x.VCPUs, y.VCPUs)
	case "rxtx_factor":
		return cmp.Compare(x.RxTxFactor, y.RxTxFactor)
	case "disabled":
		return compareBool(x.Disabled, y.Disabled)
	case "is_public":
		return compareBool(x.Public, y.Public)
	case "created_at":
		return cmp.Compare(a.internalID, b.internalID)
	case "updated_at":
		return a.updatedAt.Compare(b.updatedAt)
	}
	return 0
}
