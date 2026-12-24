package loadbalancer

import (
	"errors"
	"fmt"
)

// ErrorKind says why a request was refused, without naming a wire format.
type ErrorKind int

const (
	KindInvalid ErrorKind = iota
	KindForbidden
	KindNotFound
	KindConflict
	KindUnsupported
	KindDriver
	KindInternal
)

// Error is a refusal with the message Octavia gives for it.
type Error struct {
	Kind    ErrorKind
	Message string
}

func (e *Error) Error() string { return e.Message }

var (
	ErrLoadBalancerNotFound = errors.New("load balancer not found")
	ErrOperationNotPending  = errors.New("load balancer has no pending operation")
	ErrMemberNotFound       = errors.New("member not found")
	ErrMemberNotMonitored   = errors.New("member has no health monitor that checks it")
	ErrListenerNotFound     = errors.New("listener not found")
	ErrLoadBalancerBusy     = errors.New("load balancer is not active")
)

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/common/exceptions.py
func refuse(kind ErrorKind, format string, values ...any) error {
	return &Error{Kind: kind, Message: fmt.Sprintf(format, values...)}
}

func invalid(format string, values ...any) error {
	return refuse(KindInvalid, "Validation failure: "+format, values...)
}

func invalidOption(value any, option string) error {
	return refuse(KindInvalid, "%v is not a valid option for %s", value, option)
}

// missingColumn is the failure of a null in a column that must have a value,
// which Octavia passes on without its reason.
func missingColumn() error {
	return refuse(KindInternal, "Something unknown went wrong")
}

func notFound(resource, id string) error {
	return refuse(KindNotFound, "%s %s not found.", resource, id)
}

func subresourceNotFound(resource, id string) error {
	return refuse(KindInvalid, "%s %s not found.", resource, id)
}

func immutable(resource, id string) error {
	return refuse(KindConflict, "%s %s is immutable and cannot be updated.", resource, id)
}

func overQuota(resource string) error {
	return refuse(KindForbidden, "Quota has been met for resources: %s", resource)
}

func unsupported(message string) error {
	return refuse(KindUnsupported, "Provider '%s' does not support a requested option: %s", ProviderAmphora, message)
}

// driverError is what Octavia makes of an unexpected exception in a provider
// driver.
func driverError(provider, format string, values ...any) error {
	return refuse(KindDriver, "Provider '%s' reports error: %s", provider, fmt.Sprintf(format, values...))
}

func inUse(resource, id string) error {
	return refuse(KindConflict, "%s %s is in use and cannot be modified.", resource, id)
}

const (
	balancerResource = "Load Balancer"
	listenerResource = "Listener"
	poolResource     = "Pool"
	memberResource   = "Member"
	monitorResource  = "Health Monitor"
	l7PolicyResource = "L7 Policy"
	l7RuleResource   = "L7 Rule"
	quotaResource    = "Quotas"
)
