package compute

import (
	"errors"
	"fmt"
	"net/http"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var (
	ErrMigrateToSameHost  = errors.New("Cannot migrate to the host where the server exists.")
	ErrServiceUnavailable = errors.New("Service is unavailable at this time.")
	ErrComputeServiceBusy = errors.New("Compute service of " + ComputeHost + " is still in use.")
	ErrNoValidHost        = errors.New("No valid host was found. ")

	// ErrMigrateVolumeNotInUse refuses a live migration of a server with a
	// volume that Cinder no longer reports in use.
	ErrMigrateVolumeNotInUse = errors.New("an attached volume is not in use")
)

// UnknownComputeHostError names a destination that has no compute service.
type UnknownComputeHostError struct {
	Host string
}

func (e *UnknownComputeHostError) Error() string {
	return fmt.Sprintf("Compute host %s could not be found.", e.Host)
}

// MigrateToSelfError refuses a forced live migration to the current host.
type MigrateToSelfError struct {
	ServerID string
}

func (e *MigrateToSelfError) Error() string {
	return fmt.Sprintf("Unable to migrate instance (%s) to current host (%s).", e.ServerID, ComputeHost)
}

// GuestNotRunningError refuses to migrate a server whose guest does not run.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/tasks/live_migrate.py#L174-L181
type GuestNotRunningError struct {
	ServerID string
	State    string
}

func (e *GuestNotRunningError) Error() string {
	return fmt.Sprintf("Instance %s in power_state %s. Cannot live migrate while the instance is in this state.",
		e.ServerID, e.State)
}

// ColdMigrate accepts Nova's migrate action. The scheduler has no other host,
// so the migration record ends in error and the server does not move.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4434-L4600
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/manager.py#L408-L431
func (s *Servers) ColdMigrate(request ActionRequest, serverID, host string) error {
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if err := refuseAccelerators(record.server.Flavor); err != nil {
		return err
	}
	server := record.server
	if err := request.checkMove("migrate", server, domain.StatusActive, domain.StatusShutoff); err != nil {
		return err
	}
	if !server.Placed {
		return &NotReadyError{ServerID: serverID}
	}
	if s.compute.computeHost.down() {
		return ErrServiceUnavailable
	}
	switch host {
	case "":
	case ComputeHost:
		return ErrMigrateToSameHost
	default:
		return &UnknownComputeHostError{Host: host}
	}
	fail := func() error {
		s.compute.recordFailedMove(record, request, domain.ActionMigrate, domain.Migration{
			UUID: s.newID(), Type: domain.MigrationTypeCold,
			SourceCompute: ComputeHost, SourceNode: ComputeHost,
			OldFlavorInternalID: server.Flavor.InternalID, NewFlavorInternalID: server.Flavor.InternalID,
		})
		failMigrateEvents(record, noHostFor("cold migrate"))
		s.compute.recordFault(record, moveFault(ErrNoValidHost))
		record.claim.returned()
		return nil
	}
	resetBaseImage(&record.server)
	return s.compute.perform(record, request, domain.ActionMigrate, taskResizePrep, fail, fail)
}

// LiveMigration is an os-migrateLive request. A forced request names a host
// and skips the scheduler.
type LiveMigration struct {
	Host   string
	Forced bool
	Async  bool
}

// LiveMigrate records a live migration that fails, because no other host can
// take the server, and returns the failure the conductor meets.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/manager.py#L499-L563
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/tasks/live_migrate.py#L81-L115
func (s *Servers) LiveMigrate(request ActionRequest, serverID string, spec LiveMigration) (failure, err error) {
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(request.ProjectID, serverID)
	if !ok {
		return nil, ErrServerNotFound
	}
	if err := record.refuseShares(); err != nil {
		return nil, err
	}
	if err := refuseAccelerators(record.server.Flavor); err != nil {
		return nil, err
	}
	if err := record.refuseLiveMigration(); err != nil {
		return nil, err
	}
	server := record.server
	if err := request.checkMove("os-migrateLive", server, domain.StatusActive, domain.StatusPaused); err != nil {
		return nil, err
	}
	if spec.Host != "" && spec.Host != ComputeHost {
		return nil, &UnknownComputeHostError{Host: spec.Host}
	}
	refusal, err := s.volumeNotInUse(request.Admin, request.ProjectID, server)
	if err != nil {
		return nil, err
	}
	if refusal != "" {
		return nil, ErrMigrateVolumeNotInUse
	}
	migration := domain.Migration{
		UUID: s.newID(), Type: domain.MigrationTypeLive, SourceCompute: ComputeHost,
		OldFlavorInternalID: server.Flavor.InternalID, NewFlavorInternalID: server.Flavor.InternalID,
	}
	failure = ErrNoValidHost
	if spec.Forced {
		migration.DestCompute = spec.Host
		failure = &MigrateToSelfError{ServerID: serverID}
	}
	_, power, _ := ServerStates(server)
	switch {
	case power != domain.PowerRunning && power != domain.PowerPaused:
		failure = &GuestNotRunningError{ServerID: serverID, State: powerStateNames[power]}
	case s.compute.computeHost.down():
		failure = ErrComputeServiceUnavailable
	default:
		record.claim.returned()
	}
	s.compute.recordFailedMove(record, request, domain.ActionLiveMigrate, migration)
	event := eventMigrateServer
	if spec.Async {
		event = eventLiveMigrate
	}
	setEvents(record, failure.Error(), event)
	s.compute.recordFault(record, moveFault(failure))
	return failure, nil
}

// Evacuate requires the server's compute service to be down. No other host can
// then rebuild the server, so the migration record ends in error and the server
// goes to ERROR with the scheduler's fault.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5935-L6029
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/manager.py#L1254-L1345
func (s *Servers) Evacuate(request ActionRequest, serverID string) error {
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if err := record.refuseShares(); err != nil {
		return err
	}
	if err := record.refuseTPM("evacuate"); err != nil {
		return err
	}
	server := record.server
	idle := server
	idle.TaskState = ""
	if err := checkLaunchedState("evacuate", idle,
		domain.StatusActive, domain.StatusShutoff, domain.StatusError); err != nil {
		return err
	}
	if !server.Placed {
		return ErrServerWithoutHost
	}
	if !s.compute.computeHost.down() {
		return ErrComputeServiceBusy
	}
	s.compute.recordFailedMove(record, request, domain.ActionEvacuate, domain.Migration{
		UUID: s.newID(), Type: domain.MigrationTypeEvacuation,
		SourceCompute: ComputeHost, SourceNode: ComputeHost,
	})
	setEvents(record, ErrNoValidHost.Error(), eventRebuildServer)
	record.held = nil
	record.server.TaskState, record.server.PendingImageID = "", ""
	s.compute.failServer(record, moveFault(ErrNoValidHost))
	return nil
}

// CheckEvacuationHost applies the API's destination checks, which come before
// the server state checks.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/evacuate.py#L146-L156
func (s *Service) CheckEvacuationHost(projectID, serverID string, host *string) (known, same bool, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.find(projectID, serverID)
	if !ok {
		return false, false, ErrServerNotFound
	}
	if host == nil {
		return true, !record.server.Placed, nil
	}
	return *host == ComputeHost, record.server.Placed && *host == ComputeHost, nil
}

// ForceCompleteMigration refuses every server, because no live migration is
// ever in progress.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5861-L5892
func (s *Service) ForceCompleteMigration(request ActionRequest, serverID string) error {
	return s.refuseMigrationControl(request, serverID, "force_complete", domain.StatusActive)
}

// AbortMigration refuses every server for the same reason.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5894-L5933
func (s *Service) AbortMigration(request ActionRequest, serverID string) error {
	return s.refuseMigrationControl(request, serverID, "abort live migration")
}

func (s *Service) refuseMigrationControl(
	request ActionRequest, serverID, method string, allowed ...domain.Status,
) error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	server := record.server
	if err := request.checkLock(server); err != nil {
		return err
	}
	if len(allowed) == 0 {
		allowed = []domain.Status{server.Status()}
	}
	if err := checkInstanceState(method, server, allowed...); err != nil {
		return err
	}
	// Nova also requires the migrating task state, which no server here has.
	return &UnqualifiedStateError{ServerID: serverID}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/utils.py#L957-L997
func moveFault(failure error) domain.Fault {
	fault := domain.Fault{Code: http.StatusBadRequest, Message: failure.Error()}
	if errors.Is(failure, ErrNoValidHost) {
		fault.Code, fault.Exception = http.StatusInternalServerError, "NoValidHost"
	}
	return fault
}

func (s *Service) recordFault(record *serverRecord, fault domain.Fault) {
	fault.CreatedAt = s.now().UTC()
	record.server.PastFault = &fault
}

func (s *Service) failServer(record *serverRecord, fault domain.Fault) {
	record.server.ClearFault()
	fault.CreatedAt = s.now().UTC()
	record.server.State, record.server.Fault = domain.StatusError, &fault
}

func (r ActionRequest) checkMove(method string, server domain.Server, allowed ...domain.Status) error {
	if err := r.checkLock(server); err != nil {
		return err
	}
	return checkLaunchedState(method, server, allowed...)
}

func checkLaunchedState(method string, server domain.Server, allowed ...domain.Status) error {
	if err := checkInstanceState(method, server, allowed...); err != nil {
		return err
	}
	if server.LaunchedAt.IsZero() {
		return &UnqualifiedStateError{ServerID: server.ID}
	}
	return nil
}

func (s *Service) recordFailedMove(
	record *serverRecord, request ActionRequest, action string, migration domain.Migration,
) {
	now := s.now().UTC()
	s.nextMigrationID++
	migration.ID = s.nextMigrationID
	migration.ServerID = record.server.ID
	migration.Status = domain.MigrationStatusError
	migration.UserID = request.UserID
	migration.ProjectID = request.actorProject()
	migration.CreatedAt = now
	migration.UpdatedAt = &now
	s.migrations = append(s.migrations, migration)
	record.server.UpdatedAt = now
	s.recordAction(record, request, action)
}
