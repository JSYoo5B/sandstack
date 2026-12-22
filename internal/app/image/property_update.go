package image

import (
	"fmt"
	"maps"
	"strings"
)

const MaxImageProperties = 128

type PropertyOperation uint8

const (
	PropertyAdd PropertyOperation = iota
	PropertyReplace
	PropertyRemove
	// PropertyCreate refuses a present key.
	PropertyCreate
)

type PropertyChange struct {
	Operation PropertyOperation
	Name      string
	Value     string
	Null      bool
}

type PropertyNotFoundError struct {
	Name string
}

func (e *PropertyNotFoundError) Error() string {
	return fmt.Sprintf("Property %s does not exist.", e.Name)
}

type PropertyQuotaError struct {
	Attempted int
	Maximum   int
}

func (e *PropertyQuotaError) Error() string {
	return fmt.Sprintf(
		"The limit has been exceeded on the number of allowed image properties. Attempted: %d, Maximum: %d",
		e.Attempted, e.Maximum,
	)
}

type PropertyPresentError struct {
	Name string
}

func (e *PropertyPresentError) Error() string {
	return fmt.Sprintf("Property %s already present.", e.Name)
}

func applyPropertyChange(properties map[string]string, change PropertyChange) (map[string]string, error) {
	_, exists := properties[change.Name]
	switch change.Operation {
	case PropertyAdd:
	case PropertyCreate:
		if exists {
			return nil, &PropertyPresentError{Name: change.Name}
		}
	case PropertyReplace, PropertyRemove:
		if !exists {
			return nil, &PropertyNotFoundError{Name: change.Name}
		}
	default:
		return nil, fmt.Errorf("invalid image property operation: %d", change.Operation)
	}
	updated := maps.Clone(properties)
	if change.Operation == PropertyRemove {
		delete(updated, change.Name)
	} else {
		if updated == nil {
			updated = make(map[string]string)
		}
		updated[change.Name] = change.Value
	}
	return updated, nil
}

func markNull(nulls map[string]bool, change PropertyChange) map[string]bool {
	updated := maps.Clone(nulls)
	delete(updated, change.Name)
	if change.Null && change.Operation != PropertyRemove {
		if updated == nil {
			updated = make(map[string]bool)
		}
		updated[change.Name] = true
	}
	return updated
}

// checkAddedProperties counts the properties only when an update adds a key.
// os_glance-prefixed service properties do not count toward the quota.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/quota/__init__.py#L101-L120
func checkAddedProperties(before, after map[string]string) error {
	for name := range after {
		if _, present := before[name]; present {
			continue
		}
		if attempted := countedProperties(after); attempted > MaxImageProperties {
			return &PropertyQuotaError{Attempted: attempted, Maximum: MaxImageProperties}
		}
		return nil
	}
	return nil
}

func countedProperties(properties map[string]string) int {
	count := 0
	for name := range properties {
		if !strings.HasPrefix(name, "os_glance") {
			count++
		}
	}
	return count
}
