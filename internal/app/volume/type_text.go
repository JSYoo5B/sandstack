package volume

import (
	"maps"
	"slices"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// volumeTypeText prints a volume type as oslo.versionedobjects prints Cinder's
// object: the fields in name order, with <?> for one that is not loaded. The
// lookup of a create leaves the projects of a private type empty.
//
// https://github.com/openstack/oslo.versionedobjects/blob/903ba23765c8024caa81766fe6965263c90bd09a/oslo_versionedobjects/base.py#L490-L509
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/objects/volume_type.py#L31-L100
func (s *Service) volumeTypeText(typeID string) string {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	volumeType, ok := s.volumeTypeByIDLocked(typeID)
	if !ok {
		return typeID
	}
	return describeVolumeType(volumeType)
}

func describeVolumeType(volumeType domain.VolumeType) string {
	description, qosSpecsID, public := "None", "None", "False"
	if volumeType.Description != nil {
		description = "'" + *volumeType.Description + "'"
	}
	if volumeType.QoSSpecsID != "" {
		qosSpecsID = volumeType.QoSSpecsID
	}
	if volumeType.Public {
		public = "True"
	}
	specs := make([]string, 0, len(volumeType.ExtraSpecs))
	for _, key := range slices.Sorted(maps.Keys(volumeType.ExtraSpecs)) {
		value := "None"
		if spec := volumeType.ExtraSpecs[key]; spec.Valid {
			value = "'" + spec.Value + "'"
		}
		specs = append(specs, key+"="+value)
	}
	return "VolumeType(" + strings.Join([]string{
		"created_at=" + objectTimeText(volumeType.CreatedAt),
		"deleted=False",
		"deleted_at=None",
		"description=" + description,
		"extra_specs={" + strings.Join(specs, ",") + "}",
		"id=" + volumeType.ID,
		"is_public=" + public,
		"name='" + volumeType.Name + "'",
		"projects=[]",
		"qos_specs=<?>",
		"qos_specs_id=" + qosSpecsID,
		"updated_at=" + objectTimeText(volumeType.UpdatedAt),
	}, ",") + ")"
}

func objectTimeText(at time.Time) string {
	if at.IsZero() {
		return "None"
	}
	return at.UTC().Format(time.RFC3339)
}
