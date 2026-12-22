package image

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

func registerMetadefObjects(router chi.Router, h handler) {
	collection := metadefNamespacesPath + "/{namespace}/objects"
	router.Get(collection, h.withProject(h.listMetadefObjects))
	router.Post(collection, h.withProject(h.createMetadefObject))
	router.Delete(collection, h.withProject(h.deleteMetadefObjects))
	resource := collection + "/{object}"
	router.Get(resource, h.withProject(rejectBody(h.showMetadefObject)))
	router.Put(resource, h.withProject(h.updateMetadefObject))
	router.Delete(resource, h.withProject(rejectBody(h.deleteMetadefObject)))
	router.Get(Path+"/schemas/metadefs/object", h.withProject(rejectBody(showSchema(metadefObjectSchema))))
	router.Get(Path+"/schemas/metadefs/objects",
		h.withProject(rejectBody(showSchema(metadefObjectListSchema))))
}

func describeObject(namespace string, object domain.MetadefObject) map[string]any {
	body := map[string]any{
		"required":   append([]string{}, object.Required...),
		"properties": describeProperties(object.Properties, ""),
	}
	if object.Description != nil {
		body["description"] = *object.Description
	}
	return completeObject(body, namespace, object)
}

func completeObject(body map[string]any, namespace string, object domain.MetadefObject) map[string]any {
	body["name"] = object.Name
	body["created_at"] = object.CreatedAt.UTC().Format(metadefTimeLayout)
	body["updated_at"] = object.UpdatedAt.UTC().Format(metadefTimeLayout)
	body["self"] = apiLink(metadefNamespacesPath) + "/" + namespace + "/objects/" + object.Name
	body["schema"] = apiLink(Path + "/schemas/metadefs/object")
	return body
}

var metadefObjectAttributes = []string{
	"name", "required", "description", "properties", "created_at", "updated_at", "self", "schema",
}

func convertObject(object map[string]any, raw json.RawMessage) (app.MetadefObjectFields, map[string]any, bool) {
	var fields app.MetadefObjectFields
	echo := map[string]any{}
	for key, value := range object {
		if !slices.Contains(metadefObjectAttributes, key) {
			return fields, nil, false
		}
		if _, text := value.(string); key != "required" && key != "properties" && !text && value != nil {
			return fields, nil, false
		}
		echo[key] = value
	}
	name, named := object["name"].(string)
	if !named {
		return fields, nil, false
	}
	fields.Name = name
	fields.Description = textMember(object, "description")
	_, fields.Unconstructible = object["self"]
	if required, ok := object["required"].([]any); ok {
		for _, item := range required {
			text, _ := item.(string)
			fields.Required = append(fields.Required, text)
		}
	}
	properties, present := object["properties"].(map[string]any)
	if !present {
		return fields, echo, true
	}
	var members map[string]json.RawMessage
	if json.Unmarshal(raw, &members) != nil {
		return fields, nil, false
	}
	converted := map[string]map[string]any{}
	for _, key := range orderedMembers(members["properties"]) {
		property, ok := convertProperty(properties[key].(map[string]any))
		if !ok {
			return fields, nil, false
		}
		property.Name = key
		converted[key] = property.Schema
		fields.Properties = append(fields.Properties, property)
	}
	echo["properties"] = converted
	return fields, echo, true
}

func readMetadefObject(
	w http.ResponseWriter, r *http.Request, create bool,
) (app.MetadefObjectFields, map[string]any, bool) {
	var none app.MetadefObjectFields
	refuse := func(message string, status int) (app.MetadefObjectFields, map[string]any, bool) {
		writeError(w, r, message, status)
		return none, nil, false
	}
	data, object, ok := readMetadefBody(w, r, []string{"self", "schema", "created_at", "updated_at"})
	if !ok {
		return none, nil, false
	}
	if err := validateMetadef(metadefObjectSchema, object); err != nil {
		return refuse(err.Error(), http.StatusBadRequest)
	}
	if properties, present := object["properties"].(map[string]any); present && create {
		var members map[string]json.RawMessage
		if json.Unmarshal(data, &members) != nil {
			return refuse("Malformed JSON in request body.", http.StatusBadRequest)
		}
		for _, name := range orderedMembers(members["properties"]) {
			if err := validateMetadef(metadefObjectPropertySchema, properties[name]); err != nil {
				return refuse(err.Error(), http.StatusBadRequest)
			}
		}
	}
	fields, echo, ok := convertObject(object, data)
	if !ok {
		return refuse(metadefUnavailable, http.StatusInternalServerError)
	}
	return fields, echo, true
}

func metadefObjectPath(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	namespace, ok := metadefNamespaceName(w, r)
	if !ok {
		return "", "", false
	}
	name := pathParam(r, "object")
	if strings.Contains(name, "/") {
		writeError(w, r, resourceNotFound, http.StatusNotFound)
		return "", "", false
	}
	return namespace, name, true
}

func checkMetadefContentQuery(values url.Values) string {
	direction := "desc"
	if values.Has("sort_dir") {
		direction = values.Get("sort_dir")
	}
	if direction != "asc" && direction != "desc" {
		return "Invalid sort direction: " + direction
	}
	if visibility := values["visibility"]; len(visibility) != 0 {
		last := visibility[len(visibility)-1]
		if last != "" && !slices.Contains([]string{"public", "private", "shared"}, last) {
			return "Invalid visibility value: " + last
		}
	}
	return ""
}

func parseMetadefLimit(text string) (int, string) {
	parsed, ok := integers.Parse(text)
	if !ok {
		return 0, "limit param must be an integer"
	}
	limit, err := strconv.Atoi(parsed)
	if err != nil {
		limit = maxImagePageLimit
		if strings.HasPrefix(parsed, "-") {
			limit = -1
		}
	}
	return limit, ""
}

func (h handler) listMetadefObjects(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, r, "The object list query is malformed.", http.StatusBadRequest)
		return
	}
	message := checkMetadefContentQuery(values)
	if message == "" && values.Has("limit") {
		var limit int
		if limit, message = parseMetadefLimit(values.Get("limit")); message == "" && limit <= 0 {
			message = "limit param must be positive"
		}
	}
	if message != "" {
		writeError(w, r, message, http.StatusBadRequest)
		return
	}
	namespace, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	objects, err := h.service.ListMetadefObjects(caller, namespace)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	bodies := make([]map[string]any, len(objects))
	for i, object := range objects {
		bodies[i] = describeObject(namespace, object)
	}
	writeJSON(w, http.StatusOK, struct {
		Objects []map[string]any `json:"objects"`
		Schema  string           `json:"schema"`
	}{Objects: bodies, Schema: "v2/schemas/metadefs/objects"})
}

func (h handler) showMetadefObject(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	namespace, name, ok := metadefObjectPath(w, r)
	if !ok {
		return
	}
	object, err := h.service.GetMetadefObject(caller, namespace, name)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, describeObject(namespace, object))
}

func (h handler) createMetadefObject(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	fields, echo, ok := readMetadefObject(w, r, true)
	if !ok {
		return
	}
	namespace, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	object, err := h.service.CreateMetadefObject(caller, namespace, fields)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, completeObject(echo, namespace, object))
}

func (h handler) updateMetadefObject(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	fields, echo, ok := readMetadefObject(w, r, false)
	if !ok {
		return
	}
	namespace, name, ok := metadefObjectPath(w, r)
	if !ok {
		return
	}
	object, err := h.service.UpdateMetadefObject(caller, namespace, name, fields)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, completeObject(echo, namespace, object))
}

func (h handler) deleteMetadefObject(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	namespace, name, ok := metadefObjectPath(w, r)
	if !ok {
		return
	}
	if err := h.service.DeleteMetadefObject(caller, namespace, name); err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeNoContent(w)
}

func (h handler) deleteMetadefObjects(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	namespace, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	if err := h.service.DeleteMetadefObjects(caller, namespace); err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeNoContent(w)
}
