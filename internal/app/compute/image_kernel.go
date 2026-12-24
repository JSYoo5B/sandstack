package compute

import domain "github.com/JSYoo5B/sandstack/internal/domain/compute"

// KernelImages returns the kernel and ramdisk image IDs a server boots with,
// or empty strings without them.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L608-L651
func KernelImages(meta *domain.ImageMeta) (kernelID, ramdiskID string) {
	if meta == nil || meta.Properties["kernel_id"] == "nokernel" {
		return "", ""
	}
	return meta.Properties["kernel_id"], meta.Properties["ramdisk_id"]
}

func (s *Servers) checkKernelAndRamdisk(projectID string, meta *domain.ImageMeta) error {
	kernelID, ramdiskID := KernelImages(meta)
	for _, imageID := range []string{kernelID, ramdiskID} {
		if imageID == "" {
			continue
		}
		if _, err := s.images.Get(projectID, imageID); err != nil {
			return createError(ErrImageNotFound, "Can not find requested image")
		}
	}
	return nil
}
