package volume

import domain "github.com/JSYoo5B/sandstack/internal/domain/volume"

// StandardAvailabilityZone is the zone used by the fixture's volumes.
const StandardAvailabilityZone = "nova"

// VolumeAvailabilityZone returns the zone recorded for a volume.
func VolumeAvailabilityZone(volume domain.Volume) string {
	if volume.ManagedZone.Valid {
		return volume.ManagedZone.Value
	}
	return StandardAvailabilityZone
}

// ListAvailabilityZones returns the zone shared by every project.
func (s *Service) ListAvailabilityZones() []domain.AvailabilityZone {
	return []domain.AvailabilityZone{{Name: StandardAvailabilityZone, Available: true}}
}

// VolumeServiceUUID identifies the single emulated volume service that
// hosts every volume.
const VolumeServiceUUID = "5a9d4c3e-7b1f-4e2a-9c6d-3f8b2e1a0d47"
