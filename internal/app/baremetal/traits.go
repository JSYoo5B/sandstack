package baremetal

import (
	"regexp"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

const maximumTraits = 50

var customTrait = regexp.MustCompile(`^CUSTOM_[A-Z0-9_]+$`)

// traitRefusal checks one trait name against os-traits and the custom pattern.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/utils.py
func traitRefusal(value any) string {
	if message := (property{types: []string{"string"}, minLength: 1, maxLength: 255}).refusal(value); message != "" {
		return message
	}
	name, _ := value.(string)
	if standardTraits[name] || customTrait.MatchString(name) {
		return ""
	}
	return Repr(name) + " is not valid under any of the given schemas. Possible root cause: " +
		Repr(name) + " does not match '^CUSTOM_[A-Z0-9_]+$'"
}

// Traits lists the traits of a node.
func (s *Service) Traits(caller Caller, ident string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:traits:list")
	if err != nil {
		return nil, err
	}
	return append([]string{}, node.Traits...), nil
}

// PutTraits adds the trait of the path, or replaces every trait with those of
// the body.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/node.py
func (s *Service) PutTraits(caller Caller, ident, trait string, body any) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if trait != "" {
		if message := traitRefusal(trait); message != "" {
			return invalid("Schema error for trait: %s", message)
		}
	}
	if body != nil {
		schema := objectSchema{properties: map[string]property{
			"traits": {types: []string{"array"}, check: refuseTraits},
		}}
		if err := schema.check("body", body); err != nil {
			return err
		}
	}
	node, err := s.visibleNode(caller, ident, "node:traits:set")
	if err != nil {
		return err
	}
	replacement, replaces := documentOf(body)["traits"].([]any)
	if (trait != "") == replaces {
		return invalid("A single node trait may be added via PUT /v1/nodes/<node identifier>/traits/<trait> with " +
			"no body, or all node traits may be replaced via PUT /v1/nodes/<node identifier>/traits with the list " +
			"of traits specified in the request body.")
	}
	if trait != "" && len(documentOf(body)) > 0 {
		return invalid("No body should be provided when adding a trait")
	}
	if err := lock(node); err != nil {
		return err
	}
	if trait != "" {
		return s.storeTraits(node, append(slices.Clone(node.Traits), trait))
	}
	return s.storeTraits(node, textList(replacement))
}

func refuseTraits(value any) string {
	items, _ := value.([]any)
	for _, item := range slices.Backward(items) {
		if message := traitRefusal(item); message != "" {
			return message
		}
	}
	return ""
}

func textList(value any) []string {
	items, _ := value.([]any)
	names := make([]string, 0, len(items))
	for _, item := range items {
		if name, ok := item.(string); ok {
			names = append(names, name)
		}
	}
	return names
}

func (s *Service) storeTraits(node *domain.Node, names []string) error {
	slices.Sort(names)
	names = slices.Compact(names)
	if len(names) > maximumTraits {
		return invalid("Could not modify traits for node %s as it would exceed the maximum number of traits "+
			"per node (%d vs. %d)", node.UUID, len(names), maximumTraits)
	}
	node.Traits = names
	s.touch(node)
	return nil
}

// RemoveTrait removes one trait, or all of them when trait is empty.
func (s *Service) RemoveTrait(caller Caller, ident, trait string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.lockedNode(caller, ident, "node:traits:delete")
	if err != nil {
		return err
	}
	if trait != "" && !slices.Contains(node.Traits, trait) {
		return refuse(KindNotFound, "Node %s doesn't have a trait '%s'", node.UUID, trait)
	}
	node.Traits = slices.DeleteFunc(node.Traits, func(name string) bool { return trait == "" || name == trait })
	s.touch(node)
	return nil
}

func (s *Service) lockedNode(caller Caller, ident, action string) (*domain.Node, error) {
	node, err := s.visibleNode(caller, ident, action)
	if err != nil {
		return nil, err
	}
	return node, lock(node)
}

// missingTraits are the instance traits that a node lacks.
func missingTraits(node *domain.Node, wanted []string) []string {
	var missing []string
	for _, trait := range wanted {
		if !slices.Contains(node.Traits, trait) {
			missing = append(missing, trait)
		}
	}
	slices.Sort(missing)
	return slices.Compact(missing)
}

func checkInstanceTraits(node *domain.Node) string {
	switch value := node.InstanceInfo["traits"].(type) {
	case nil:
		return ""
	case []any:
		var names []string
		for _, item := range value {
			name, ok := item.(string)
			if !ok {
				return "Error parsing traits from Node " + node.UUID +
					" instance_info field. A list of strings is expected."
			}
			names = append(names, name)
		}
		if missing := missingTraits(node, names); len(missing) > 0 {
			return "Cannot specify instance traits that are not also set on the node. Node " + node.UUID +
				" is missing traits " + strings.Join(missing, ", ")
		}
		return ""
	default:
		return "Error parsing traits from Node " + node.UUID + " instance_info field. A list of strings is expected."
	}
}
