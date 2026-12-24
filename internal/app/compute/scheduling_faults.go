package compute

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var (
	secureBootPolicies = []string{"required", "disabled", "optional"}
	physAddressModes   = []string{"passthrough", "emulate"}
)

// guestSettingError is a value that Nova finds unknown once it schedules the
// server.
type guestSettingError struct{ message string }

func (e *guestSettingError) Error() string { return e.message }

func allowSetting(kind, value string, allowed []string) error {
	if slices.Contains(allowed, value) {
		return nil
	}
	return &guestSettingError{message: fmt.Sprintf("Invalid %s '%s'. Allowed values: %s.",
		kind, value, strings.Join(allowed, ", "))}
}

// schedulingFault returns the fault of settings that Nova's API accepts and its
// scheduler refuses. The conductor records the exception as it is, so its own
// code replaces the one of a missing host.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/request_filter.py#L450-L511
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/utils.py#L185-L203
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L80-L127
func (c guestConstraints) schedulingFault() *domain.Fault {
	err := c.checkScheduling()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrImageNameMissing):
		return &domain.Fault{
			Code: http.StatusInternalServerError, Message: "NotImplementedError", Exception: "NotImplementedError",
		}
	case errors.As(err, new(*guestSettingError)):
		return &domain.Fault{Code: http.StatusBadRequest, Message: err.Error()}
	}
	return &domain.Fault{
		Code: http.StatusInternalServerError, Message: err.Error(), Exception: "FlavorImageConflict",
	}
}

func (c guestConstraints) checkScheduling() error {
	model, err := c.uniqueSetting("sound_model", c.image.name)
	if err != nil {
		return err
	}
	if model != "" {
		if err := allowSetting("sound device model", model, soundModels); err != nil {
			return err
		}
	}
	if _, err := c.requestsTPM(); err != nil {
		return err
	}
	policy, err := c.uniquePrefixed("os", "secure_boot", c.image.name)
	if err != nil {
		return err
	}
	if policy != "" {
		if err := allowSetting("secure boot policy", policy, secureBootPolicies); err != nil {
			return err
		}
	}
	mode, err := c.uniqueSetting("maxphysaddr_mode", c.image.name)
	if err != nil || mode == "" {
		return err
	}
	return allowSetting("Maxphyaddr mode", mode, physAddressModes)
}
