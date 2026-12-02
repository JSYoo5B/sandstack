package network

import (
	"maps"
	"slices"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// DeviceIDsByFixedIPSubstring returns device IDs whose allocated fixed IP
// matches the substring, including empty IDs. Device owner types are unrestricted.
func (s *Service) DeviceIDsByFixedIPSubstring(projectID, operand string) []string {
	operands := []string{pythontext.TrimSpace(operand)}
	devices := make(map[string]struct{})
	s.mu.RLock()
	for _, port := range s.ports {
		if port.ProjectID == projectID && matchesPortAddressSubstrings(port, operands) {
			devices[port.DeviceID] = struct{}{}
		}
	}
	s.mu.RUnlock()
	return slices.Sorted(maps.Keys(devices))
}
