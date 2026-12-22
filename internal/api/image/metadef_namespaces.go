package image

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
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
}

type metadefNamespaceBody struct {
	Namespace    string          `json:"namespace"`
	DisplayName  *string         `json:"display_name,omitempty"`
	Description  *string         `json:"description,omitempty"`
	Visibility   string          `json:"visibility"`
	Protected    bool            `json:"protected"`
	Owner        string          `json:"owner"`
	CreatedAt    string          `json:"created_at"`
	UpdatedAt    string          `json:"updated_at"`
	Self         string          `json:"self"`
	Schema       string          `json:"schema"`
	Associations json.RawMessage `json:"resource_type_associations,omitempty"`
	Properties   json.RawMessage `json:"properties,omitempty"`
	Objects      json.RawMessage `json:"objects,omitempty"`
	Tags         json.RawMessage `json:"tags,omitempty"`
}

func describeMetadefNamespace(namespace domain.MetadefNamespace) metadefNamespaceBody {
	return metadefNamespaceBody{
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
}

func writeMetadefError(w http.ResponseWriter, r *http.Request, err error) {
	var refusal *app.MetadefError
	if writePolicyError(w, r, err) {
		return
	}
	if !errors.As(err, &refusal) {
		writeError(w, r, "Unable to serve the metadata definition request.", http.StatusInternalServerError)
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
	query.ResourceTypes = values.Has("resource_types")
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
	writeJSON(w, http.StatusOK, describeMetadefNamespace(namespace))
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
	namespace, err := h.service.CreateMetadefNamespace(caller, input.fields, input.nested())
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	body := describeMetadefNamespace(namespace)
	body.Associations = input.contents["resource_type_associations"]
	body.Properties = input.contents["properties"]
	body.Objects = input.contents["objects"]
	body.Tags = input.contents["tags"]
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
	fields   app.MetadefNamespaceFields
	contents map[string]json.RawMessage
}

func (i metadefNamespaceInput) nested() bool {
	for _, content := range i.contents {
		var compact bytes.Buffer
		if json.Compact(&compact, content) != nil || compact.String() != "[]" && compact.String() != "{}" {
			return true
		}
	}
	return false
}

func readMetadefNamespace(w http.ResponseWriter, r *http.Request) (metadefNamespaceInput, bool) {
	input := metadefNamespaceInput{contents: map[string]json.RawMessage{}}
	refuse := func(message string, status int) (metadefNamespaceInput, bool) {
		writeError(w, r, message, status)
		return input, false
	}
	if r.ContentLength == 0 {
		return refuse("Body expected in request.", http.StatusBadRequest)
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageCreateBody))
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		return refuse("The namespace request is too large.", http.StatusRequestEntityTooLarge)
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
	for _, key := range []string{"self", "schema", "created_at", "updated_at"} {
		_, present := object[key]
		for _, item := range list {
			present = present || item == key
		}
		if present {
			return refuse("Attribute '"+key+"' is read-only.", http.StatusForbidden)
		}
	}
	if isList {
		return refuse("Unable to serve the metadata definition request.", http.StatusInternalServerError)
	}
	if err := validateMetadefNamespace(object); err != nil {
		return refuse(err.Error(), http.StatusBadRequest)
	}

	text := func(key string) *string {
		if value, ok := object[key].(string); ok {
			return &value
		}
		return nil
	}
	input.fields = app.MetadefNamespaceFields{
		Namespace:   object["namespace"].(string),
		DisplayName: text("display_name"),
		Description: text("description"),
		Visibility:  text("visibility"),
		Owner:       text("owner"),
	}
	if protected, ok := object["protected"].(bool); ok {
		input.fields.Protected = &protected
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil {
		return refuse("Malformed JSON in request body.", http.StatusBadRequest)
	}
	for _, key := range []string{"resource_type_associations", "properties", "objects", "tags"} {
		if content, present := raw[key]; present {
			input.contents[key] = content
		}
	}
	return input, true
}
