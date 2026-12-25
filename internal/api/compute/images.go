package compute

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	apiimage "github.com/JSYoo5B/sandstack/internal/api/image"
	appimage "github.com/JSYoo5B/sandstack/internal/app/image"
	domainimage "github.com/JSYoo5B/sandstack/internal/domain/image"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	imageProxyRemovedMicroversion    = 36
	imageMetadataRemovedMicroversion = 39
	maxImageCollectionItems          = 1000
)

const imageUnavailableFault = unexpectedFaultPrefix + "<class 'glanceclient.exc.HTTPServiceUnavailable'>"

type imageBasicBody struct {
	ID    string      `json:"id"`
	Name  *string     `json:"name"`
	Links []imageLink `json:"links"`
}

type imageLink struct {
	Rel  string `json:"rel"`
	Type string `json:"type,omitempty"`
	Href string `json:"href"`
}

type imageDetailBody struct {
	imageBasicBody
	MinRAM     int            `json:"minRam"`
	MinDisk    int            `json:"minDisk"`
	Metadata   map[string]any `json:"metadata"`
	Created    string         `json:"created"`
	Updated    string         `json:"updated"`
	Status     string         `json:"status"`
	Progress   int            `json:"progress"`
	Size       int64          `json:"OS-EXT-IMG-SIZE:size"`
	Server     *resourceRef   `json:"server,omitempty"`
	DiskConfig string         `json:"OS-DCF:diskConfig,omitempty"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/images.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/image_metadata.py
func (h handler) registerImageProxy(router chi.Router, prefix string) {
	images := prefix + "/images"
	router.Get(images, h.withImageCaller(imageProxyRemovedMicroversion, h.listImagesBasic))
	router.Get(images+"/detail", h.withImageCaller(imageProxyRemovedMicroversion, h.listImagesDetailed))
	router.Get(images+"/{imageID}", h.withImageCaller(imageProxyRemovedMicroversion, h.showImage))
	router.Delete(images+"/{imageID}", h.withImageCaller(imageProxyRemovedMicroversion, h.deleteImage))
	metadata := images + "/{imageID}/metadata"
	router.Get(metadata, h.withImageCaller(imageMetadataRemovedMicroversion, h.listImageMetadata))
	router.Post(metadata, h.withImageBody(imageMetadataSchema, h.mergeImageMetadata))
	router.Put(metadata, h.withImageBody(imageMetadataSchema, h.replaceImageMetadata))
	item := metadata + "/{metadataKey}"
	router.Get(item, h.withImageCaller(imageMetadataRemovedMicroversion, h.showImageMetadatum))
	router.Put(item, h.withImageBody(imageMetadatumSchema, h.writeImageMetadatum))
	router.Delete(item, h.withImageCaller(imageMetadataRemovedMicroversion, h.deleteImageMetadatum))
}

var imageMetadataKey = anchoredPattern(`^[a-zA-Z0-9-_:. ]{1,255}$`, `^[a-zA-Z0-9_:. -]{1,255}$`)

var (
	imageMetadataItems = schema{
		typeRule("object"),
		patternPropertiesRule(imageMetadataKey,
			schema{typeRule("string"), maxLengthRule(255)}),
		closedPatternRule(imageMetadataKey),
	}
	// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/image_metadata.py#L18-L42
	imageMetadataSchema  = envelopeSchema("metadata", imageMetadataItems)
	imageMetadatumSchema = envelopeSchema("meta",
		append(slices.Clone(imageMetadataItems), minPropertiesRule(1), maxPropertiesRule(1)))
)

type imageCallerHandler func(http.ResponseWriter, *http.Request, requestScope, appimage.Caller)

func (h handler) withImageCaller(removed int, next imageCallerHandler) http.HandlerFunc {
	return h.withProject(func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		if scope.version.atLeast(removed) {
			writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
			return
		}
		next(w, r, scope, h.imageCaller(r))
	})
}

func (h handler) withImageBody(
	rules schema, next func(http.ResponseWriter, *http.Request, requestScope, appimage.Caller, pyValue),
) http.HandlerFunc {
	return h.withProject(func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		body, ok := readNovaBody(w, r, "image metadata")
		if !ok {
			return
		}
		if scope.version.atLeast(imageMetadataRemovedMicroversion) {
			writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
			return
		}
		if validateNovaBody(w, body, rules) {
			next(w, r, scope, h.imageCaller(r), body)
		}
	})
}

func (h handler) imageCaller(r *http.Request) appimage.Caller {
	context, _ := h.tokenContext(r.Header.Get("X-Auth-Token"))
	caller := appimage.Caller{
		UserID: context.UserID, UserDomainID: context.UserDomainID,
		ProjectID: context.ProjectID, ProjectDomainID: context.ProjectDomainID,
		DomainID: context.DomainID, System: context.System,
	}
	for _, role := range context.Roles {
		caller.Roles = append(caller.Roles, role.Name)
	}
	return caller
}

func writeImageError(w http.ResponseWriter, imageID string, err error) {
	var forbidden *appimage.ForbiddenError
	switch {
	case errors.Is(err, appimage.ErrImageNotFound), errors.Is(err, appimage.ErrImageConcealed):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Image not found.")
	case errors.As(err, &forbidden):
		writeFault(w, http.StatusForbidden, "forbidden", "Not authorized for image "+imageID+".")
	case errors.Is(err, appimage.ErrDetailUnavailable):
		writeFault(w, http.StatusInternalServerError, "computeFault", imageUnavailableFault)
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to access the image.")
	}
}

func (h handler) showImage(w http.ResponseWriter, r *http.Request, scope requestScope, caller appimage.Caller) {
	imageID := pathParam(r, "imageID")
	image, err := h.images.GetDetail(caller, imageID)
	if err != nil {
		writeImageError(w, imageID, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]imageDetailBody{"image": h.describeProxyImage(r, scope, image)})
}

func (h handler) deleteImage(w http.ResponseWriter, r *http.Request, _ requestScope, caller appimage.Caller) {
	imageID := pathParam(r, "imageID")
	err := h.images.DeleteImage(caller, imageID)
	var forbidden *appimage.ForbiddenError
	switch {
	case errors.Is(err, appimage.ErrImageProtected), errors.As(err, &forbidden):
		writeFault(w, http.StatusForbidden, "forbidden", "You are not allowed to delete the image.")
	case err != nil:
		writeImageError(w, imageID, err)
	default:
		writeEmpty(w, http.StatusNoContent)
	}
}

func (h handler) proxyImageLinks(r *http.Request, scope requestScope, imageID string) []imageLink {
	path := computeProjectPath(scope.pathProject) + "/images/" + url.PathEscape(imageID)
	return []imageLink{
		{Rel: "self", Href: h.endpointURL(r, Path+path)},
		{Rel: "bookmark", Href: h.endpointURL(r, computeRoot+path)},
		{
			Rel: "alternate", Type: "application/vnd.openstack.image",
			Href: h.endpointURL(r, apiimage.CatalogPath+"/images/"+url.PathEscape(imageID)),
		},
	}
}

func proxyImageName(image domainimage.Image) *string {
	if image.NameNull {
		return nil
	}
	return &image.Name
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/images.py
func (h handler) describeProxyImage(r *http.Request, scope requestScope, image domainimage.Image) imageDetailBody {
	body := imageDetailBody{
		imageBasicBody: imageBasicBody{
			ID: image.ID, Name: proxyImageName(image), Links: h.proxyImageLinks(r, scope, image.ID),
		},
		MinRAM:   image.MinRAMMiB,
		MinDisk:  image.MinDiskGiB,
		Metadata: proxyImageProperties(image.Properties),
		Created:  image.CreatedAt.UTC().Format(isoTimeLayout),
		Updated:  image.UpdatedAt.UTC().Format(isoTimeLayout),
		Status:   "UNKNOWN",
		Size:     image.Size,
	}
	switch image.Status() {
	case "active":
		body.Status, body.Progress = "ACTIVE", 100
	case "queued":
		body.Status, body.Progress = "SAVING", 25
	case "saving":
		body.Status, body.Progress = "SAVING", 50
	}
	if instance, ok := image.Properties["instance_uuid"]; ok {
		server := computeProjectPath(scope.pathProject) + "/servers/" + instance
		body.Server = &resourceRef{ID: instance, Links: []resourceLink{
			{Rel: "self", Href: h.endpointURL(r, Path+server)},
			{Rel: "bookmark", Href: h.endpointURL(r, computeRoot+server)},
		}}
	}
	if value, ok := image.Properties["auto_disk_config"]; ok {
		body.DiskConfig = "MANUAL"
		if enabled, _ := strictBoolean(value); enabled {
			body.DiskConfig = "AUTO"
		}
	}
	return body
}

func proxyImageProperties(properties map[string]string) map[string]any {
	decoded := make(map[string]any, len(properties))
	for key, value := range properties {
		decoded[key] = value
		if (key == "block_device_mapping" || key == "mappings") && json.Valid([]byte(value)) {
			decoded[key] = json.RawMessage(value)
		}
	}
	return decoded
}

func (h handler) listImagesBasic(
	w http.ResponseWriter, r *http.Request, scope requestScope, caller appimage.Caller,
) {
	h.listImages(w, r, scope, caller, false)
}

func (h handler) listImagesDetailed(
	w http.ResponseWriter, r *http.Request, scope requestScope, caller appimage.Caller,
) {
	h.listImages(w, r, scope, caller, true)
}

func (h handler) listImages(
	w http.ResponseWriter, r *http.Request, scope requestScope, caller appimage.Caller, detailed bool,
) {
	query := webob.Query(r.URL.RawQuery)
	if fault := checkQuerySchema(r, proxyImageListQuery); fault != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", fault)
		return
	}
	options, limit, fault := proxyImageListOptions(query)
	if fault != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", fault)
		return
	}
	page, err := h.images.GetListPage(caller, options)
	var forbidden *appimage.ForbiddenError
	switch {
	case errors.As(err, &forbidden):
		writeFault(w, http.StatusForbidden, "forbidden", forbidden.Error())
		return
	case errors.Is(err, appimage.ErrImageNotFound), errors.Is(err, appimage.ErrImageMarkerForbidden):
		writeFault(w, http.StatusBadRequest, "badRequest", "Marker "+*options.Marker+" could not be found")
		return
	case errors.Is(err, appimage.ErrListUnavailable):
		writeFault(w, http.StatusInternalServerError, "computeFault", imageUnavailableFault)
		return
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to list images.")
		return
	}

	collection := "images"
	images := make([]any, len(page.Images))
	for i, image := range page.Images {
		if detailed {
			images[i] = h.describeProxyImage(r, scope, image)
			continue
		}
		images[i] = imageBasicBody{
			ID: image.ID, Name: proxyImageName(image), Links: h.proxyImageLinks(r, scope, image.ID),
		}
	}
	if detailed {
		collection = "images/detail"
	}
	response := map[string]any{"images": images}
	if limit > 0 && len(page.Images) == min(limit, maxImageCollectionItems) {
		next := nextLinkQuery(query, page.Images[len(page.Images)-1].ID, proxyImageQueryNames(query)...)
		path := Path + computeProjectPath(scope.pathProject) + "/" + collection
		response["images_links"] = []resourceLink{{Rel: "next", Href: h.endpointURL(r, path) + "?" + next.Encode()}}
	}
	writeJSON(w, http.StatusOK, response)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/parameter_types.py#L222-L227
var positiveIntegerParameter = schema{
	typeRule("integer", "string"),
	patternRule(anchoredPattern("^[0-9]*$", `^[0-9]*$`)),
	minimumRule(1, "1"),
	minLengthRule(1),
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/schemas/images.py#L27-L55
var proxyImageListQuery = schema{propertiesRule(
	property{"limit", multiParam(positiveIntegerParameter)},
	property{"page_size", multiParam(positiveIntegerParameter)},
	property{"offset", multiParam(positiveIntegerParameter)},
)}

func proxyImageQueryNames(query url.Values) []string {
	names := []string{
		"name", "status", "changes-since", "server", "type", "minRam", "minDisk", "limit", "page_size", "offset",
	}
	for name := range query {
		if strings.HasPrefix(name, "property-") {
			names = append(names, name)
		}
	}
	return names
}

var positiveIntegerText = regexp.MustCompile(`^[0-9]*$`)

// proxyImageListOptions turns a Nova image query into the Image service list
// that Nova asks for. The returned limit decides the next link.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/images.py#L45-L76
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/image/glance.py#L774-L813
func proxyImageListOptions(query url.Values) (appimage.PageOptions, int, string) {
	forwarded := url.Values{}
	properties := map[string]string{}
	var minRAM, minDisk *int
	for name, values := range query {
		value := values[len(values)-1]
		filter := ""
		switch name {
		case "name", "status":
			filter = name
		case "changes-since":
			filter, value = "updated_at", "gte:"+value
		case "server":
			filter = "instance_uuid"
			if parts := strings.Split(value, "/"); len(parts) > 1 {
				value = parts[len(parts)-1]
			}
		case "type":
			filter = "image_type"
		case "minRam", "minDisk":
			canonical, valid := integers.Parse(value)
			number, err := strconv.Atoi(canonical)
			if !valid || err != nil {
				return appimage.PageOptions{}, 0, "Invalid input received: " + name + " must be an integer"
			}
			if name == "minRam" {
				minRAM = &number
			} else {
				minDisk = &number
			}
			continue
		default:
			if !strings.HasPrefix(name, "property-") {
				continue
			}
			filter = strings.TrimLeft(name, "property-")
		}
		if name == "status" {
			value = strings.ToLower(value)
		}
		switch filter {
		case "name", "status", "updated_at", "created_at", "owner", "container_format", "disk_format",
			"protected", "visibility", "os_hidden", "member_status", "id", "tag", "size_min", "size_max":
			forwarded.Set(filter, value)
		default:
			properties[filter] = value
		}
	}

	var limit int
	if values, ok := query["limit"]; ok {
		parsed, fault := parseServerListLimit(values[len(values)-1])
		if fault != "" {
			return appimage.PageOptions{}, 0, fault
		}
		limit = parsed
	}
	if values, ok := query["marker"]; ok {
		forwarded.Set("marker", values[len(values)-1])
	}
	options, err := apiimage.ParseListOptions(forwarded)
	if err != nil {
		return appimage.PageOptions{}, 0, err.Error()
	}
	options.Limit = -1
	if limit > 0 {
		options.Limit = limit
	}
	if len(properties) > 0 {
		options.Filter.Properties = properties
	}
	options.Filter.MinRAMMiB, options.Filter.MinDiskGiB = minRAM, minDisk
	if _, ok := query["limit"]; !ok {
		limit = maxImageCollectionItems
	}
	return options, limit, ""
}

func integerQueryFault(query url.Values, names ...string) string {
	for _, name := range names {
		for _, value := range query[name] {
			rule := "does not match '^[0-9]*$'"
			if positiveIntegerText.MatchString(value) {
				if value != "" {
					continue
				}
				rule = "should be non-empty"
			}
			return "Invalid input for query parameters " + name + ". Value: " + value +
				". " + pythonRepr(value) + " " + rule
		}
	}
	return ""
}

func (h handler) readImageProperties(
	w http.ResponseWriter, r *http.Request, caller appimage.Caller,
) (map[string]string, bool) {
	imageID := pathParam(r, "imageID")
	image, err := h.images.GetDetail(caller, imageID)
	if err != nil {
		writeImageError(w, imageID, err)
		return nil, false
	}
	if image.Properties == nil {
		return map[string]string{}, true
	}
	return image.Properties, true
}

func (h handler) saveImageProperties(
	w http.ResponseWriter, r *http.Request, scope requestScope, caller appimage.Caller,
	properties map[string]string, items int,
) bool {
	if !h.service.AllowsImageMetadata(scope.projectID, scope.userID, items) {
		writeFault(w, http.StatusForbidden, "forbidden", "Image metadata limit exceeded")
		return false
	}
	imageID := pathParam(r, "imageID")
	if _, err := h.images.ReplaceProperties(caller, imageID, properties); err != nil {
		writeImageError(w, imageID, err)
		return false
	}
	return true
}

func (h handler) listImageMetadata(
	w http.ResponseWriter, r *http.Request, _ requestScope, caller appimage.Caller,
) {
	if refuseUndeclaredQuery(w, r) {
		return
	}
	if properties, ok := h.readImageProperties(w, r, caller); ok {
		writeJSON(w, http.StatusOK, map[string]any{"metadata": proxyImageProperties(properties)})
	}
}

func (h handler) showImageMetadatum(
	w http.ResponseWriter, r *http.Request, _ requestScope, caller appimage.Caller,
) {
	if refuseUndeclaredQuery(w, r) {
		return
	}
	properties, ok := h.readImageProperties(w, r, caller)
	if !ok {
		return
	}
	key := pathParam(r, "metadataKey")
	value, found := proxyImageProperties(properties)[key]
	if !found {
		writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"meta": map[string]any{key: value}})
}

func metadataStrings(value pyValue) map[string]string {
	items := make(map[string]string, len(value.keys))
	for _, key := range value.keys {
		items[key] = value.fields[key].text
	}
	return items
}

func (h handler) mergeImageMetadata(
	w http.ResponseWriter, r *http.Request, scope requestScope, caller appimage.Caller, body pyValue,
) {
	properties, ok := h.readImageProperties(w, r, caller)
	if !ok {
		return
	}
	for key, value := range metadataStrings(body.fields["metadata"]) {
		properties[key] = value
	}
	if h.saveImageProperties(w, r, scope, caller, properties, len(properties)) {
		writeJSON(w, http.StatusOK, map[string]any{"metadata": proxyImageProperties(properties)})
	}
}

func (h handler) replaceImageMetadata(
	w http.ResponseWriter, r *http.Request, scope requestScope, caller appimage.Caller, body pyValue,
) {
	if _, ok := h.readImageProperties(w, r, caller); !ok {
		return
	}
	properties := metadataStrings(body.fields["metadata"])
	if h.saveImageProperties(w, r, scope, caller, properties, len(properties)) {
		writeJSON(w, http.StatusOK, map[string]any{"metadata": properties})
	}
}

func (h handler) writeImageMetadatum(
	w http.ResponseWriter, r *http.Request, scope requestScope, caller appimage.Caller, body pyValue,
) {
	key := pathParam(r, "metadataKey")
	meta := metadataStrings(body.fields["meta"])
	value, found := meta[key]
	if !found {
		writeFault(w, http.StatusBadRequest, "badRequest", "Request body and URI mismatch")
		return
	}
	properties, ok := h.readImageProperties(w, r, caller)
	if !ok {
		return
	}
	properties[key] = value
	if h.saveImageProperties(w, r, scope, caller, properties, len(properties)) {
		writeJSON(w, http.StatusOK, map[string]any{"meta": meta})
	}
}

func (h handler) deleteImageMetadatum(
	w http.ResponseWriter, r *http.Request, scope requestScope, caller appimage.Caller,
) {
	properties, ok := h.readImageProperties(w, r, caller)
	if !ok {
		return
	}
	key := pathParam(r, "metadataKey")
	if _, found := properties[key]; !found {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Invalid metadata key")
		return
	}
	delete(properties, key)
	if h.saveImageProperties(w, r, scope, caller, properties, 0) {
		writeEmpty(w, http.StatusNoContent)
	}
}
