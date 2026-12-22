package volume

import (
	"errors"
	"strings"
)

const (
	schedulerBinary = "cinder-scheduler"
	backupBinary    = "cinder-backup"

	replicationDisabled = "disabled"
	frozenReason        = "frozen"
)

var ErrBlockServiceNotFound = errors.New("block storage service not found")

// ErrBackendFrozen refuses modifications of a resource on a frozen backend.
var ErrBackendFrozen = errors.New(
	"Invalid input received: Modification operations are not allowed on frozen storage backends.")

// BackendChangeError reports why the volume service rejected a replication operation.
type BackendChangeError struct {
	Reason string
}

func (e BackendChangeError) Error() string {
	return e.Reason
}

type blockServiceState struct {
	disabled       bool
	frozen         bool
	disabledReason *string
}

type BlockService struct {
	Host              string
	Binary            string
	Updated           string
	Disabled          bool
	Frozen            bool
	DisabledReason    *string
	ReplicationStatus string
}

// BlockServices lists the Block Storage services, all of which report now.
func (s *Service) BlockServices() []BlockService {
	s.mu.RLock()
	defer s.mu.RUnlock()

	updated := s.timestamp()
	services := []BlockService{
		{Host: VolumeNodeHost, Binary: schedulerBinary},
		{Host: VolumeServiceHost, Binary: VolumeServiceTopic, ReplicationStatus: replicationDisabled},
		{Host: VolumeNodeHost, Binary: backupBinary},
	}
	for i := range services {
		state := s.serviceStates[services[i].Binary]
		services[i].Updated = updated
		services[i].Disabled = state.disabled
		services[i].Frozen = state.frozen
		services[i].DisabledReason = state.disabledReason
	}
	return services
}

// FindBlockService returns the service of the binary on a matching host.
func (s *Service) FindBlockService(host, binary string) (BlockService, error) {
	for _, service := range s.BlockServices() {
		if service.Binary == binary && MatchesServiceHost(service.Host, host) {
			return service, nil
		}
	}
	return BlockService{}, ErrBlockServiceNotFound
}

// VolumeBackendActive reports whether the scheduler can still see the volume service.
func (s *Service) VolumeBackendActive() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.volumeBackendActive()
}

func (s *Service) volumeBackendActive() bool {
	state := s.serviceStates[VolumeServiceTopic]
	return !state.disabled && !state.frozen
}

// frozenLocked reports whether modifications of a resource are refused. A
// resource that was never scheduled has no backend to freeze it.
func (s *Service) frozenLocked(unscheduled bool) bool {
	return !unscheduled && s.serviceStates[VolumeServiceTopic].frozen
}

// DisableBlockService disables a service, keeping its earlier reason when none is given.
func (s *Service) DisableBlockService(host, binary, reason string) error {
	if _, err := s.FindBlockService(host, binary); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	state := s.serviceStates[binary]
	state.disabled = true
	if reason != "" {
		state.disabledReason = &reason
	}
	s.serviceStates[binary] = state
	return nil
}

// SetVolumeBackendFrozen freezes or thaws the volume service.
func (s *Service) SetVolumeBackendFrozen(host, cluster string, frozen bool) error {
	if err := s.requireVolumeBackend(host, cluster); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	state := s.serviceStates[VolumeServiceTopic]
	if state.frozen == frozen {
		expected := "False"
		if !frozen {
			expected = "True"
		}
		return unchangedBackendError("frozen", expected, "")
	}
	reason := ""
	if frozen {
		reason = frozenReason
	}
	s.serviceStates[VolumeServiceTopic] = blockServiceState{disabled: frozen, frozen: frozen, disabledReason: &reason}
	return nil
}

// FailoverVolumeBackend always fails because the backend does not replicate.
func (s *Service) FailoverVolumeBackend(host, cluster string) error {
	if err := s.requireVolumeBackend(host, cluster); err != nil {
		return err
	}
	return unchangedBackendError("replication_status", "('enabled', 'failed-over')", "and must be up ")
}

func (s *Service) requireVolumeBackend(host, cluster string) error {
	if cluster != "" {
		return BackendChangeError{Reason: "No service found with cluster=" + cluster}
	}
	if !MatchesServiceHost(VolumeServiceHost, host) {
		return BackendChangeError{Reason: "No service found with host=" + host}
	}
	return nil
}

func unchangedBackendError(field, expected, up string) error {
	return BackendChangeError{Reason: "No service could be changed: " + field + " in ['" + VolumeServiceHost +
		"'] must be " + expected + " " + up + "to failover."}
}

// MatchesServiceHost applies Cinder's host matching: a pool name matches
// exactly, a backend name also matches its pools, and a bare host name also
// matches its backends.
func MatchesServiceHost(host, query string) bool {
	switch {
	case host == query:
		return true
	case strings.Contains(query, "#"):
		return false
	case strings.Contains(query, "@"):
		return strings.HasPrefix(host, query+"#")
	}
	return strings.HasPrefix(host, query+"@") || strings.HasPrefix(host, query+"#")
}
