package compute

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	sharedomain "github.com/JSYoo5B/sandstack/internal/domain/share"
)

const memoryPageSizeSpec = "hw:mem_page_size"

var ErrForbiddenWithShare = errors.New("Feature not supported with instances that have shares.")

// ShareError is a refused share operation and the HTTP status Nova gives it.
type ShareError struct {
	Code    int
	Message string
}

func (e *ShareError) Error() string { return e.Message }

func shareError(code int, format string, args ...any) error {
	return &ShareError{Code: code, Message: fmt.Sprintf(format, args...)}
}

func shareNotFound(shareID string) error {
	return shareError(http.StatusNotFound, "Share %s could not be found.", shareID)
}

// shareCatalog is what Compute asks of the shared file system service.
type shareCatalog interface {
	Get(shareID string) (sharedomain.Share, error)
	Find(projectID string, admin bool, shareID string) (sharedomain.Share, error)
	Allow(shareID string, rule sharedomain.AccessRule) (string, error)
	Deny(shareID, accessType, accessTo string)
}

// WithShares sets the service the attached shares come from and the source of
// mapping IDs.
func (s *Service) WithShares(shares shareCatalog, newMappingID func() string) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.shares, s.newShareMappingID = shares, newMappingID
	return s
}

// ListShares returns the server's shares in the order they were attached.
func (s *Service) ListShares(projectID, serverID string) ([]domain.ShareMapping, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.find(projectID, serverID)
	if !ok {
		return nil, ErrServerNotFound
	}
	return slices.Clone(record.shares), nil
}

func (s *Service) GetShare(projectID, serverID, shareID string) (domain.ShareMapping, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.find(projectID, serverID)
	if !ok {
		return domain.ShareMapping{}, ErrServerNotFound
	}
	index := record.shareIndex(shareID)
	if index < 0 {
		return domain.ShareMapping{}, shareNotFound(shareID)
	}
	return record.shares[index], nil
}

// ShareAttach is a request to attach a share. An empty Tag takes the share ID.
type ShareAttach struct {
	ShareID string
	Tag     string
}

// AttachShare grants the host access to the share and returns the mapping as it
// was accepted, still attaching.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_shares.py#L90-L200
func (s *Service) AttachShare(request ActionRequest, serverID string, spec ShareAttach) (domain.ShareMapping, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var none domain.ShareMapping
	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return none, ErrServerNotFound
	}
	if err := checkShareState("create share", record.server, domain.StatusShutoff); err != nil {
		return none, err
	}
	// The host reports virtiofs support but no file-backed memory, so the
	// flavor has to supply shared memory pages.
	if _, ok := record.server.Flavor.ExtraSpecs[memoryPageSizeSpec]; !ok {
		return none, shareError(http.StatusConflict,
			"Feature not supported because either compute or instance are not configured correctly.")
	}
	share, err := s.shares.Find(request.actorProject(), request.Admin, spec.ShareID)
	if err != nil {
		return none, shareNotFound(spec.ShareID)
	}
	if share.Status != sharedomain.StatusAvailable {
		return none, shareError(http.StatusConflict,
			"Share %s is in '%s' status instead of 'available' status.", spec.ShareID, share.Status)
	}
	if share.ExportLocation == nil {
		return none, shareError(http.StatusConflict, "Share %s export location is missing.", spec.ShareID)
	}
	if share.Protocol != sharedomain.ProtocolNFS && share.Protocol != sharedomain.ProtocolCephFS {
		return none, shareError(http.StatusConflict, "Share protocol %s is not supported.", share.Protocol)
	}
	mapping := domain.ShareMapping{
		UUID: s.newShareMappingID(), ShareID: share.ID, Status: domain.ShareAttaching, Tag: spec.Tag,
		ExportLocation: *share.ExportLocation, Protocol: share.Protocol,
	}
	if mapping.Tag == "" {
		mapping.Tag = share.ID
	}
	if slices.ContainsFunc(record.shares, func(attached domain.ShareMapping) bool {
		return attached.ShareID == mapping.ShareID || attached.Tag == mapping.Tag
	}) {
		return none, shareError(http.StatusConflict,
			"Share '%s' or tag '%s' already associated to this server.", mapping.ShareID, mapping.Tag)
	}

	s.recordAction(record, request, domain.ActionAttachShare)
	record.shares = append(record.shares, mapping)
	status := domain.ShareInactive
	if state, err := s.grantShare(serverID, mapping); err != nil || state != sharedomain.AccessActive {
		status = domain.ShareError
		failure := fmt.Sprintf("Share %s could not be found.", share.ID)
		if err == nil {
			failure = fmt.Sprintf("Share access could not be granted to share id %s.\n"+
				"Reason: Failed to set allow policy on share, too many retries.", share.ID)
		}
		setEvents(record, failure, eventAllowShare)
	}
	record.shares[len(record.shares)-1].Status = status
	return mapping, nil
}

// DetachShare removes the share and, unless another server on the host still
// uses it, the host's access.
func (s *Service) DetachShare(request ActionRequest, serverID, shareID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if err := checkShareState("delete share", record.server, domain.StatusShutoff, domain.StatusError); err != nil {
		return err
	}
	index := record.shareIndex(shareID)
	if index < 0 {
		return shareNotFound(shareID)
	}
	s.recordAction(record, request, domain.ActionDetachShare)
	mapping := record.shares[index]
	record.shares = slices.Delete(slices.Clone(record.shares), index, index+1)
	s.revokeShare(serverID, mapping)
	return nil
}

func checkShareState(method string, server domain.Server, allowed ...domain.Status) error {
	if status := server.Status(); !slices.Contains(allowed, status) {
		return shareError(http.StatusConflict,
			"Cannot '%s' instance %s while it is in vm_state %s", method, server.ID, vmState(status))
	}
	return nil
}

func (r *serverRecord) shareIndex(shareID string) int {
	return slices.IndexFunc(r.shares, func(mapping domain.ShareMapping) bool {
		return mapping.ShareID == strings.ToLower(shareID)
	})
}

func (r *serverRecord) refuseShares() error {
	if len(r.shares) > 0 {
		return ErrForbiddenWithShare
	}
	return nil
}

func (r *serverRecord) setShareStatus(status string) {
	for i := range r.shares {
		r.shares[i].Status = status
	}
}

func (r *serverRecord) deactivateShares() { r.setShareStatus(domain.ShareInactive) }

// shareClient is the identity Nova grants: the host's address for NFS, and a
// cephx user of the server on the host for CephFS.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/share_mapping.py
func shareClient(serverID string, mapping domain.ShareMapping) (accessType, accessTo string) {
	if mapping.Protocol == sharedomain.ProtocolNFS {
		return "ip", hostIP
	}
	digest := sha256.Sum256([]byte(serverID + ":" + ComputeHost))
	return "cephx", "nova-" + hex.EncodeToString(digest[:])[:16]
}

func (s *Service) grantShare(serverID string, mapping domain.ShareMapping) (string, error) {
	accessType, accessTo := shareClient(serverID, mapping)
	return s.shares.Allow(mapping.ShareID, sharedomain.AccessRule{
		Type: accessType, To: accessTo, Level: sharedomain.AccessLevelReadWrite,
		LockReason: "Lock by nova for instance " + serverID,
	})
}

// revokeShare removes the access of a server that no longer maps the share. An
// NFS rule belongs to the host, so it stays while another server maps it.
func (s *Service) revokeShare(serverID string, mapping domain.ShareMapping) {
	if mapping.Protocol == sharedomain.ProtocolNFS {
		for id, other := range s.servers {
			if id != serverID && other.shareIndex(mapping.ShareID) >= 0 {
				return
			}
		}
	}
	accessType, accessTo := shareClient(serverID, mapping)
	s.shares.Deny(mapping.ShareID, accessType, accessTo)
}

// mountShares grants any missing access and returns the failure that stops the
// mount. Only CephFS reads the share while mounting, for its credentials.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/share_management.py
func (s *Service) mountShares(record *serverRecord) string {
	for _, mapping := range record.shares {
		if _, err := s.grantShare(record.server.ID, mapping); err != nil &&
			mapping.Protocol == sharedomain.ProtocolCephFS {
			return fmt.Sprintf("Share %s could not be found.", mapping.ShareID)
		}
	}
	return ""
}

func (s *Service) failMount(record *serverRecord, previousPower int, message, event string) {
	record.server.PowerState = previousPower
	record.server.Fault = &domain.Fault{Code: http.StatusNotFound, Message: message, CreatedAt: s.now().UTC()}
	setEvents(record, message, event)
}

func (s *Service) startShares(record *serverRecord, previous domain.Server) {
	if message := s.mountShares(record); message != "" {
		s.failMount(record, previous.PowerState, message, eventStart)
		return
	}
	record.setShareStatus(domain.ShareActive)
}

func (s *Service) stopShares(record *serverRecord, _ domain.Server) { record.deactivateShares() }

func (s *Service) softRebootShares(record *serverRecord, _ domain.Server) {
	record.setShareStatus(domain.ShareActive)
}

// hardRebootShares leaves a running server as it is when the mount fails.
func (s *Service) hardRebootShares(record *serverRecord, previous domain.Server) {
	switch message := s.mountShares(record); {
	case message == "":
		record.setShareStatus(domain.ShareActive)
	case previous.Status() != domain.StatusActive:
		s.failMount(record, previous.PowerState, message, eventReboot)
	}
}

func (s *Service) rescueShares(record *serverRecord, previousPower int) {
	record.deactivateShares()
	if message := s.mountShares(record); message != "" {
		s.failMount(record, previousPower, message, eventRescue)
	}
}

// releaseShares revokes the access of a deleted server. A CephFS share that is
// gone cannot be unmounted, so Nova never asks to deny it.
func (s *Service) releaseShares(record *serverRecord) {
	events := &record.actions[len(record.actions)-1].Events
	for _, mapping := range record.shares {
		if mapping.Protocol == sharedomain.ProtocolCephFS {
			if _, err := s.shares.Get(mapping.ShareID); err != nil {
				continue
			}
		}
		s.revokeShare(record.server.ID, mapping)
		*events = append(*events, domain.ActionEvent{Name: eventDenyShare})
	}
}
