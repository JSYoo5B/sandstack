package compute

import (
	"cmp"
	"slices"
	"strings"
)

const (
	defaultMemoryEncryption = "amd-sev"
	encryptedFirmware       = "uefi"
	encryptedMachine        = "q35"
	tdxMemoryEncryption     = "intel-tdx"
)

var (
	memoryEncryptionModels = []string{defaultMemoryEncryption, "amd-sev-es", "amd-sev-snp", tdxMemoryEncryption}
	// statelessEncryption are the models that need stateless firmware.
	statelessEncryption = []string{"amd-sev-snp", tdxMemoryEncryption}
	diskEncryptions     = []string{"plain", "luks", "luksv2"}
)

// memoryEncryption tells whether the guest's memory is encrypted and refuses
// settings that rule it out.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1397-L1546
func (c guestConstraints) memoryEncryption() (bool, error) {
	flavor, image := c.flags("mem_encryption")
	byFlavor, byImage := flavor != nil && *flavor, image != nil && *image
	if !byFlavor && !byImage {
		return false, nil
	}
	imageID, imageName := cmp.Or(c.image.id, "<no-id>"), "None"
	if c.image.name != nil {
		imageName = *c.image.name
	}
	if flavor != nil && image != nil && *flavor != *image {
		return false, refuseConstraint("Flavor %s has hw:mem_encryption extra spec explicitly set to %s, conflicting "+
			"with image %s which has hw_mem_encryption property explicitly set to %s",
			c.flavor.Name, c.spec("mem_encryption"), imageName, pythonBool(*image))
	}
	flavorModel, inFlavor := c.flavor.ExtraSpecs["hw:mem_encryption_model"]
	imageModel, inImage := c.properties["hw_mem_encryption_model"]
	if inFlavor && inImage && flavorModel != imageModel {
		return false, refuseConstraint("Flavor %s has hw:mem_encryption_model extra spec explicitly set to %s, "+
			"conflicting with image %s which has hw_mem_encryption_model property explicitly set to %s",
			c.flavor.Name, flavorModel, imageName, imageModel)
	}
	model := cmp.Or(imageModel, flavorModel, defaultMemoryEncryption)
	if !slices.Contains(memoryEncryptionModels, model) {
		return false, ErrGuestSetting
	}

	var requesters []string
	if byFlavor {
		requesters = append(requesters, "hw:mem_encryption extra spec in "+c.flavor.Name+" flavor")
	}
	if byImage {
		requesters = append(requesters, "hw_mem_encryption property of image "+imageID)
	}
	if c.property("firmware_type") != encryptedFirmware {
		return false, refuseConstraint("Memory encryption is requested by %s but the image metadata doesn't have the "+
			"'hw_firmware_type' property set to '%s'", strings.Join(requesters, " and "), encryptedFirmware)
	}
	if machine, ok := c.properties["hw_machine_type"]; ok && !strings.Contains(machine, encryptedMachine) {
		return false, refuseConstraint("Machine type '%s' is not compatible with image %s (%s): %s type is required "+
			"for %s to work", machine, imageName, imageID, encryptedMachine, model)
	}
	if slices.Contains(statelessEncryption, model) && !boolFromString(c.property("firmware_stateless")) {
		return false, refuseConstraint("The %s memory encryption model requires stateless firmware but the image "+
			"metadata doesn't have the 'hw_firmware_stateless' property set to True", model)
	}
	if model == tdxMemoryEncryption && c.property("video_model") != "none" {
		return false, refuseConstraint("The %s memory encryption model is incompatible with an attached video device. "+
			"Set the 'hw_video_model' image property to 'none' to disable it", model)
	}
	return true, nil
}

// checkEphemeralEncryption follows the check that Nova makes before it marks
// the local disks of a new server as encrypted.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L1678-L1712
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L3094-L3161
func (c guestConstraints) checkEphemeralEncryption(imageName *string) error {
	flavor, image := c.flags("ephemeral_encryption")
	if flavor != nil && image != nil && *flavor != *image {
		if imageName == nil {
			return ErrImageNameMissing
		}
		return refuseConstraint("Flavor %s has hw:ephemeral_encryption extra spec explicitly set to %s, conflicting "+
			"with image %s which has hw_eph_encryption property explicitly set to %s",
			c.flavor.Name, c.spec("ephemeral_encryption"), *imageName, pythonBool(*image))
	}
	if (flavor == nil || !*flavor) && (image == nil || !*image) {
		return nil
	}
	format, err := c.uniqueSetting("ephemeral_encryption_format", imageName)
	if err == nil && format != "" && !slices.Contains(diskEncryptions, format) {
		return ErrGuestSetting
	}
	return err
}
