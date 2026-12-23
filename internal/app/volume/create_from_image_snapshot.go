package volume

import (
	"encoding/json"
	"fmt"
)

type ImageSnapshotNotFoundError struct {
	SnapshotID string
}

func (e ImageSnapshotNotFoundError) Error() string {
	return fmt.Sprintf("Nova specific image is found, but boot volume snapshot id:%s not found.", e.SnapshotID)
}

func (s *Service) imageBootSnapshot(projectID string, admin bool, imageID string) (string, bool, error) {
	if s.images == nil {
		return "", false, nil
	}
	image, err := s.sourceImage(projectID, admin, imageID)
	if err != nil || image.ID != imageID {
		return "", false, nil
	}
	encoded, ok := image.Properties["block_device_mapping"]
	if !ok {
		return "", false, nil
	}
	var mappings []map[string]any
	if err := json.Unmarshal([]byte(encoded), &mappings); err != nil {
		return "", false, ErrVolumeSourceImageUnavailable
	}
	for _, mapping := range mappings {
		if mapping["source_type"] != "snapshot" || !bootIndexZero(mapping["boot_index"]) {
			continue
		}
		snapshotID, named := mapping["snapshot_id"].(string)
		s.mu.RLock()
		_, found := s.readableSnapshot(projectID, admin, snapshotID)
		s.mu.RUnlock()
		if !named {
			snapshotID = "None"
		}
		if !found || !named {
			return "", false, ImageSnapshotNotFoundError{SnapshotID: snapshotID}
		}
		return snapshotID, true, nil
	}
	return "", false, nil
}

func bootIndexZero(value any) bool {
	return value == float64(0) || value == false
}
