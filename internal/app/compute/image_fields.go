package compute

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const instanceOwnerProperty = "instance_owner"

// ErrImageFieldType reports a property that the Image schema, which Nova's
// client checks before it sends the request, does not accept.
var ErrImageFieldType = errors.New("a property does not fit the image schema")

// ImageRefusedError carries the message of a request Glance answers with 403.
type ImageRefusedError struct{ Message string }

func (e *ImageRefusedError) Error() string { return e.Message }

// ImageActivationError refuses a volume-backed image in another disk format
// than raw.
type ImageActivationError struct{ DiskFormat string }

func (e *ImageActivationError) Error() string {
	return "Unable to force activate with disk_format=" + e.DiskFormat
}

var (
	imageFieldID       = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
	imageFieldStatuses = []string{
		"queued", "saving", "active", "killed", "deleted", "uploading", "importing", "pending_delete", "deactivated",
	}
	nonTextImageFields = []string{
		"protected", "os_hidden", "tags", "size", "virtual_size", "min_ram", "min_disk", "locations", "self",
	}
	imageFieldLengths    = map[string]int{"checksum": 32, "os_hash_algo": 64, "os_hash_value": 128}
	unsentImageFields    = []string{"name", "visibility", "backend"}
	hiddenImageFields    = []string{"os_hash_algo", "os_hash_value"}
	refusedImageFields   = []string{"direct_url", "file", "schema", "stores"}
	reservedImageFields  = []string{"deleted", "deleted_at"}
	immutableImageFields = []string{"created_at", "updated_at", "status", "checksum"}
)

// applyImageFields moves the properties named like a Glance image field to
// that field, because Nova sends both in one flat request. The snapshot's own
// name and visibility win over a property, and a property wins over the rest.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L856-L891
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L1301-L1334
// https://github.com/openstack/python-glanceclient/blob/616dbd4bba8b36100dae6e3307426376af814d2b/glanceclient/v2/images.py#L423-L436
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L1594-L1638
func applyImageFields(request ActionRequest, template *imagedomain.Image) error {
	properties := maps.Clone(template.Properties)
	template.Properties = properties
	template.ProjectID = request.actorProject()
	for _, name := range unsentImageFields {
		delete(properties, name)
	}
	for _, name := range []string{"kernel_id", "ramdisk_id"} {
		value, found := properties[name]
		if normalized := pythontext.Lower(pythontext.TrimSpace(value)); found && (normalized == "" || normalized == "none") {
			delete(properties, name)
		}
	}
	if !fitsImageSchema(properties) {
		return ErrImageFieldType
	}
	if err := refuseImageFields(properties); err != nil {
		return err
	}
	if owner, found := take(properties, "owner"); found && owner != template.ProjectID {
		if !request.Admin {
			return &ImageRefusedError{Message: "You are not permitted to create images owned by '" + owner + "'"}
		}
		template.ProjectID = owner
	}
	if name := firstPresent(properties, immutableImageFields); name != "" {
		return &ImageRefusedError{Message: "Attribute '" + name + "' is read-only."}
	}
	for _, name := range hiddenImageFields {
		delete(properties, name)
	}
	if id, found := take(properties, "id"); found {
		template.ID = id
	}
	if format, found := take(properties, "disk_format"); found {
		template.DiskFormat = format
	}
	if format, found := take(properties, "container_format"); found {
		template.ContainerFormat = format
	}
	return nil
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L2170-L2350
func fitsImageSchema(properties map[string]string) bool {
	if firstPresent(properties, nonTextImageFields) != "" {
		return false
	}
	accepts := func(name string, accepted func(string) bool) bool {
		value, found := properties[name]
		return !found || accepted(value)
	}
	oneOf := func(values []string) func(string) bool {
		return func(value string) bool { return slices.Contains(values, value) }
	}
	for name, limit := range imageFieldLengths {
		if utf8.RuneCountInString(properties[name]) > limit {
			return false
		}
	}
	return accepts("id", imageFieldID.MatchString) &&
		accepts("status", oneOf(imageFieldStatuses)) &&
		accepts("disk_format", oneOf(imagedomain.DiskFormats())) &&
		accepts("container_format", oneOf(imagedomain.ContainerFormats()))
}

func refuseImageFields(properties map[string]string) error {
	if name := firstPresent(properties, refusedImageFields); name != "" {
		return &ImageRefusedError{Message: "Attribute '" + name + "' is read-only."}
	}
	if name := firstPresent(properties, reservedImageFields); name != "" {
		return &ImageRefusedError{Message: "Attribute '" + name + "' is reserved."}
	}
	for _, name := range slices.Sorted(maps.Keys(properties)) {
		if strings.HasPrefix(name, nonInheritableImageNS) {
			return &ImageRefusedError{Message: "Attribute '" + name + "' is reserved."}
		}
	}
	return nil
}

func firstPresent(properties map[string]string, names []string) string {
	for _, name := range names {
		if _, found := properties[name]; found {
			return name
		}
	}
	return ""
}

func take(properties map[string]string, name string) (string, bool) {
	value, found := properties[name]
	delete(properties, name)
	return value, found
}
