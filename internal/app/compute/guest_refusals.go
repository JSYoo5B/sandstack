package compute

import (
	"cmp"
	"errors"
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	liveMigrationOperation = "live-migration"

	tpmVersion2    = "2.0"
	tpmBufferModel = "tpm-crb"

	userTPMSecret       = "user"
	hostTPMSecret       = "host"
	deploymentTPMSecret = "deployment"
)

var (
	tpmVersions = []string{"1.2", tpmVersion2}
	tpmModels   = []string{"tpm-tis", tpmBufferModel}
)

// UnsupportedOperationError refuses an action that the server's guest settings
// rule out.
type UnsupportedOperationError struct{ Message string }

func (e *UnsupportedOperationError) Error() string { return e.Message }

// hasTPM tells whether the settings of an existing server, whose metadata names
// no image, request an emulated TPM.
func (c guestConstraints) hasTPM() (bool, error) {
	c.image.name = nil
	enabled, err := c.requestsTPM()
	if errors.As(err, new(*guestSettingError)) {
		return false, ErrGuestSetting
	}
	return enabled, err
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2283-L2326
func (c guestConstraints) requestsTPM() (bool, error) {
	version, err := c.uniqueSetting("tpm_version", c.image.name)
	if err != nil || version == "" {
		return false, err
	}
	if err := allowSetting("TPM version", version, tpmVersions); err != nil {
		return false, err
	}
	model, err := c.uniqueSetting("tpm_model", c.image.name)
	if err != nil {
		return false, err
	}
	if model != "" {
		if err := allowSetting("TPM model", model, tpmModels); err != nil {
			return false, err
		}
	}
	if model == tpmBufferModel && version != tpmVersion2 {
		return false, &guestSettingError{message: "TPM model CRB is only valid with TPM version 2.0."}
	}
	return true, nil
}

func (c guestConstraints) tpmSecret() string {
	return cmp.Or(c.spec("tpm_secret_security"), userTPMSecret)
}

func (r *serverRecord) guest() guestConstraints {
	return newGuestConstraints(r.server.Flavor, r.server.ImageMeta)
}

// refuseTPM precedes the lock and state checks of the action.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L302-L318
func (r *serverRecord) refuseTPM(operation string) error {
	enabled, err := r.guest().hasTPM()
	if err != nil || !enabled {
		return err
	}
	return &UnsupportedOperationError{Message: fmt.Sprintf(
		"Operation '%s' not supported for vTPM-enabled instance (%s).", operation, r.server.ID)}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L255-L273
func (r *serverRecord) refuseMemoryEncryption(operation string) error {
	enabled, err := r.guest().memoryEncryption()
	if err != nil || !enabled {
		return err
	}
	return &UnsupportedOperationError{Message: fmt.Sprintf(
		"Operation '%s' not supported for mem encryption enabled instance (%s).", operation, r.server.ID)}
}

// refuseLiveMigration lets a vTPM server through only when the host keeps its
// TPM secret.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L276-L299
func (r *serverRecord) refuseLiveMigration() error {
	err := r.refuseTPM(liveMigrationOperation)
	kept := errors.As(err, new(*UnsupportedOperationError)) && r.guest().tpmSecret() == hostTPMSecret
	if err != nil && !kept {
		return err
	}
	return r.refuseMemoryEncryption(liveMigrationOperation)
}

// checkResizeTPM refuses a resize that would hand the TPM secret to another
// owner.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4393-L4425
func checkResizeTPM(current, requested guestConstraints) error {
	for _, guest := range []guestConstraints{current, requested} {
		if enabled, err := guest.hasTPM(); err != nil || !enabled {
			return err
		}
	}
	from, to := current.tpmSecret(), requested.tpmSecret()
	if from != to && (from == deploymentTPMSecret || to == deploymentTPMSecret) {
		return &UnsupportedOperationError{Message: "Resize between 'deployment' TPM secret security and other TPM " +
			"secret security modes is not supported."}
	}
	return nil
}

// refuseAccelerators covers the actions that Nova does not support for a
// flavor with a device profile.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L376-L396
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4486-L4491
func refuseAccelerators(flavor domain.InstanceFlavor) error {
	if flavor.ExtraSpecs["accel:device_profile"] == "" {
		return nil
	}
	return &UnsupportedOperationError{Message: "Feature not supported with instances that have accelerators."}
}
