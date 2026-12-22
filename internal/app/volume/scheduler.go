package volume

import (
	"errors"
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

// ServiceHosts lists the enabled Block Storage services.
func (s *Service) ServiceHosts() []ServiceHost {
	hosts := []ServiceHost{}
	for _, service := range s.BlockServices() {
		if !service.Disabled {
			hosts = append(hosts, ServiceHost{Host: service.Host, Binary: service.Binary, Updated: service.Updated})
		}
	}
	return hosts
}

func (s *Service) timestamp() string {
	return s.now().UTC().Format(cinderTimestampForm)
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
		if volume.Unscheduled {
			continue
		}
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
		if usage, ok := byProject[snapshot.ProjectID]; ok && !s.volumes[snapshot.VolumeID].Unscheduled {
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
	return s.poolCapabilitiesLocked()
}

func (s *Service) poolCapabilitiesLocked() map[string]any {
	allocated, provisioned := 0, 0
	count := 0
	for _, volume := range s.volumes {
		if volume.Unscheduled {
			continue
		}
		count++
		allocated += volume.Size
		provisioned += volume.Size
	}
	for _, snapshot := range s.snapshots {
		if !snapshot.Unscheduled && !s.volumes[snapshot.VolumeID].Unscheduled {
			count++
			provisioned += snapshot.Size
		}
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
		"total_volumes":               count,
		"vendor_name":                 "SandStack",
		"volume_backend_name":         volumeBackendName,
	}
}

// hasCapacity applies Cinder's CapacityFilter to the thick-provisioned pool.
func hasCapacity(pool map[string]any, size int) bool {
	total := pool["total_capacity_gb"].(int)
	available := total - total*pool["reserved_percentage"].(int)/100 - pool["provisioned_capacity_gb"].(int)
	return size <= min(available, pool["free_capacity_gb"].(int))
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

// ErrPoolTypeFilterFailed reports that Cinder's capacity filter has no requested
// size to compare while it filters pools by volume type.
var ErrPoolTypeFilterFailed = errors.New("volume type pool filter has no requested size")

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
	matches := s.VolumeBackendActive() && (filter.Name == "" || filter.Name == pool.Name)
	for key, value := range filter.Capabilities {
		matches = matches && capabilityEquals(pool.Capabilities[key], value)
	}
	if filter.VolumeType != "" {
		_, ok := s.findVolumeType(filter.VolumeType)
		if !ok {
			return nil, PoolTypeNotFoundError{Selector: filter.VolumeType}
		}
		if matches {
			return nil, ErrPoolTypeFilterFailed
		}
	}
	if !matches {
		return []Pool{}, nil
	}
	return []Pool{pool}, nil
}
