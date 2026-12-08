package identity

import (
	"encoding/json"
	"net/http"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/go-chi/chi/v5"
)

const consumersPath = identityPath + "/OS-OAUTH1/consumers"

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/oauth1/schema.py#L16-L33
var (
	consumerLegacyProperties = pyDict{{key: "description", value: pyDict{
		{key: "type", value: []any{"string", "null"}},
	}}}
	consumerCreateLegacySchema = pyDict{
		{key: "type", value: "object"},
		{key: "properties", value: consumerLegacyProperties},
		{key: "additionalProperties", value: true},
	}
	consumerUpdateLegacySchema = pyDict{
		{key: "type", value: "object"},
		{key: "properties", value: consumerLegacyProperties},
		{key: "not", value: pyDict{{key: "required", value: []any{"secret"}}}},
		{key: "minProperties", value: int64(1)},
		{key: "additionalProperties", value: true},
	}
)

func registerConsumers(router chi.Router, h handler) {
	getAndHead(router, consumersPath, h.listConsumers)
	router.Post(consumersPath, h.createConsumer)
	memberPath := consumersPath + "/{consumerID}"
	getAndHead(router, memberPath, h.getConsumer)
	router.Patch(memberPath, h.updateConsumer)
	router.Delete(memberPath, h.deleteConsumer)
}

func (h handler) listConsumers(w http.ResponseWriter, r *http.Request) {
	records, err := h.service.ListConsumers(authToken(r))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_consumers", "Unable to list consumers.")
		return
	}
	bodies := make([]map[string]any, 0, len(records))
	for _, record := range records {
		body, err := h.consumerBody(r, record, false)
		if err != nil {
			h.writeServiceError(w, r, err, "identity:list_consumers", "Unable to list consumers.")
			return
		}
		bodies = append(bodies, body)
	}
	writeJSON(w, r, http.StatusOK, struct {
		Consumers []map[string]any `json:"consumers"`
		Links     projectListLinks `json:"links"`
	}{bodies, projectListLinks{Self: h.requestURL(r)}})
}

func (h handler) getConsumer(w http.ResponseWriter, r *http.Request) {
	record, err := h.service.GetConsumer(authToken(r), pathParam(r, "consumerID"))
	h.writeConsumer(w, r, http.StatusOK, record, err, "identity:get_consumer", false)
}

func (h handler) createConsumer(w http.ResponseWriter, r *http.Request) {
	raw, readCheck := readLegacyMember(w, r, "consumer")
	normalized, isObject := normalizeLegacyMember(raw)
	body, _ := plainLegacyValue(normalized).(map[string]any)
	record, err := h.service.CreateConsumer(authToken(r), body, func() error {
		if readCheck != nil {
			return readCheck()
		}
		// POST normalizes before validation, so .items() on a non-object
		// follows AttributeError rather than schema type validation.
		if !isObject {
			return appidentity.ErrUnexpected
		}
		return legacyValidateObject(consumerCreateLegacySchema, normalized)
	})
	h.writeConsumer(w, r, http.StatusCreated, record, err, "identity:create_consumer", true)
}

func (h handler) updateConsumer(w http.ResponseWriter, r *http.Request) {
	raw, readCheck := readLegacyMember(w, r, "consumer")
	normalized, _ := normalizeLegacyMember(raw)
	body, _ := plainLegacyValue(normalized).(map[string]any)
	record, err := h.service.UpdateConsumer(authToken(r), pathParam(r, "consumerID"), body, func() error {
		if readCheck != nil {
			return readCheck()
		}
		// PATCH validates the original keys, then normalizes before ID checks.
		return legacyValidateObject(consumerUpdateLegacySchema, raw)
	})
	h.writeConsumer(w, r, http.StatusOK, record, err, "identity:update_consumer", false)
}

func (h handler) deleteConsumer(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteConsumer(authToken(r), pathParam(r, "consumerID"))
	h.writeNoContent(w, r, err, "identity:delete_consumer")
}

func (h handler) writeConsumer(
	w http.ResponseWriter, r *http.Request, status int,
	record domainidentity.Consumer, err error, action string, includeSecret bool,
) {
	var body map[string]any
	if err == nil {
		body, err = h.consumerBody(r, record, includeSecret)
	}
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the consumer.")
		return
	}
	writeJSON(w, r, status, map[string]any{"consumer": body})
}

func (h handler) consumerBody(
	r *http.Request, record domainidentity.Consumer, includeSecret bool,
) (map[string]any, error) {
	body := map[string]any(record.Extra.Clone())
	if body == nil {
		body = map[string]any{}
	}
	body["id"] = record.ID
	var description any
	if record.Description != nil {
		description = *record.Description
	}
	body["description"] = description
	if includeSecret {
		body["secret"] = record.Secret
	} else {
		delete(body, "secret")
	}
	links := map[string]any{}
	if value, present := body["links"]; present {
		var ok bool
		links, ok = value.(map[string]any)
		if !ok {
			return nil, consumerLinksError(value)
		}
	}
	links["self"] = h.endpointURL(r, consumersPath+"/"+record.ID)
	body["links"] = links
	return body, nil
}

// ResourceBase sets links['self'] after storing the consumer. A non-object
// caller-supplied links value raises a TypeError translated by Flask to 400.
func consumerLinksError(value any) error {
	kind := "NoneType"
	switch value := value.(type) {
	case bool:
		kind = "bool"
	case string:
		kind = "str"
	case json.Number:
		kind = "int"
		if strings.ContainsAny(string(value), ".eE") {
			kind = "float"
		}
	case []any:
		return appidentity.ValidationError{Message: "list indices must be integers or slices, not str"}
	}
	return appidentity.ValidationError{Message: "'" + kind + "' object does not support item assignment"}
}
