package network

import (
	"errors"
	"strconv"
)

var ErrUnsupportedPortRevisionConstraint = errors.New("port revision constraint is unsupported for this update profile")
var ErrPortRevisionConstraintFailed = errors.New("port revision constraint failed")

type PortRevisionConstraintError struct {
	Expected string
	Current  int
}

func (e *PortRevisionConstraintError) Error() string { return ErrPortRevisionConstraintFailed.Error() }
func (e *PortRevisionConstraintError) Unwrap() error { return ErrPortRevisionConstraintFailed }

func validatePortRevisionConstraintProfile(changes PortUpdate) error {
	if changes.ExpectedRevision == nil {
		return nil
	}
	if changes.FixedIPs != nil ||
		(changes.Name == nil && changes.Description == nil && changes.AdminStateUp == nil && changes.MACAddress == nil &&
			changes.DeviceID == nil && changes.DeviceOwner == nil) {
		return ErrUnsupportedPortRevisionConstraint
	}
	return nil
}

// Expected is already a canonical, unbounded decimal integer. Comparing its
// text avoids adding an artificial machine-integer bound to client revisions.
func checkPortRevisionConstraint(current int, expected *string) error {
	if expected != nil && *expected != strconv.Itoa(current) {
		return &PortRevisionConstraintError{Expected: *expected, Current: current}
	}
	return nil
}
