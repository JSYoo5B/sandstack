package baremetal

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

var (
	mediaDevices = []string{"disk", "cdrom", "floppy"}
	mediaSchemes = []string{"http", "https", "nfs", "cifs", "smb"}
	mediaSchema  = objectSchema{
		required: []string{"device_type", "image_url"},
		properties: map[string]property{
			"device_type":           {types: []string{"string"}, enum: mediaDevices},
			"image_url":             textField,
			"image_download_source": {types: []string{"string"}, enum: []string{"http", "local", "swift"}},
		},
	}
)

// urlScheme is the scheme that Python's urlparse finds.
func urlScheme(url string) string {
	scheme, _, found := strings.Cut(url, ":")
	scheme = strings.ToLower(scheme)
	const letters = "abcdefghijklmnopqrstuvwxyz"
	if !found || scheme == "" || !strings.Contains(letters, scheme[:1]) ||
		strings.Trim(scheme, letters+"0123456789+-.") != "" {
		return ""
	}
	return scheme
}

// AttachVirtualMedia records the failure of the fake management interface,
// which cannot attach media, as an asynchronous error. Ironic may fetch the
// image before it asks the driver. SandStack never does.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/manager.py
func (s *Service) AttachVirtualMedia(caller Caller, ident string, body any) error {
	if err := mediaSchema.check("vmedia", body); err != nil {
		return err
	}
	media := documentOf(body)
	image, _ := media["image_url"].(string)
	if scheme := urlScheme(image); !slices.Contains(mediaSchemes, scheme) {
		return invalid("Unsupported or missing URL scheme: %s", scheme)
	}
	device, _ := media["device_type"].(string)
	return s.failMedia(caller, ident, "node:vmedia:attach", func(node *domain.Node) string {
		return "Could not attach device " + device + " to node " + node.UUID + ": " +
			unsupported("attach_virtual_media").Error()
	})
}

// DetachVirtualMedia fails like AttachVirtualMedia. A nil list means every
// device.
func (s *Service) DetachVirtualMedia(caller Caller, ident string, devices []string) error {
	unknown := slices.DeleteFunc(slices.Clone(devices), func(device string) bool {
		return slices.Contains(mediaDevices, device)
	})
	if len(unknown) > 0 {
		return invalid("Invalid device type(s) %s (valid are %s)",
			strings.Join(unknown, ", "), strings.Join(mediaDevices, ", "))
	}
	shown := "None"
	if devices != nil {
		shown = Repr(devices)
	}
	return s.failMedia(caller, ident, "node:vmedia:detach", func(node *domain.Node) string {
		return "Could not detach device(s) " + shown + " from node " + node.UUID + ": " +
			unsupported("detach_virtual_media").Error()
	})
}

func (s *Service) failMedia(caller Caller, ident, action string, failure func(*domain.Node) string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.lockedNode(caller, ident, action)
	if err != nil {
		return err
	}
	node.LastError = failure(node)
	s.recordFor(caller.Credentials.UserID, node, "UNKNOWN", node.LastError, true)
	s.touch(node)
	return nil
}

// VirtualMedia is refused, since the fake management interface lacks it.
func (s *Service) VirtualMedia(caller Caller, ident string) error {
	if err := s.CheckNode(caller, ident, "node:vmedia:get"); err != nil {
		return err
	}
	return unsupported("get_virtual_media")
}
