package compute

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrMultiattachMicroversion = errors.New(
		"Multiattach volumes are only supported starting with compute API version 2.60.")
	ErrMultiattachShelved = errors.New(
		"Attaching multiattach volumes is not supported for shelved-offloaded instances.")
)

const multiattachSwapMessage = "Swapping multi-attach volumes with more than one read/write attachment " +
	"is not supported."

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5260-L5299
func (a *Attachments) checkVolumeNotAttached(volume volumedomain.Volume, serverID string) error {
	var servers []string
	for _, attachment := range volume.Attachments {
		if attachment.Compute() {
			servers = append(servers, attachment.ServerID)
		}
	}
	// A server keeps its mapping when Cinder loses the attachment.
	for _, id := range slices.Sorted(maps.Keys(a.compute.servers)) {
		if !slices.Contains(servers, id) &&
			a.compute.servers[id].orphans(a.volumes.OrphanedAttachments(id), volume.ID) {
			servers = append(servers, id)
		}
	}
	switch {
	case len(servers) == 0:
		return nil
	case !volume.Multiattach:
		return &InvalidVolumeError{Reason: fmt.Sprintf(
			"volume %s is already attached to instances: %s", volume.ID, strings.Join(servers, " "))}
	case slices.Contains(servers, serverID):
		return &InvalidVolumeError{Reason: fmt.Sprintf("volume %s already attached", volume.ID)}
	}
	return nil
}

func readWriteAttachments(volume volumedomain.Volume) int {
	count := 0
	for _, attachment := range volume.Attachments {
		readOnly := attachment.Mode == "ro" || attachment.Compute() && volume.AdminMetadata["readonly"] == "True"
		if !readOnly {
			count++
		}
	}
	return count
}
