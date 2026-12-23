package image

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const maxImageCreateBody = 64 * 1024

var (
	errImageCreate  = errors.New("expected an image object with supported attributes")
	errImageServer  = errors.New("The server has either erred or is incapable of performing the requested operation.")
	errImageMinimum = errors.New("image capacity minimums must be nonnegative integers")
)

func (h handler) createImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageCreateBody))
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		writeError(w, r, "The image create request is too large.", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		writeError(w, r, "Unable to read the image create request.", http.StatusBadRequest)
		return
	}
	options, err := parseImageCreate(data)
	var permission *imagePatchPermissionError
	var reserved *reservedPropertyError
	switch {
	case errors.Is(err, errImageServer):
		writeError(w, r, err.Error(), http.StatusInternalServerError)
		return
	case errors.As(err, &permission):
		writeError(w, r, err.Error(), http.StatusForbidden)
		return
	case errors.As(err, &reserved):
		writeErrorDetail(w, r, accessDenied, err.Error(), http.StatusForbidden)
		return
	case err != nil:
		writeError(w, r, err.Error(), http.StatusBadRequest)
		return
	}

	image, err := h.service.CreateImage(caller, options)
	var ownerForbidden *app.OwnerCreateForbiddenError
	var quota *app.PropertyQuotaError
	var tagLimit *app.TagLimitError
	var exists *app.ImageExistsError
	switch {
	case options.FactoryRefusal != nil && errors.Is(err, options.FactoryRefusal):
		writeError(w, r, err.Error(), http.StatusForbidden)
	case options.MinimumRefusal != nil && errors.Is(err, options.MinimumRefusal):
		writeError(w, r, err.Error(), http.StatusBadRequest)
	case errors.As(err, &quota), errors.As(err, &tagLimit):
		writeError(w, r, err.Error(), http.StatusRequestEntityTooLarge)
	case errors.As(err, &exists):
		writeError(w, r, err.Error(), http.StatusConflict)
	case errors.As(err, &ownerForbidden):
		writeErrorDetail(w, r, accessDenied, err.Error(), http.StatusForbidden)
	case writePolicyError(w, r, err):
	case err != nil:
		writeError(w, r, "Unable to create the image.", http.StatusInternalServerError)
	default:
		body := describeImage(image)
		w.Header().Set("Location", h.endpointURL(r, body.Self))
		w.Header().Set(importMethodsHeader, strings.Join(app.ImportMethods(), ","))
		writeJSON(w, http.StatusCreated, body)
	}
}

func parseImageCreate(data []byte) (app.CreateOptions, error) {
	body, err := decodeImageBody(data)
	if err != nil {
		return app.CreateOptions{}, err
	}
	if items, ok := body.([]any); ok {
		for _, name := range disallowedCreateAttributes {
			if slices.Contains(items, any(name)) {
				return app.CreateOptions{}, &imagePatchPermissionError{name: name, reason: "read-only"}
			}
		}
		return app.CreateOptions{}, errImageServer
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return app.CreateOptions{}, errImageCreate
	}
	if err := checkDisallowedAttributes(fields); err != nil {
		return app.CreateOptions{}, err
	}
	keys := objectKeys(data)
	if err := checkCreateSchema(keys, fields); err != nil {
		return app.CreateOptions{}, err
	}
	options := app.CreateOptions{NameNull: true}
	var custom []string
	for _, field := range keys {
		raw := fields[field]
		switch field {
		case "protected", "os_hidden":
			value, err := parseImageBoolean(raw, field)
			if err != nil {
				return app.CreateOptions{}, err
			}
			if field == "protected" {
				options.Protected = *value
			} else {
				options.Hidden = *value
			}
			continue
		case "min_disk", "min_ram":
			continue
		case "owner":
			owner, err := parseImageOwner(raw)
			if err != nil {
				return app.CreateOptions{}, err
			}
			options.Owner = owner
			continue
		case "container_format", "disk_format":
			format, err := parseImageFormat(raw, field)
			if err != nil {
				return app.CreateOptions{}, err
			}
			if format != nil && field == "container_format" {
				options.ContainerFormat = *format
			} else if format != nil {
				options.DiskFormat = *format
			}
			continue
		case "name", "visibility", "id", "tags":
			if err := readCreateAttribute(field, raw, &options); err != nil {
				return app.CreateOptions{}, err
			}
			continue
		case "os_hash_algo", "os_hash_value":
			continue
		default:
			if !slices.Contains(readOnlyCreateAttributes, field) && field != "locations" {
				custom = append(custom, field)
			}
			continue
		}
	}
	if err := parseCreateMinimums(fields, &options); err != nil {
		return app.CreateOptions{}, err
	}
	properties, err := parseCreateProperties(custom, fields)
	if err != nil {
		return app.CreateOptions{}, err
	}
	options.Properties = properties
	for name := range properties {
		if string(bytes.TrimSpace(fields[name])) == "null" {
			if options.NullProperties == nil {
				options.NullProperties = map[string]bool{}
			}
			options.NullProperties[name] = true
		}
	}
	if err := validateEncryption(options); err != nil {
		return app.CreateOptions{}, err
	}
	options.FactoryRefusal = factoryRefusal(fields)
	return options, nil
}

// factoryRefusal is the attribute Glance's image factory rejects, which it
// does only after the policy check.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/domain/__init__.py#L48-L80
func factoryRefusal(fields map[string]json.RawMessage) error {
	for _, name := range readOnlyCreateAttributes {
		if _, found := fields[name]; found {
			return &imagePatchPermissionError{name: name, reason: "read-only"}
		}
	}
	if _, found := fields["locations"]; found {
		return &imagePatchPermissionError{name: "locations", reason: "reserved"}
	}
	return nil
}

func parseCreateMinimums(fields map[string]json.RawMessage, options *app.CreateOptions) error {
	for _, field := range []string{"min_disk", "min_ram"} {
		raw, found := fields[field]
		if !found {
			continue
		}
		value, err := decodeImageValue(raw)
		if err != nil {
			return errImageCreate
		}
		minimum, err := parseImageMinimumUpdate(raw, field)
		switch {
		case errors.Is(err, errImageMinimum):
			return err
		case err != nil:
			if number, ok := value.(json.Number); !ok || !integralNumber(number) {
				return errImageMinimum
			}
			if options.MinimumRefusal == nil {
				options.MinimumRefusal = err
			}
		case field == "min_disk":
			options.MinDiskGiB = *minimum
		default:
			options.MinRAMMiB = *minimum
		}
	}
	return nil
}

func integralNumber(number json.Number) bool {
	value, err := number.Float64()
	return err == nil && math.Trunc(value) == value
}

// checkCreateSchema reports the refusal Glance's schema validator prefers: the
// shallowest one, taking base attributes in schema order, then custom ones.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/schema.py#L39-L45
func checkCreateSchema(keys []string, fields map[string]json.RawMessage) error {
	declared := imageSchemaPropertyNames()
	names := slices.Clone(declared)
	for _, key := range keys {
		if !slices.Contains(declared, key) {
			names = append(names, key)
		}
	}
	var tags any
	for _, name := range names {
		raw, found := fields[name]
		if !found {
			continue
		}
		value, err := decodeImageValue(raw)
		if err != nil {
			return errImageCreate
		}
		switch name {
		case "tags":
			if _, ok := value.([]any); ok {
				tags = value
				continue
			}
			_, err = imageTagList(value)
			return err
		case "min_disk", "min_ram":
			if number, ok := value.(json.Number); ok && integralNumber(number) {
				continue
			}
		}
		if err := validateImageProperty(name, value); err != nil {
			return err
		}
	}
	if tags == nil {
		return nil
	}
	_, err := imageTagList(tags)
	return err
}

func readCreateAttribute(name string, raw json.RawMessage, options *app.CreateOptions) error {
	value, err := decodeImageValue(raw)
	if err != nil {
		return errImageCreate
	}
	text, isText := value.(string)
	switch name {
	case "id":
		options.ID = text
	case "name":
		options.Name, options.NameNull = text, !isText
	case "visibility":
		options.Visibility = text
	case "tags":
		options.Tags, err = imageTagList(value)
	}
	return err
}
