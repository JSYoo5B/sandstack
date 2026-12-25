package compute

import (
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/fake.py#L482-L486
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conf/vnc.py#L60-L63
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conf/consoleauth.py#L18-L32
const (
	consoleTokenTTL = 600 * time.Second
	noVNCBaseURL    = "http://127.0.0.1:6080/vnc_auto.html"
	vncConsoleHost  = "fakevncconsole.com"
	vncConsolePort  = 6969
	vncAccessPath   = "8f1f3c52-6f0e-4d3b-9a1e-2c7b5d4e9a10"
)

var ErrConsoleWhileDeleting = errors.New("the server is being deleted")

type ConsoleUnavailableError struct {
	Type string
}

func (e *ConsoleUnavailableError) Error() string {
	return fmt.Sprintf("Unavailable console type %s.", e.Type)
}

type ConsoleTypeError struct {
	Type string
}

func (e *ConsoleTypeError) Error() string { return fmt.Sprintf("Invalid console type %s", e.Type) }

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L7604-L7648
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5128-L5162
func (s *Service) RemoteConsole(projectID, serverID, protocol, consoleType string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.find(projectID, serverID)
	if !ok {
		return "", ErrServerNotFound
	}
	if protocol == "rdp" {
		return "", &ConsoleUnavailableError{Type: protocol}
	}
	if !record.server.Placed {
		return "", &NotReadyError{ServerID: serverID}
	}
	if record.server.TaskState == taskDeleting {
		return "", ErrConsoleWhileDeleting
	}
	if refusal := consoleRefusal(protocol, consoleType); refusal != nil {
		s.recordFault(record, domain.Fault{Code: http.StatusBadRequest, Message: refusal.Error()})
		return "", refusal
	}
	if record.guestGone {
		return "", ErrServerNotFound
	}

	now := s.now()
	maps.DeleteFunc(s.consoleTokens, func(_ string, connection domain.ConsoleConnection) bool {
		return !connection.ExpiresAt.After(now)
	})
	if s.consoleTokens == nil {
		s.consoleTokens = map[string]domain.ConsoleConnection{}
	}
	token := newConsoleToken()
	s.consoleTokens[token] = domain.ConsoleConnection{
		InstanceID:         serverID,
		Host:               vncConsoleHost,
		Port:               vncConsolePort,
		InternalAccessPath: vncAccessPath,
		ExpiresAt:          now.Add(consoleTokenTTL),
	}
	return noVNCBaseURL + "?path=%3Ftoken%3D" + token, nil
}

// consoleRefusal is the failure that the compute host meets before it looks the
// guest up. Nova records it as a fault of the server.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L192-L216
func consoleRefusal(protocol, consoleType string) error {
	switch {
	case protocol != "vnc":
		return &ConsoleUnavailableError{Type: consoleType}
	case consoleType != "novnc":
		return &ConsoleTypeError{Type: consoleType}
	}
	return nil
}

func (s *Service) ConsoleConnection(token string) (domain.ConsoleConnection, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	connection, ok := s.consoleTokens[token]
	if !ok || !connection.ExpiresAt.After(s.now()) {
		return domain.ConsoleConnection{}, false
	}
	if _, exists := s.servers[connection.InstanceID]; !exists {
		return domain.ConsoleConnection{}, false
	}
	return connection, true
}

func newConsoleToken() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}
