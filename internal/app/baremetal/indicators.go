package baremetal

import (
	"slices"
	"strings"
)

// Indicator is a light of a component.
type Indicator struct {
	Component, Name string
	ReadOnly        bool
	States          []string
}

// indicators are the lights of Ironic's fake management interface.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/drivers/modules/fake.py#L316-L354
var indicators = []Indicator{
	{Component: "chassis", Name: "led-0", ReadOnly: true, States: []string{"off", "on"}},
	{Component: "system", Name: "led", States: []string{"blinking", "off", "on"}},
}

// Indicators lists the lights of a node, which are the same for every node.
func (s *Service) Indicators(caller Caller, ident string) ([]Indicator, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.visibleNode(caller, ident, "node:get_indicator_state"); err != nil {
		return nil, err
	}
	return indicators, nil
}

func splitIndicator(unique string) (name, component string, err error) {
	name, component, found := strings.Cut(unique, "@")
	if !found {
		return "", "", invalid(`Malformed indicator name "%s"`, unique)
	}
	return name, component, nil
}

// IndicatorState reads one light, named "light@component". It is always on.
func (s *Service) IndicatorState(caller Caller, ident, unique string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:get_indicator_state")
	if err != nil {
		return "", err
	}
	name, component, err := splitIndicator(unique)
	if err != nil {
		return "", err
	}
	if err := lock(node); err != nil {
		return "", err
	}
	if !slices.ContainsFunc(indicators, func(light Indicator) bool { return light.Component == component }) {
		return "", invalid("Invalid component %s specified.", component)
	}
	if !slices.ContainsFunc(indicators, func(light Indicator) bool {
		return light.Component == component && light.Name == name
	}) {
		return "", invalid("Invalid indicator %s specified.", name)
	}
	return "on", nil
}

// SetIndicatorState always fails, since the fake interface cannot set a light.
func (s *Service) SetIndicatorState(caller Caller, ident, unique string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:set_indicator_state")
	if err != nil {
		return err
	}
	if _, _, err := splitIndicator(unique); err != nil {
		return err
	}
	if err := lock(node); err != nil {
		return err
	}
	return unsupported("set_indicator_state")
}
