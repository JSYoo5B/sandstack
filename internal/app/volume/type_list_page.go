package volume

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/sqllike"
)

type VolumeTypePage struct {
	Types      []domain.VolumeType
	NextMarker string
}

// VolumeTypeListOptions selects types as Cinder's type query does. Public
// true keeps public types and private types the viewer's project can access,
// false keeps only private types, and nil keeps every type the viewer sees.
type VolumeTypeListOptions struct {
	Viewer       TypeViewer
	Public       *bool
	ID           *string
	QoSSpecsID   *string
	Name         *string
	Description  *string
	ExtraSpecs   map[string]string
	MatchNothing bool
	Marker       *string
	Limit        int
	Offset       int
	SortKeys     []string
	SortDirs     []string
}

// ListVolumeTypesPage returns the matching types after the marker, newest first
// unless sort keys are given.
// A marker that is not a type ID is ignored, as Cinder pages without a marker row.
// The offset skips types after the marker.
func (s *Service) ListVolumeTypesPage(options VolumeTypeListOptions) VolumeTypePage {
	page := VolumeTypePage{Types: []domain.VolumeType{}}
	if options.Limit == 0 || options.MatchNothing {
		return page
	}
	s.typesMu.RLock()
	ordered := sortedVolumeTypes(s.volumeTypes, options.SortKeys, options.SortDirs)
	start := 0
	if options.Marker != nil {
		start = slices.IndexFunc(ordered, func(volumeType domain.VolumeType) bool {
			return volumeType.ID == *options.Marker
		}) + 1
	}
	var types []domain.VolumeType
	for _, volumeType := range ordered[start:] {
		if s.listedLocked(options, volumeType) {
			types = append(types, cloneVolumeType(volumeType))
		}
	}
	s.typesMu.RUnlock()
	remaining := types[min(options.Offset, len(types)):]
	if options.Limit > 0 && len(remaining) >= options.Limit {
		remaining = remaining[:options.Limit]
		page.NextMarker = remaining[len(remaining)-1].ID
	}
	page.Types = append(page.Types, remaining...)
	return page
}

// sortedVolumeTypes orders types that are stored newest first. Ties follow
// creation time in the first direction.
func sortedVolumeTypes(types []domain.VolumeType, keys, directions []string) []domain.VolumeType {
	ordered := slices.Clone(types)
	if len(directions) == 0 {
		return ordered
	}
	if directions[0] == "asc" {
		slices.Reverse(ordered)
	}
	age := make(map[string]int, len(types))
	for i, volumeType := range types {
		age[volumeType.ID] = len(types) - i
	}
	slices.SortStableFunc(ordered, func(a, b domain.VolumeType) int {
		for i, key := range keys {
			var order int
			switch key {
			case "name":
				order = strings.Compare(a.Name, b.Name)
			case "id":
				order = strings.Compare(a.ID, b.ID)
			case "description":
				order = compareOptionalText(a.Description, b.Description)
			case "is_public":
				order = compareFlag(a.Public, b.Public)
			case "qos_specs_id":
				order = strings.Compare(a.QoSSpecsID, b.QoSSpecsID)
			case "created_at":
				order = age[a.ID] - age[b.ID]
			case "updated_at":
				order = a.UpdatedAt.Compare(b.UpdatedAt)
			}
			if directions[i] == "desc" {
				order = -order
			}
			if order != 0 {
				return order
			}
		}
		return 0
	})
	return ordered
}

func compareOptionalText(a, b *string) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return strings.Compare(*a, *b)
}

func compareFlag(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

func (s *Service) listedLocked(options VolumeTypeListOptions, volumeType domain.VolumeType) bool {
	if !s.visibleLocked(options.Viewer, volumeType) {
		return false
	}
	if options.Public != nil {
		access := slices.Contains(s.typeAccess[volumeType.ID], options.Viewer.ProjectID)
		if volumeType.Public != *options.Public && !(*options.Public && access) {
			return false
		}
	}
	if options.ID != nil && volumeType.ID != *options.ID {
		return false
	}
	if options.QoSSpecsID != nil && (volumeType.QoSSpecsID == "" || volumeType.QoSSpecsID != *options.QoSSpecsID) {
		return false
	}
	if options.Name != nil && volumeType.Name != *options.Name {
		return false
	}
	if options.Description != nil && (volumeType.Description == nil || *volumeType.Description != *options.Description) {
		return false
	}
	for key, value := range options.ExtraSpecs {
		spec, ok := volumeType.ExtraSpecs[key]
		if !ok || !spec.Valid || !matchesExtraSpec(key, spec.Value, value) {
			return false
		}
	}
	return true
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L4478-L4497
func matchesExtraSpec(key, stored, wanted string) bool {
	if key == typeAvailabilityZonesSpec {
		return sqllike.Substring(stored, wanted)
	}
	return stored == wanted
}

// VisibleVolumeTypeName returns the name of the type with this ID or name
// among the types the project can list.
func (s *Service) VisibleVolumeTypeName(projectID string, admin bool, idOrName string) (string, bool) {
	viewer := TypeViewer{ProjectID: projectID, Admin: admin}
	for _, volumeType := range s.ListVolumeTypesPage(VolumeTypeListOptions{Viewer: viewer, Limit: -1}).Types {
		if volumeType.ID == idOrName || volumeType.Name == idOrName {
			return volumeType.Name, true
		}
	}
	return "", false
}
