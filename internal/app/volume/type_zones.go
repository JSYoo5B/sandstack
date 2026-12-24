package volume

import (
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const typeAvailabilityZonesSpec = "RESKEY:availability_zones"

// TypeAvailabilityZonesError reports a volume type limited to zones that hold no backend.
type TypeAvailabilityZonesError struct {
	Zones []string
}

func (e TypeAvailabilityZonesError) Error() string {
	quoted := make([]string, len(e.Zones))
	for i, zone := range e.Zones {
		quoted[i] = pythontext.Repr(zone)
	}
	return "Volume type is only supported in these availability zones: [" + strings.Join(quoted, ", ") + "]"
}

// typeAvailabilityZones returns the zones the type is limited to, and whether it is limited.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/volume_utils.py#L689-L698
func (s *Service) typeAvailabilityZones(typeID string) ([]string, bool) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	volumeType, _ := s.volumeTypeByIDLocked(EffectiveVolumeTypeID(typeID))
	spec, limited := volumeType.ExtraSpecs[typeAvailabilityZonesSpec]
	if !limited || !spec.Valid {
		return nil, false
	}
	var zones []string
	for _, zone := range strings.Split(spec.Value, ",") {
		if zone != "" {
			zones = append(zones, strings.TrimSpace(zone))
		}
	}
	return zones, true
}
