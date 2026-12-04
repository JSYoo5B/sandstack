package volume

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

type VolumeTypePage struct {
	Types      []domain.VolumeType
	NextMarker string
}

// ListVolumeTypesPage returns the fixture types after the marker in fixture order.
// A marker that is not a type ID is ignored, as Cinder pages without a marker row.
// The offset skips types after the marker.
func (s *Service) ListVolumeTypesPage(marker *string, limit, offset int) VolumeTypePage {
	page := VolumeTypePage{Types: []domain.VolumeType{}}
	start := 0
	if marker != nil {
		index := slices.IndexFunc(fixtureVolumeTypes, func(volumeType domain.VolumeType) bool {
			return volumeType.ID == *marker
		})
		start = index + 1
	}
	if limit == 0 {
		return page
	}
	remaining := fixtureVolumeTypes[min(start+offset, len(fixtureVolumeTypes)):]
	if limit > 0 && len(remaining) >= limit {
		remaining = remaining[:limit]
		page.NextMarker = remaining[len(remaining)-1].ID
	}
	page.Types = append(page.Types, remaining...)
	return page
}
