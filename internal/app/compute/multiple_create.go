package compute

import (
	"crypto/sha256"
	"errors"
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	reservationAlphabet = "01234567890abcdefghijklmnopqrstuvwxyz"
)

var (
	ErrMultipleInstances = errors.New("request does not allow multiple instances")
	ErrPortLimitExceeded = errors.New("port limit exceeded")
)

type serverBuild struct {
	id       string
	mappings volumeMappings
	ports    []domain.ServerPort
	failure  string
	local    []domain.LocalDisk
	rootName string
	retained []volumedomain.Attachment
}

func copyImageMeta(meta *domain.ImageMeta) *domain.ImageMeta {
	if meta == nil {
		return nil
	}
	copied := *meta
	copied.Properties = maps.Clone(meta.Properties)
	return &copied
}

// ReservationID returns the ID shared by the servers of one create request,
// deriving one for a server seeded without it.
func ReservationID(server domain.Server) string {
	if server.ReservationID != "" {
		return server.ReservationID
	}
	return derivedReservationID(server.ID)
}

func derivedReservationID(serverID string) string {
	sum := sha256.Sum256([]byte("reservation:" + serverID))
	id := make([]byte, 8)
	for i := range id {
		id[i] = reservationAlphabet[int(sum[i])%len(reservationAlphabet)]
	}
	return "r-" + string(id)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2235-L2280
func checkMultipleNetworks(requests []NetworkRequest, maxCount int) error {
	if maxCount <= 1 {
		return nil
	}
	for _, request := range requests {
		if request.NetworkID != "" && request.FixedIP != nil {
			return createError(ErrMultipleInstances,
				"Failed to launch instances: max_count cannot be greater than 1 if an fixed_ip is specified.")
		}
	}
	for _, request := range requests {
		if request.PortID != "" {
			return createError(ErrMultipleInstances,
				"Failed to launch instances: Unable to launch multiple instances with a single configured "+
					"port ID. Please launch your instance one by one with different ports.")
		}
	}
	return nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1056-L1061
func checkMultipleVolumes(devices []BlockDevice, minCount, maxCount int) error {
	if minCount <= 1 && maxCount <= 1 {
		return nil
	}
	for _, device := range devices {
		if device.SourceType == BlockDeviceSourceVolume {
			return createError(ErrMultipleInstances, "Cannot attach one or more volumes to multiple instances")
		}
	}
	return nil
}

// portHeadroomCount lowers maxCount to what the port quota allows.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2674-L2711
func (s *Servers) portHeadroomCount(projectID string, spec ServerCreate, minCount, maxCount int) (int, error) {
	needed := 0
	if len(spec.Networks) == 0 && spec.Allocation != NetworkAllocationNone {
		needed = 1
	}
	for _, request := range spec.Networks {
		if request.PortID == "" {
			needed++
		}
	}
	if needed == 0 {
		return maxCount, nil
	}
	used, limit := s.networks.PortQuotaUsage(projectID)
	if limit < 0 {
		return maxCount, nil
	}
	if used > limit {
		return 0, createError(ErrPortLimitExceeded, "Maximum number of ports exceeded")
	}
	allowed := min((limit-used)/needed, maxCount)
	if allowed < minCount {
		return 0, createError(ErrPortLimitExceeded, "Maximum number of ports exceeded")
	}
	return allowed, nil
}
