package compute

import (
	"testing"

	"github.com/stretchr/testify/assert"

	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5438-L5470
func TestSwapCountsOnlyReadWriteAttachments(t *testing.T) {
	volume := volumedomain.Volume{Attachments: []volumedomain.Attachment{
		{ServerID: "first"},
		{ServerID: "second"},
		{Managed: true, Mode: "ro"},
	}}

	all := readWriteAttachments(volume)
	volume.AdminMetadata = map[string]string{"readonly": "True"}
	readOnly := readWriteAttachments(volume)

	assert.Equal(t, 2, all)
	assert.Zero(t, readOnly)
}
