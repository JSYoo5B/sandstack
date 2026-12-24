package image

import (
	"regexp"
	"strings"
)

var uuidLike = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

// EncryptionError refuses the encryption properties of a new image.
type EncryptionError struct{ message string }

func (e *EncryptionError) Error() string { return e.message }

func encryptionError(message string) error { return &EncryptionError{message} }

// CheckEncryption checks the image encryption properties, which Glance reads
// before any other create check.
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L146-L244
func CheckEncryption(options CreateOptions) error {
	properties := options.Properties
	present := func(name string) bool { _, found := properties[name]; return found }
	mandatory := []string{"os_encrypt_format", "os_encrypt_key_id"}
	if options.ContainerFormat == "luks" {
		for _, name := range mandatory {
			if !present(name) {
				return encryptionError("Encrypted image with container_format 'luks' is missing mandatory " +
					"encryption parameter '" + name + "'.")
			}
		}
	} else if !present(mandatory[0]) && !present(mandatory[1]) && !present("os_encrypt_key_deletion_policy") {
		if present("cinder_encryption_key_id") && options.Visibility != "private" {
			return encryptionError("Encrypted images must be created with visibility set to private.")
		}
		return nil
	}
	hasPrefix := func(prefix string) bool {
		for name := range properties {
			if strings.HasPrefix(name, prefix) {
				return true
			}
		}
		return false
	}
	if hasPrefix("os_encrypt_") && hasPrefix("cinder_encryption_key_") {
		return encryptionError("Deprecated cinder_encryption_key_* properties may not be used together with " +
			"os_encrypt_* properties.")
	}
	for _, name := range mandatory {
		if !present(name) {
			return encryptionError("Image encryption metadata was provided but incomplete: the mandatory " +
				"encryption parameter '" + name + "' is missing.")
		}
	}
	key := properties["os_encrypt_key_id"]
	hex := strings.ReplaceAll(strings.Trim(strings.NewReplacer("urn:", "", "uuid:", "").Replace(key), "{}"), "-", "")
	if !uuidLike.MatchString(hex) {
		return encryptionError("The value of the os_encrypt_key_id property is not a valid UUID: " + key)
	}
	policy, found := properties["os_encrypt_key_deletion_policy"]
	if found && policy != "on_image_deletion" && policy != "do_not_delete" {
		return encryptionError("Invalid value for property 'os_encrypt_key_deletion_policy'. " +
			"Must be one of: on_image_deletion, do_not_delete")
	}
	if format := properties["os_encrypt_format"]; format != "LUKSv1" {
		return encryptionError("Invalid value for property 'os_encrypt_format'. Must be one of: LUKSv1")
	}
	formats := [2]string{options.ContainerFormat, options.DiskFormat}
	if formats != [2]string{"bare", "qcow2"} && formats != [2]string{"luks", "raw"} {
		quoted := func(value string) string {
			if value == "" {
				return "None"
			}
			return value
		}
		return encryptionError("Invalid container_format and disk_format combination for encrypted image: ('" +
			quoted(options.ContainerFormat) + "', '" + quoted(options.DiskFormat) +
			"'). Must be one of: (bare, qcow2), (luks, raw), (luks, gpt)")
	}
	if options.Visibility != "private" {
		return encryptionError("Encrypted images must be created with visibility set to private.")
	}
	return nil
}
