package volume

import (
	"fmt"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

const (
	// VolumeNodeHost runs the Block Storage services other than the volume service.
	VolumeNodeHost      = "sandstack"
	VolumeServiceTopic  = "cinder-volume"
	volumeBackendName   = "sandstack"
	backendCapacityGB   = 10240
	cinderTimestampForm = "2006-01-02T15:04:05.000000"
)

type ServiceHost struct {
	Host    string
	Binary  string
	Updated string
}

// ServiceHosts lists the enabled Block Storage services, all of which report now.
func (s *Service) ServiceHosts() []ServiceHost {
	updated := s.timestamp()
	return []ServiceHost{
		{Host: VolumeNodeHost, Binary: "cinder-scheduler", Updated: updated},
		{Host: VolumeServiceHost, Binary: VolumeServiceTopic, Updated: updated},
		{Host: VolumeNodeHost, Binary: "cinder-backup", Updated: updated},
	}
}

func (s *Service) timestamp() string {
	return s.now().UTC().Format(cinderTimestampForm)
}

// IsVolumeServiceHost applies Cinder's host matching to the single volume
// service: a pool name matches exactly, a backend name also matches its pools,
// and a bare host name also matches its backends.
func IsVolumeServiceHost(name string) bool {
	switch {
	case name == VolumeServiceHost:
		return true
	case strings.ContainsAny(name, "#@"):
		return false
	}
	return name == VolumeNodeHost
}

type HostUsage struct {
	ProjectID         string
	Volumes           int
	VolumeGigabytes   int
	Snapshots         int
	SnapshotGigabytes int
}

// VolumeHostUsage totals the volumes on the host and lists, for each project
// that owns one, its volumes and snapshots.
func (s *Service) VolumeHostUsage() (HostUsage, []HostUsage) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var total HostUsage
	byProject := map[string]*HostUsage{}
	for _, volume := range s.volumes {
		usage, ok := byProject[volume.ProjectID]
		if !ok {
			usage = &HostUsage{ProjectID: volume.ProjectID}
			byProject[volume.ProjectID] = usage
		}
		usage.Volumes++
		usage.VolumeGigabytes += volume.Size
		total.Volumes++
		total.VolumeGigabytes += volume.Size
	}
	for _, snapshot := range s.snapshots {
		if usage, ok := byProject[snapshot.ProjectID]; ok {
			usage.Snapshots++
			usage.SnapshotGigabytes += snapshot.Size
			total.Snapshots++
			total.SnapshotGigabytes += snapshot.Size
		}
	}
	projects := make([]HostUsage, 0, len(byProject))
	for _, usage := range byProject {
		projects = append(projects, *usage)
	}
	slices.SortFunc(projects, func(a, b HostUsage) int { return strings.Compare(a.ProjectID, b.ProjectID) })
	return total, projects
}

func (s *Service) poolCapabilities() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()

	allocated, provisioned := 0, 0
	for _, volume := range s.volumes {
		allocated += volume.Size
		provisioned += volume.Size
	}
	for _, snapshot := range s.snapshots {
		provisioned += snapshot.Size
	}
	return map[string]any{
		"QoS_support":                 false,
		"allocated_capacity_gb":       allocated,
		"backend_state":               "up",
		"driver_version":              "1.0.0",
		"filter_function":             nil,
		"free_capacity_gb":            max(backendCapacityGB-provisioned, 0),
		"goodness_function":           nil,
		"location_info":               "SandStack:" + VolumeHost,
		"max_over_subscription_ratio": "20.0",
		"multiattach":                 true,
		"pool_name":                   volumeBackendName,
		"provisioned_capacity_gb":     provisioned,
		"reserved_percentage":         0,
		"sparse_copy_volume":          false,
		"storage_protocol":            FakeDriverVolumeType,
		"thick_provisioning_support":  true,
		"thin_provisioning_support":   false,
		"timestamp":                   s.timestamp(),
		"total_capacity_gb":           backendCapacityGB,
		"total_volumes":               len(s.volumes) + len(s.snapshots),
		"vendor_name":                 "SandStack",
		"volume_backend_name":         volumeBackendName,
	}
}

// BackendCapabilities describes the driver of the volume service.
func (s *Service) BackendCapabilities() map[string]any {
	pool := s.poolCapabilities()
	property := func(title, description string) map[string]any {
		return map[string]any{"title": title, "description": description, "type": "boolean"}
	}
	return map[string]any{
		"vendor_name":         pool["vendor_name"],
		"volume_backend_name": pool["volume_backend_name"],
		"driver_version":      pool["driver_version"],
		"storage_protocol":    pool["storage_protocol"],
		"properties": map[string]any{
			"thin_provisioning":   property("Thin Provisioning", "Sets thin provisioning."),
			"compression":         property("Compression", "Enables compression."),
			"qos":                 property("QoS", "Enables QoS."),
			"replication_enabled": property("Replication", "Enables replication."),
		},
	}
}

type Pool struct {
	Name         string
	Capabilities map[string]any
}

type PoolFilter struct {
	Name         string
	VolumeType   string
	Capabilities map[string]string
}

type PoolTypeNotFoundError struct {
	Selector string
}

func (e PoolTypeNotFoundError) Error() string {
	if uuids.IsLike(e.Selector) {
		return fmt.Sprintf("Volume type %s could not be found.", e.Selector)
	}
	return fmt.Sprintf("Volume type with name %s could not be found.", e.Selector)
}

// Pools returns the pools of the volume service that pass the filter.
func (s *Service) Pools(filter PoolFilter) ([]Pool, error) {
	pool := Pool{Name: VolumeHost, Capabilities: s.poolCapabilities()}
	matches := filter.Name == "" || filter.Name == pool.Name
	for key, value := range filter.Capabilities {
		matches = matches && capabilityEquals(pool.Capabilities[key], value)
	}
	if filter.VolumeType != "" {
		volumeType, ok := s.findVolumeType(filter.VolumeType)
		if !ok {
			return nil, PoolTypeNotFoundError{Selector: filter.VolumeType}
		}
		if matches {
			var err error
			if matches, err = satisfiesExtraSpecs(pool.Capabilities, volumeType.ExtraSpecs); err != nil {
				return nil, err
			}
		}
	}
	if !matches {
		return []Pool{}, nil
	}
	return []Pool{pool}, nil
}
