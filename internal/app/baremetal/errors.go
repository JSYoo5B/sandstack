package baremetal

import (
	"errors"
	"fmt"
)

// Kind is the class of an Ironic exception, which decides its HTTP status.
type Kind int

const (
	KindInvalid Kind = iota
	KindForbidden
	KindNotFound
	KindNotAcceptable
	KindConflict
	KindInternal
)

// Error is a refusal in the terms of ironic.common.exception.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/exception.py
type Error struct {
	Kind    Kind
	Message string
}

func (e *Error) Error() string { return e.Message }

// ErrOperationNotPending reports that a control found nothing to finish.
var ErrOperationNotPending = errors.New("the node has no pending operation that can reach the outcome")

func refuse(kind Kind, format string, args ...any) error {
	message := format
	if len(args) > 0 {
		message = fmt.Sprintf(format, args...)
	}
	return &Error{Kind: kind, Message: message}
}

func invalid(format string, args ...any) error    { return refuse(KindInvalid, format, args...) }
func conflict(format string, args ...any) error   { return refuse(KindConflict, format, args...) }
func notAllowed(format string, args ...any) error { return refuse(KindNotAcceptable, format, args...) }

var errNotAcceptable = &Error{Kind: KindNotAcceptable, Message: "Request not acceptable."}

func nodeNotFound(ident string) error {
	return refuse(KindNotFound, "Node %s could not be found.", ident)
}

// IsNotFound reports whether an error says that a resource does not exist.
func IsNotFound(err error) bool {
	var refusal *Error
	return errors.As(err, &refusal) && refusal.Kind == KindNotFound
}

// Unsupported is the refusal of an operation that the driver lacks.
func unsupported(extension string) error {
	return invalid("Driver %s does not support %s (disabled or not implemented).", DriverName, extension)
}

func kindOf(err error) Kind {
	var refusal *Error
	if errors.As(err, &refusal) {
		return refusal.Kind
	}
	return KindInternal
}
