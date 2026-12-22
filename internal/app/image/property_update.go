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
)

type PropertyChange struct {
	Operation PropertyOperation
	Name      string
	Value     string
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

// Only additions of new keys trigger Glance's property count check. Existing
// os_glance-prefixed service properties do not count toward the quota.
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/quota/__init__.py#L101-L120
func applyPropertyChange(properties map[string]string, change PropertyChange) (map[string]string, error) {
	_, exists := properties[change.Name]
	switch change.Operation {
	case PropertyAdd:
		if !exists {
			attempted := countedProperties(properties)
			if !strings.HasPrefix(change.Name, "os_glance") {
				attempted++
			}
			if attempted > MaxImageProperties {
				return nil, &PropertyQuotaError{Attempted: attempted, Maximum: MaxImageProperties}
			}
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

func countedProperties(properties map[string]string) int {
	count := 0
	for name := range properties {
		if !strings.HasPrefix(name, "os_glance") {
			count++
		}
	}
	return count
}
