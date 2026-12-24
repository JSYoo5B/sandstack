package placement

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrNotFound              = errors.New("placement resource not found")
	ErrResourceClassNotFound = fmt.Errorf("resource class: %w", ErrNotFound)
	ErrTraitNotFound         = fmt.Errorf("trait: %w", ErrNotFound)
	ErrInventoryNotFound     = fmt.Errorf("inventory: %w", ErrNotFound)

	ErrInvalidInventory = errors.New("inventory does not allow the request")
	ErrInvalidCapacity  = fmt.Errorf("reserved amount: %w", ErrInvalidInventory)
	ErrInventoryInUse   = fmt.Errorf("in use: %w", ErrInvalidInventory)

	ErrProviderGeneration = errors.New("resource provider generation conflict")
	ErrConsumerGeneration = errors.New("consumer generation conflict")

	ErrProviderExists      = errors.New("resource provider exists")
	ErrProviderAction      = errors.New("resource provider change refused")
	ErrProviderInUse       = errors.New("resource provider has allocations")
	ErrProviderHasChildren = errors.New("resource provider has child providers")
	ErrInventoryExists     = errors.New("inventory exists")

	// ErrUnknownProvider refuses a request body that names a missing provider.
	ErrUnknownProvider = errors.New("request names an unknown resource provider")
	// ErrReshapedProviderNotFound refuses a reshape of a missing provider.
	ErrReshapedProviderNotFound = errors.New("request reshapes an unknown resource provider")

	ErrResourceClassExists   = errors.New("resource class exists")
	ErrResourceClassStandard = errors.New("standard resource class")
	ErrResourceClassInUse    = errors.New("resource class in use")
	ErrTraitStandard         = errors.New("standard trait")
	ErrTraitInUse            = errors.New("trait in use")
)

// Error carries the text of the exception that Placement raises for a kind of
// failure. The API adds what its handler says around it.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/exception.py
type Error struct {
	Kind    error
	Message string
}

func (e *Error) Error() string { return e.Message }

func (e *Error) Unwrap() error { return e.Kind }

func failure(kind error, format string, args ...any) error {
	return &Error{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

func providerNotFound(uuid string) error {
	return failure(ErrNotFound, "No resource provider with uuid %s found", uuid)
}

func resourceClassNotFound(name string) error {
	return failure(ErrResourceClassNotFound, "No such resource class %s.", name)
}

func traitNotFound(name string) error {
	return failure(ErrTraitNotFound, "No such trait(s): %s.", name)
}

func inventoryInUse(classes []string, providerUUID string) error {
	return failure(ErrInventoryInUse, "Inventory for '%s' on resource provider '%s' in use.",
		strings.Join(classes, ", "), providerUUID)
}

func providerAction(action, reason string) error {
	return failure(ErrProviderAction, "Object action %s failed because: %s", action, reason)
}
