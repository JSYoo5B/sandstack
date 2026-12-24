package image

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const reservedNamespace = "os_glance"

var (
	disallowedCreateAttributes = []string{"direct_url", "self", "file", "schema", "stores"}
	readOnlyCreateAttributes   = []string{"created_at", "updated_at", "status", "checksum", "size", "virtual_size"}
	reservedProperties         = []string{"location", "deleted", "deleted_at"}
	errEncryptedVisibility     = errors.New("Encrypted images must be created with visibility set to private.")
	uuidLike                   = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
)

type reservedPropertyError struct{ name string }

func (e *reservedPropertyError) Error() string { return "Attribute '" + e.name + "' is reserved." }

func checkDisallowedAttributes(fields map[string]json.RawMessage) error {
	for _, name := range disallowedCreateAttributes {
		if _, found := fields[name]; found {
			return &imagePatchPermissionError{name: name, reason: "read-only"}
		}
	}
	return nil
}

// objectKeys returns the member names of a valid JSON object in request order.
func objectKeys(data []byte) []string {
	decoder := json.NewDecoder(bytes.NewReader(data))
	var keys []string
	if _, err := decoder.Token(); err != nil {
		return nil
	}
	for decoder.More() {
		token, err := decoder.Token()
		var value json.RawMessage
		if err != nil || decoder.Decode(&value) != nil {
			return keys
		}
		if key, ok := token.(string); ok && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// parseCreateProperties applies the schema to every custom property before the
// name checks, in the order Glance refuses them.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1546-L1590
func parseCreateProperties(names []string, fields map[string]json.RawMessage) (map[string]string, error) {
	properties := map[string]string{}
	for _, name := range names {
		value, err := decodeImageValue(fields[name])
		if err != nil {
			return nil, errImageCreate
		}
		if err := validateImageProperty(name, value); err != nil {
			return nil, err
		}
		text, _ := value.(string)
		properties[name] = text
	}
	for _, name := range names {
		if utf8.RuneCountInString(name) > maxImageTextLength {
			return nil, errors.New("Custom property should not be greater than 255 characters.")
		}
		if slices.Contains(reservedProperties, name) || strings.HasPrefix(name, reservedNamespace) {
			return nil, &reservedPropertyError{name: name}
		}
	}
	return properties, nil
}

// validateEncryption checks the image encryption properties.
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L146-L244
func validateEncryption(options app.CreateOptions) error {
	properties := options.Properties
	present := func(name string) bool { _, found := properties[name]; return found }
	mandatory := []string{"os_encrypt_format", "os_encrypt_key_id"}
	if options.ContainerFormat == "luks" {
		for _, name := range mandatory {
			if !present(name) {
				return errors.New("Encrypted image with container_format 'luks' is missing mandatory " +
					"encryption parameter '" + name + "'.")
			}
		}
	} else if !present(mandatory[0]) && !present(mandatory[1]) && !present("os_encrypt_key_deletion_policy") {
		if present("cinder_encryption_key_id") && options.Visibility != "private" {
			return errEncryptedVisibility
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
		return errors.New("Deprecated cinder_encryption_key_* properties may not be used together with " +
			"os_encrypt_* properties.")
	}
	for _, name := range mandatory {
		if !present(name) {
			return errors.New("Image encryption metadata was provided but incomplete: the mandatory " +
				"encryption parameter '" + name + "' is missing.")
		}
	}
	key := properties["os_encrypt_key_id"]
	hex := strings.ReplaceAll(strings.Trim(strings.NewReplacer("urn:", "", "uuid:", "").Replace(key), "{}"), "-", "")
	if !uuidLike.MatchString(hex) {
		return errors.New("The value of the os_encrypt_key_id property is not a valid UUID: " + key)
	}
	policy, found := properties["os_encrypt_key_deletion_policy"]
	if found && policy != "on_image_deletion" && policy != "do_not_delete" {
		return errors.New("Invalid value for property 'os_encrypt_key_deletion_policy'. " +
			"Must be one of: on_image_deletion, do_not_delete")
	}
	if format := properties["os_encrypt_format"]; format != "LUKSv1" {
		return errors.New("Invalid value for property 'os_encrypt_format'. Must be one of: LUKSv1")
	}
	formats := [2]string{options.ContainerFormat, options.DiskFormat}
	if formats != [2]string{"bare", "qcow2"} && formats != [2]string{"luks", "raw"} {
		quoted := func(value string) string {
			if value == "" {
				return "None"
			}
			return value
		}
		return errors.New("Invalid container_format and disk_format combination for encrypted image: ('" +
			quoted(options.ContainerFormat) + "', '" + quoted(options.DiskFormat) +
			"'). Must be one of: (bare, qcow2), (luks, raw), (luks, gpt)")
	}
	if options.Visibility != "private" {
		return errEncryptedVisibility
	}
	return nil
}
