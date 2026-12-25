package compute

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/domain/placement"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrServerNotFound    = errors.New("compute server not found")
	ErrDetailUnavailable = errors.New("compute server detail temporarily unavailable")
)

type Service struct {
	mu          sync.RWMutex
	seed        domain.Server
	seedActions []domain.Action
	servers     map[string]*serverRecord
	deleted     map[string]*serverRecord
	groups      []*domain.ServerGroup
	aggregates  aggregateStore
	quotas      quotaStore
	holdBuilds  bool
	holdImages  bool
	holdActions bool
	lastID      int
	now         func() time.Time
	attachments attachmentLookup
	ports       devicePortLookup
	flavors     flavorCatalog
	computeHost computeHostState
	shares      shareCatalog

	newShareMappingID func() string

	consoleTokens map[string]domain.ConsoleConnection

	migrations      []domain.Migration
	nextMigrationID int
	// strandedClaims are the allocations that Nova never releases, because the
	// migration that holds them did not end as expected.
	strandedClaims []placement.Claim
}

type serverRecord struct {
	server            domain.Server
	staleDetail       *ServerDetail
	detailUnavailable atomic.Bool
	actions           []domain.Action
	console           []byte
	shares            []domain.ShareMapping
	retained          []volumedomain.Attachment
	held              *heldAction
	finished          *finishedAction
	rotation          *backupRotation
	softDeletedAt     time.Time
	claim             hostClaim
	sourceClaim       hostClaim
	// claimAborted tells that the last build or unshelve failed on the host.
	claimAborted bool
	// guestGone tells that a refused offload destroyed the guest of a placed server.
	guestGone bool
	// forced tells that the create request forced the host or the node.
	forced bool
	// building tells that a held build has not finished. It outlives a state reset.
	building bool
	// unplaceable tells that the group had no room for the whole create request.
	unplaceable bool
	// batch is the size of the create request until the first of its held builds
	// finishes. It counts the servers deleted since.
	batch int
}

func (r *serverRecord) attachments(
	live []volumedomain.Attachment, orphaned ...volumedomain.Attachment,
) []volumedomain.Attachment {
	for _, retained := range append(r.mapped(orphaned), r.retained...) {
		if !slices.ContainsFunc(live, func(attachment volumedomain.Attachment) bool {
			return attachment.VolumeID == retained.VolumeID
		}) {
			live = append(live, retained)
		}
	}
	return live
}

func (r *serverRecord) mapped(orphaned []volumedomain.Attachment) []volumedomain.Attachment {
	var mapped []volumedomain.Attachment
	for _, attachment := range orphaned {
		boot := r.server.BootVolume
		if boot != nil && boot.VolumeID == attachment.VolumeID || slices.ContainsFunc(r.server.AttachedVolumes,
			func(mapping domain.AttachedVolume) bool { return mapping.VolumeID == attachment.VolumeID }) {
			mapped = append(mapped, attachment)
		}
	}
	return mapped
}

func (r *serverRecord) orphans(orphaned []volumedomain.Attachment, volumeID string) bool {
	return slices.ContainsFunc(r.mapped(orphaned), func(attachment volumedomain.Attachment) bool {
		return attachment.VolumeID == volumeID
	})
}

// claimed tells whether a host has ever claimed the server. Nova keeps the
// others in a build request or in the database for unscheduled servers.
func (r *serverRecord) claimed() bool {
	return !r.server.LaunchedAt.IsZero() || r.claimAborted
}

type attachmentLookup interface {
	ListAttachments(serverID string) []volumedomain.Attachment
	OrphanedAttachments(serverID string) []volumedomain.Attachment
	DropStaleAttachments(projectID, serverID string) []string
	RenewAttachments(serverID string, mapped []volumedomain.Attachment) ([]volumedomain.Attachment, error)
	ConnectAttachments(mapped []volumedomain.Attachment) error
	HoldDevices(serverID string, devices appvolume.GuestDevices)
}

// ServerDetail is the server and the resources visible at the time of the read.
type ServerDetail struct {
	domain.Server
	AttachedVolumeIDs []string
	Networks          []ServerNetwork
	SecurityGroups    []string
	ServerGroups      []string
}

// New takes a seeded server, a non-nil clock, an optional attachment lookup,
// and the server's action history from oldest to newest.
func New(
	server domain.Server, now func() time.Time, attachments attachmentLookup, history ...domain.Action,
) *Service {
	s := &Service{
		seed:        cloneServer(server),
		seedActions: slices.Clone(history),
		now:         now,
		attachments: attachments,
	}
	s.flavors.restore()
	s.seed.Flavor, _ = s.findInstanceFlavor(FlavorAccess{Admin: true}, s.seed.FlavorID)
	s.restoreSeed()
	return s
}

func (s *Service) restoreSeed() {
	s.servers = map[string]*serverRecord{
		s.seed.ID: {
			server:  cloneServer(s.seed),
			actions: slices.Clone(s.seedActions),
			console: []byte(FixtureConsoleOutput),
		},
	}
	s.deleted = map[string]*serverRecord{}
	s.groups = nil
	s.quotas = newQuotaStore()
	s.holdBuilds = false
	s.holdImages = false
	s.holdActions = false
	s.lastID = 0
	s.migrations = nil
	s.consoleTokens = nil
	s.nextMigrationID = 0
}

// Mapped reports whether a server with the ID was ever created in any
// project, as Nova keeps instance mappings of deleted servers.
func (s *Service) Mapped(serverID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	_, exists := s.servers[serverID]
	_, deleted := s.deleted[serverID]
	return exists || deleted
}

type ServerOwner struct {
	ProjectID string
	UserID    string
	LockedBy  string
	// Unscheduled tells that Nova still reads the server from its build request.
	Unscheduled bool
}

func (s *Service) Owner(serverID string) (ServerOwner, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.servers[serverID]
	if !ok {
		return ServerOwner{}, false
	}
	server := record.server
	return ServerOwner{
		ProjectID: server.ProjectID, UserID: server.UserID, LockedBy: server.LockedBy,
		Unscheduled: server.State == domain.StatusBuild && !server.Placed,
	}, true
}

// DeletedOwner returns the owner of a deleted server.
func (s *Service) DeletedOwner(serverID string) (ServerOwner, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.deleted[serverID]
	if !ok {
		return ServerOwner{}, false
	}
	return ServerOwner{ProjectID: record.server.ProjectID, UserID: record.server.UserID}, true
}

// find returns the project's server with the compute lock already held.
func (s *Service) find(projectID, serverID string) (*serverRecord, bool) {
	record, ok := s.servers[serverID]
	if !ok || record.server.ProjectID != projectID {
		return nil, false
	}
	return record, true
}

func (s *Service) Get(projectID, serverID string) (ServerDetail, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.find(projectID, serverID)
	if !ok {
		return ServerDetail{}, ErrServerNotFound
	}
	// The shared lock excludes rearming while concurrent reads try to consume.
	if record.detailUnavailable.Load() && record.detailUnavailable.Swap(false) {
		return ServerDetail{}, ErrDetailUnavailable
	}
	if record.staleDetail != nil {
		detail := *record.staleDetail
		detail.Server = cloneServer(detail.Server)
		detail.AttachedVolumeIDs = slices.Clone(detail.AttachedVolumeIDs)
		detail.ServerGroups = slices.Clone(detail.ServerGroups)
		return detail, nil
	}
	return s.liveDetail(record), nil
}

// Reset restores the startup fixture, history, console log, and flavors,
// removes created servers, flavors, and stored quota limits, and clears
// detail read faults and held operations.
func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.restoreSeed()
	s.flavors.restore()
	s.computeHost.reset()
	s.aggregates = aggregateStore{}
	s.strandedClaims = nil
}

// SetUnavailableDetail arms or cancels one failure for the next matching Get.
func (s *Service) SetUnavailableDetail(serverID string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.servers[serverID]
	if !ok {
		return ErrServerNotFound
	}
	record.detailUnavailable.Store(enabled)
	return nil
}

// SetStaleDetail freezes detail reads at the current live state until cleared.
// Repeating an enable keeps the original snapshot. Lists still expose live state.
func (s *Service) SetStaleDetail(serverID string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.servers[serverID]
	if !ok {
		return ErrServerNotFound
	}
	if !enabled {
		record.staleDetail = nil
		return nil
	}
	if record.staleDetail == nil {
		snapshot := s.liveDetail(record)
		record.staleDetail = &snapshot
	}
	return nil
}

// SetFault changes the server's fault and update timestamp on transitions.
// Repeating the current setting preserves both timestamps.
func (s *Service) SetFault(serverID string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.servers[serverID]
	if !ok {
		return ErrServerNotFound
	}
	server := &record.server
	if enabled == (server.Fault != nil) {
		return nil
	}

	updatedAt := s.now().UTC()
	if enabled {
		server.Fault = &domain.Fault{
			Code:      500,
			Message:   "Injected server fault",
			CreatedAt: updatedAt,
			Exception: "NovaException",
		}
	} else {
		server.Fault = nil
	}
	server.UpdatedAt = updatedAt
	return nil
}

// liveDetail reads attachments with the compute lock already held.
func (s *Service) liveDetail(record *serverRecord) ServerDetail {
	detail := ServerDetail{Server: cloneServer(record.server)}
	if groupID, ok := s.memberGroupID(record.server.ID); ok {
		detail.ServerGroups = []string{groupID}
	}
	s.dropDeletedGroupHint(&detail.Server)
	if s.attachments != nil && record.server.TerminatedAt.IsZero() {
		for _, attachment := range record.attachments(
			s.attachments.ListAttachments(record.server.ID), s.attachments.OrphanedAttachments(record.server.ID)...,
		) {
			detail.AttachedVolumeIDs = append(detail.AttachedVolumeIDs, attachment.VolumeID)
		}
	}
	return detail
}

// sortedRecords orders servers by creation time descending and public ID
// ascending, as Nova's hosted-instance default list sort does.
func (s *Service) sortedRecords() []*serverRecord {
	return slices.SortedFunc(maps.Values(s.servers), func(a, b *serverRecord) int {
		return compareListedServers(a.server, b.server)
	})
}

func compareListedServers(a, b domain.Server) int {
	return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(a.ID, b.ID))
}

func cloneServer(server domain.Server) domain.Server {
	server.Metadata = maps.Clone(server.Metadata)
	server.Tags = slices.Clone(server.Tags)
	server.SchedulerHints = cloneSchedulerHints(server.SchedulerHints)
	server.TrustedCerts = slices.Clone(server.TrustedCerts)
	server.Ports = slices.Clone(server.Ports)
	server.AttachedVolumes = slices.Clone(server.AttachedVolumes)
	server.LocalDisks = slices.Clone(server.LocalDisks)
	server.PendingVolumes = slices.Clone(server.PendingVolumes)
	if server.BootVolume != nil {
		bootVolume := *server.BootVolume
		server.BootVolume = &bootVolume
	}
	if server.ImageMeta != nil {
		imageMeta := *server.ImageMeta
		imageMeta.Properties = maps.Clone(imageMeta.Properties)
		server.ImageMeta = &imageMeta
	}
	if server.PastFault != nil {
		fault := *server.PastFault
		server.PastFault = &fault
	}
	if server.Fault != nil {
		fault := *server.Fault
		server.Fault = &fault
	}
	server.Flavor = cloneInstanceFlavor(server.Flavor)
	if server.Resize != nil {
		origin := *server.Resize
		origin.Flavor = cloneInstanceFlavor(origin.Flavor)
		server.Resize = &origin
	}
	server.Description = cloneString(server.Description)
	server.UserData = cloneString(server.UserData)
	return server
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}

const groupSchedulerHint = "group"

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/request_spec.py#L759-L775
func (s *Service) dropDeletedGroupHint(server *domain.Server) {
	for _, groupID := range server.SchedulerHints[groupSchedulerHint] {
		if _, ok := s.groupByID(groupID); !ok {
			delete(server.SchedulerHints, groupSchedulerHint)
		}
	}
}

func cloneSchedulerHints(hints map[string][]string) map[string][]string {
	clone := maps.Clone(hints)
	for name, values := range clone {
		clone[name] = slices.Clone(values)
	}
	return clone
}
