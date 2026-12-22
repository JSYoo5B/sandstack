package image

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func registerMetadefProperties(router chi.Router, h handler) {
	collection := metadefNamespacesPath + "/{namespace}/properties"
	router.Get(collection, h.withProject(rejectBody(h.listMetadefProperties)))
	router.Post(collection, h.withProject(h.createMetadefProperty))
	router.Delete(collection, h.withProject(h.deleteMetadefProperties))
	resource := collection + "/{property}"
	router.Get(resource, h.withProject(h.showMetadefProperty))
	router.Put(resource, h.withProject(h.updateMetadefProperty))
	router.Delete(resource, h.withProject(h.deleteMetadefProperty))
	router.Get(Path+"/schemas/metadefs/property", h.withProject(rejectBody(showSchema(metadefPropertySchema))))
	router.Get(Path+"/schemas/metadefs/properties",
		h.withProject(rejectBody(showSchema(metadefPropertyListSchema))))
}

type metadefKind int

const (
	metadefText metadefKind = iota
	metadefTextList
	metadefBytes
	metadefBoolean
	metadefInteger
	metadefItems
)

var metadefPropertyAttributes = map[string]metadefKind{
	"name": metadefText, "type": metadefText, "title": metadefText, "description": metadefText,
	"operators": metadefTextList, "default": metadefBytes, "readonly": metadefBoolean,
	"minimum": metadefInteger, "maximum": metadefInteger, "enum": metadefTextList, "pattern": metadefText,
	"minLength": metadefInteger, "maxLength": metadefInteger, "confidential": metadefBoolean,
	"items": metadefItems, "uniqueItems": metadefBoolean, "minItems": metadefInteger,
	"maxItems": metadefInteger, "additionalItems": metadefBoolean,
}

func convertProperty(object map[string]any) (app.MetadefPropertyFields, bool) {
	fields := app.MetadefPropertyFields{Schema: map[string]any{}}
	for key, value := range object {
		kind, known := metadefPropertyAttributes[key]
		if !known {
			return fields, false
		}
		converted, ok := convertAttribute(kind, value)
		if !ok {
			return fields, false
		}
		fields.Schema[key] = converted
		if text, isText := converted.(string); kind == metadefBytes && isText {
			fields.Undecodable = strings.ContainsFunc(text, func(r rune) bool { return r > unicode.MaxASCII })
		}
	}
	for _, mandatory := range []string{"type", "title"} {
		if _, present := object[mandatory]; !present {
			return fields, false
		}
	}
	fields.Name, _ = object["name"].(string)
	return fields, true
}

func convertAttribute(kind metadefKind, value any) (any, bool) {
	if value == nil {
		return nil, true
	}
	switch kind {
	case metadefText:
		text, ok := value.(string)
		return text, ok
	case metadefTextList:
		list, ok := value.([]any)
		return list, ok && !slices.ContainsFunc(list, func(item any) bool {
			_, text := item.(string)
			return item != nil && !text
		})
	case metadefBytes:
		switch value := value.(type) {
		case string:
			return value, true
		case bool:
			return pythonValueRepr(value), true
		case json.Number:
			return pythonNumberRepr(value), true
		}
		return nil, true
	case metadefBoolean:
		return convertBoolean(value)
	case metadefInteger:
		number, ok := value.(json.Number)
		if !ok {
			return nil, false
		}
		if !strings.ContainsAny(number.String(), ".eE") {
			return number, true
		}
		parsed, err := number.Float64()
		if err != nil {
			return nil, false
		}
		return json.Number(strconv.FormatFloat(math.Trunc(parsed), 'f', 0, 64)), true
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	items := map[string]any{}
	for key, member := range object {
		memberKind := map[string]metadefKind{"type": metadefText, "enum": metadefTextList}
		kind, known := memberKind[key]
		if !known {
			return nil, false
		}
		converted, ok := convertAttribute(kind, member)
		if !ok {
			return nil, false
		}
		items[key] = converted
	}
	_, typed := object["type"]
	return items, typed
}

func convertBoolean(value any) (any, bool) {
	switch value := value.(type) {
	case bool:
		return value, true
	case json.Number:
		integer := !strings.ContainsAny(value.String(), ".eE")
		return strings.Trim(value.String(), "-0") != "", integer
	case string:
		if slices.Contains([]string{"true", "t", "yes", "y", "on", "1"}, value) {
			return true, true
		}
		return false, slices.Contains([]string{"false", "f", "no", "n", "off", "0"}, value)
	}
	return nil, false
}

func orderedMembers(raw json.RawMessage) []string {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if _, err := decoder.Token(); err != nil {
		return nil
	}
	var names []string
	for decoder.More() {
		token, err := decoder.Token()
		var skipped json.RawMessage
		if err != nil || decoder.Decode(&skipped) != nil {
			return names
		}
		if name, ok := token.(string); ok && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func describeProperties(properties []domain.MetadefProperty, prefix string) map[string]map[string]any {
	described := map[string]map[string]any{}
	for _, property := range properties {
		described[prefix+property.Name] = property.Schema
	}
	return described
}

func namedProperty(property domain.MetadefProperty) map[string]any {
	body := map[string]any{}
	for key, value := range property.Schema {
		body[key] = value
	}
	body["name"] = property.Name
	return body
}

func readMetadefProperty(w http.ResponseWriter, r *http.Request) (app.MetadefPropertyFields, bool) {
	var none app.MetadefPropertyFields
	_, object, ok := readMetadefBody(w, r, []string{"created_at", "updated_at"})
	if !ok {
		return none, false
	}
	if err := validateMetadef(metadefPropertySchema, object); err != nil {
		writeError(w, r, err.Error(), http.StatusBadRequest)
		return none, false
	}
	fields, ok := convertProperty(object)
	if !ok {
		writeError(w, r, metadefUnavailable, http.StatusInternalServerError)
	}
	return fields, ok
}

func metadefPropertyPath(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	namespace, ok := metadefNamespaceName(w, r)
	if !ok {
		return "", "", false
	}
	name := pathParam(r, "property")
	if strings.Contains(name, "/") {
		writeError(w, r, resourceNotFound, http.StatusNotFound)
		return "", "", false
	}
	return namespace, name, true
}

func (h handler) listMetadefProperties(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	namespace, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	properties, err := h.service.ListMetadefProperties(caller, namespace)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Properties map[string]map[string]any `json:"properties"`
	}{Properties: describeProperties(properties, "")})
}

func (h handler) showMetadefProperty(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, r, "The property query is malformed.", http.StatusBadRequest)
		return
	}
	namespace, name, ok := metadefPropertyPath(w, r)
	if !ok {
		return
	}
	lookup := app.MetadefPropertyLookup{UnusableQuery: len(values) != 0 && !values.Has("resource_type")}
	if types := values["resource_type"]; len(types) != 0 {
		lookup.ResourceType = types[len(types)-1]
	}
	property, err := h.service.GetMetadefProperty(caller, namespace, name, lookup)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, namedProperty(property))
}

func (h handler) createMetadefProperty(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	fields, ok := readMetadefProperty(w, r)
	if !ok {
		return
	}
	namespace, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	property, err := h.service.CreateMetadefProperty(caller, namespace, fields)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, namedProperty(property))
}

func (h handler) updateMetadefProperty(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	fields, ok := readMetadefProperty(w, r)
	if !ok {
		return
	}
	namespace, name, ok := metadefPropertyPath(w, r)
	if !ok {
		return
	}
	property, err := h.service.UpdateMetadefProperty(caller, namespace, name, fields)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, namedProperty(property))
}

func (h handler) deleteMetadefProperty(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	namespace, name, ok := metadefPropertyPath(w, r)
	if !ok {
		return
	}
	if err := h.service.DeleteMetadefProperty(caller, namespace, name); err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeNoContent(w)
}

func (h handler) deleteMetadefProperties(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	namespace, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	if err := h.service.DeleteMetadefProperties(caller, namespace); err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeNoContent(w)
}
