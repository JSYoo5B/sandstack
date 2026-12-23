package volume

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	minVolumeSizeSpec = "provisioning:min_vol_size"
	maxVolumeSizeSpec = "provisioning:max_vol_size"
)

// TypeSizeError reports a size outside the limits of the volume type.
type TypeSizeError struct {
	Size     int
	Limit    string
	TypeName string
	Maximum  bool
}

func (e TypeSizeError) Error() string {
	bound := "less than the minimum required size of"
	if e.Maximum {
		bound = "greater than the maximum allowable size of"
	}
	return fmt.Sprintf("Invalid input received: Specified volume size of '%d' is %s '%s' for volume type '%s'.",
		e.Size, bound, e.Limit, e.TypeName)
}

func (s *Service) checkTypeSizeLocked(typeID string, size int) error {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	volumeType, ok := s.volumeTypeByIDLocked(EffectiveVolumeTypeID(typeID))
	if !ok {
		return nil
	}
	for _, key := range []string{minVolumeSizeSpec, maxVolumeSizeSpec} {
		value := volumeType.ExtraSpecs[key]
		if !value.Valid || value.Value == "" {
			continue
		}
		limit, err := strconv.Atoi(strings.TrimSpace(value.Value))
		if err != nil {
			return fmt.Errorf("volume type extra spec %s: %w", key, err)
		}
		maximum := key == maxVolumeSizeSpec
		if maximum && size > limit || !maximum && size < limit {
			return TypeSizeError{Size: size, Limit: value.Value, TypeName: volumeType.Name, Maximum: maximum}
		}
	}
	return nil
}
