package image

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

const (
	metadefNamespacesPath = Path + "/metadefs/namespaces"
	metadefTimeLayout     = "2006-01-02T15:04:05Z"
	metadefUnavailable    = "Unable to serve the metadata definition request."
)

func registerMetadefNamespaces(router chi.Router, h handler) {
	router.Get(metadefNamespacesPath, h.withProject(h.listMetadefNamespaces))
	router.Post(metadefNamespacesPath, h.withProject(h.createMetadefNamespace))
	resource := metadefNamespacesPath + "/{namespace}"
	router.Get(resource, h.withProject(rejectBody(h.showMetadefNamespace)))
	router.Put(resource, h.withProject(h.updateMetadefNamespace))
	router.Delete(resource, h.withProject(rejectBody(h.deleteMetadefNamespace)))
	router.Get(Path+"/schemas/metadefs/namespace", h.withProject(rejectBody(showSchema(metadefNamespaceSchema))))
	router.Get(Path+"/schemas/metadefs/namespaces",
		h.withProject(rejectBody(showSchema(metadefNamespaceListSchema))))
	registerMetadefResourceTypes(router, h)
	registerMetadefProperties(router, h)
	registerMetadefObjects(router, h)
	registerMetadefTags(router, h)
}

type metadefNamespaceBody struct {
	Namespace    string  `json:"namespace"`
	DisplayName  *string `json:"display_name,omitempty"`
	Description  *string `json:"description,omitempty"`
	Visibility   string  `json:"visibility"`
	Protected    bool    `json:"protected"`
	Owner        string  `json:"owner"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
	Self         string  `json:"self"`
	Schema       string  `json:"schema"`
	Associations any     `json:"resource_type_associations,omitempty"`
	Properties   any     `json:"properties,omitempty"`
	Objects      any     `json:"objects,omitempty"`
	Tags         any     `json:"tags,omitempty"`
}

func describeMetadefNamespace(namespace domain.MetadefNamespace) metadefNamespaceBody {
	body := metadefNamespaceBody{
		Namespace:   namespace.Namespace,
		DisplayName: namespace.DisplayName,
		Description: namespace.Description,
		Visibility:  namespace.Visibility,
		Protected:   namespace.Protected,
		Owner:       namespace.Owner,
		CreatedAt:   namespace.CreatedAt.UTC().Format(metadefTimeLayout),
		UpdatedAt:   namespace.UpdatedAt.UTC().Format(metadefTimeLayout),
		Self:        apiLink(metadefNamespacesPath) + "/" + namespace.Namespace,
		Schema:      apiLink(Path + "/schemas/metadefs/namespace"),
	}
	if len(namespace.Associations) != 0 {
		body.Associations = describeAssociations(namespace.Associations)
	}
	return body
}

func writeMetadefError(w http.ResponseWriter, r *http.Request, err error) {
	var refusal *app.MetadefError
	if writePolicyError(w, r, err) {
		return
	}
	if !errors.As(err, &refusal) {
		writeError(w, r, metadefUnavailable, http.StatusInternalServerError)
		return
	}
	status := map[app.MetadefErrorKind]int{
		app.MetadefNotFound:    http.StatusNotFound,
		app.MetadefForbidden:   http.StatusForbidden,
		app.MetadefConflict:    http.StatusConflict,
		app.MetadefInvalid:     http.StatusBadRequest,
		app.MetadefUnavailable: http.StatusInternalServerError,
	}[refusal.Kind]
	writeError(w, r, refusal.Message, status)
}

func (h handler) listMetadefNamespaces(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	query, status, message := parseMetadefNamespaceQuery(r.URL.RawQuery)
	if status != 0 {
		writeError(w, r, message, status)
		return
	}
	page, err := h.service.ListMetadefNamespaces(caller, query)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	links := newListLinkQuery(r.URL.RawQuery)
	response := struct {
		Namespaces []metadefNamespaceBody `json:"namespaces"`
		First      string                 `json:"first"`
		Next       string                 `json:"next,omitempty"`
		Schema     string                 `json:"schema"`
	}{
		Namespaces: make([]metadefNamespaceBody, len(page.Namespaces)),
		First:      apiLink(metadefNamespacesPath),
		Schema:     apiLink(Path + "/schemas/metadefs/namespaces"),
	}
	if encoded := links.encode(""); encoded != "" {
		response.First += "?" + encoded
	}
	if page.NextMarker != "" {
		response.Next = apiLink(metadefNamespacesPath) + "?" + links.encode(page.NextMarker)
	}
	for i, namespace := range page.Namespaces {
		response.Namespaces[i] = describeMetadefNamespace(namespace)
	}
	writeJSON(w, http.StatusOK, response)
}

func parseMetadefNamespaceQuery(raw string) (app.MetadefNamespaceQuery, int, string) {
	query := app.MetadefNamespaceQuery{Limit: defaultImagePageLimit, SortKey: "created_at", SortDir: "desc"}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return query, http.StatusBadRequest, "The namespace list query is malformed."
	}
	if values.Has("limit") {
		text, ok := integers.Parse(values.Get("limit"))
		if !ok {
			return query, http.StatusInternalServerError, "Unable to list the metadata definition namespaces."
		}
		limit, err := strconv.Atoi(text)
		if err != nil {
			limit = maxImagePageLimit
			if strings.HasPrefix(text, "-") {
				limit = -1
			}
		}
		query.Limit = min(limit, maxImagePageLimit)
	}
	if values.Has("sort_dir") {
		query.SortDir = values.Get("sort_dir")
	}
	if query.SortDir != "asc" && query.SortDir != "desc" {
		return query, http.StatusBadRequest, "Invalid sort direction: " + query.SortDir
	}
	if visibility := values["visibility"]; len(visibility) != 0 {
		last := visibility[len(visibility)-1]
		if last != "" && last != domain.VisibilityPublic && last != domain.VisibilityPrivate {
			return query, http.StatusBadRequest, "Invalid visibility value: " + last
		}
		query.Visibility = &visibility[0]
	}
	if query.Limit < 0 {
		return query, http.StatusBadRequest, "limit param must be positive"
	}
	if values.Has("sort_key") {
		query.SortKey = values.Get("sort_key")
	}
	if values.Has("marker") {
		marker := values.Get("marker")
		query.Marker = &marker
	}
	if types := values["resource_types"]; len(types) != 0 {
		query.ResourceTypes = strings.Split(types[len(types)-1], ",")
	}
	return query, 0, ""
}

func (h handler) showMetadefNamespace(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, r, "The namespace query is malformed.", http.StatusBadRequest)
		return
	}
	if visibility := values["visibility"]; len(visibility) != 0 {
		last := visibility[len(visibility)-1]
		if last != "" && last != domain.VisibilityPublic && last != domain.VisibilityPrivate {
			writeError(w, r, "Invalid visibility value: "+last, http.StatusBadRequest)
			return
		}
	}
	name, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	namespace, err := h.service.GetMetadefNamespace(caller, name)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	if len(values) != 0 && !values.Has("resource_type") {
		writeError(w, r, "Unable to show the metadata definition namespace.", http.StatusInternalServerError)
		return
	}
	body := describeMetadefNamespace(namespace)
	if len(namespace.Properties) != 0 {
		body.Properties = describeProperties(namespace.Properties, resourceTypePrefix(namespace, values))
	}
	if len(namespace.Objects) != 0 {
		body.Objects = describeNamespaceObjects(namespace, resourceTypePrefix(namespace, values))
	}
	if len(namespace.Tags) != 0 {
		body.Tags = newestTagNames(namespace.Tags)
	}
	writeJSON(w, http.StatusOK, body)
}

func describeNamespaceObjects(namespace domain.MetadefNamespace, prefix string) []map[string]any {
	bodies := make([]map[string]any, len(namespace.Objects))
	for i, object := range namespace.Objects {
		bodies[i] = describeObject(namespace.Namespace, object)
		if prefix == "" {
			continue
		}
		bodies[i]["properties"] = describeProperties(object.Properties, prefix)
		required := []string{}
		for _, name := range object.Required {
			required = append(required, prefix+name)
		}
		bodies[i]["required"] = required
	}
	return bodies
}

func newestTagNames(tags []domain.MetadefTag) []metadefTagName {
	newest := slices.Clone(tags)
	slices.SortFunc(newest, func(a, b domain.MetadefTag) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	return tagNames(newest)
}

func resourceTypePrefix(namespace domain.MetadefNamespace, values url.Values) string {
	types := values["resource_type"]
	if len(types) == 0 {
		return ""
	}
	for _, association := range namespace.Associations {
		if association.Name == types[len(types)-1] && association.Prefix != nil {
			return *association.Prefix
		}
	}
	return ""
}

func metadefNamespaceName(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := pathParam(r, "namespace")
	if strings.Contains(name, "/") {
		writeError(w, r, resourceNotFound, http.StatusNotFound)
		return "", false
	}
	return name, true
}

func (h handler) createMetadefNamespace(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	input, ok := readMetadefNamespace(w, r)
	if !ok {
		return
	}
	namespace, err := h.service.CreateMetadefNamespace(caller, input.fields, input.content)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	body := describeMetadefNamespace(namespace)
	if input.echo != nil {
		body.Associations = input.echo
	}
	if input.properties != nil {
		body.Properties = input.properties
	}
	if input.objects != nil {
		body.Objects = input.objects
	}
	if input.tags != nil {
		body.Tags = input.tags
	}
	w.Header().Set("Location", h.endpointURL(r, body.Self))
	writeJSON(w, http.StatusCreated, body)
}

func (h handler) updateMetadefNamespace(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	input, ok := readMetadefNamespace(w, r)
	if !ok {
		return
	}
	name, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	namespace, err := h.service.UpdateMetadefNamespace(caller, name, input.fields)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, describeMetadefNamespace(namespace))
}

func (h handler) deleteMetadefNamespace(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	name, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	if err := h.service.DeleteMetadefNamespace(caller, name); err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeNoContent(w)
}

type metadefNamespaceInput struct {
	fields     app.MetadefNamespaceFields
	content    app.MetadefContent
	echo       []map[string]any
	properties map[string]map[string]any
	objects    []map[string]any
	tags       []map[string]any
}

func readMetadefBody(
	w http.ResponseWriter, r *http.Request, readOnly []string,
) ([]byte, map[string]any, bool) {
	refuse := func(message string, status int) ([]byte, map[string]any, bool) {
		writeError(w, r, message, status)
		return nil, nil, false
	}
	if r.ContentLength == 0 {
		return refuse("Body expected in request.", http.StatusBadRequest)
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageCreateBody))
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		return refuse("The metadata definition request is too large.", http.StatusRequestEntityTooLarge)
	}
	var body any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err != nil || !utf8.Valid(data) || !json.Valid(data) || decoder.Decode(&body) != nil {
		return refuse("Malformed JSON in request body.", http.StatusBadRequest)
	}
	object, isObject := body.(map[string]any)
	list, isList := body.([]any)
	if !isObject && !isList {
		return refuse("Unexpected body type. Expected list/dict.", http.StatusBadRequest)
	}
	for _, key := range readOnly {
		_, present := object[key]
		for _, item := range list {
			present = present || item == key
		}
		if present {
			return refuse("Attribute '"+key+"' is read-only.", http.StatusForbidden)
		}
	}
	if isList {
		return refuse(metadefUnavailable, http.StatusInternalServerError)
	}
	return data, object, true
}

func textMember(object map[string]any, key string) *string {
	if value, ok := object[key].(string); ok {
		return &value
	}
	return nil
}

func readMetadefNamespace(w http.ResponseWriter, r *http.Request) (metadefNamespaceInput, bool) {
	var input metadefNamespaceInput
	refuse := func(message string, status int) (metadefNamespaceInput, bool) {
		writeError(w, r, message, status)
		return input, false
	}
	data, object, ok := readMetadefBody(w, r, []string{"self", "schema", "created_at", "updated_at"})
	if !ok {
		return input, false
	}
	if err := validateMetadef(metadefNamespaceSchema, object); err != nil {
		return refuse(err.Error(), http.StatusBadRequest)
	}
	input.fields = app.MetadefNamespaceFields{
		Namespace:   object["namespace"].(string),
		DisplayName: textMember(object, "display_name"),
		Description: textMember(object, "description"),
		Visibility:  textMember(object, "visibility"),
		Owner:       textMember(object, "owner"),
	}
	if protected, ok := object["protected"].(bool); ok {
		input.fields.Protected = &protected
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil {
		return refuse("Malformed JSON in request body.", http.StatusBadRequest)
	}
	if tags, present := object["tags"].([]any); present {
		input.tags = []map[string]any{}
		for _, item := range tags {
			tag := item.(map[string]any)
			name, ok := convertTag(tag)
			if !ok {
				return refuse(metadefUnavailable, http.StatusInternalServerError)
			}
			input.tags = append(input.tags, tag)
			input.content.Tags = append(input.content.Tags, name)
		}
	}
	if objects, present := object["objects"].([]any); present {
		var members []json.RawMessage
		if json.Unmarshal(raw["objects"], &members) != nil {
			return refuse("Malformed JSON in request body.", http.StatusBadRequest)
		}
		input.objects = []map[string]any{}
		for i, item := range objects {
			fields, echo, ok := convertObject(item.(map[string]any), members[i])
			if !ok {
				return refuse(metadefUnavailable, http.StatusInternalServerError)
			}
			input.objects = append(input.objects, echo)
			input.content.Objects = append(input.content.Objects, fields)
		}
	}
	associations, present := object["resource_type_associations"].([]any)
	if present {
		input.echo = []map[string]any{}
	}
	for _, item := range associations {
		association := item.(map[string]any)
		if !modelledAssociation(association) {
			return refuse(metadefUnavailable, http.StatusInternalServerError)
		}
		input.echo = append(input.echo, association)
		input.content.Associations = append(input.content.Associations, associationFields(association))
	}
	if properties, present := object["properties"].(map[string]any); present {
		input.properties = map[string]map[string]any{}
		for _, name := range orderedMembers(raw["properties"]) {
			fields, ok := convertProperty(properties[name].(map[string]any))
			if !ok {
				return refuse(metadefUnavailable, http.StatusInternalServerError)
			}
			fields.Name = name
			input.properties[name] = fields.Schema
			input.content.Properties = append(input.content.Properties, fields)
		}
	}
	return input, true
}
