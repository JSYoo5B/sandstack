package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

const maxTagLength = 255

type tagResource struct {
	kind       app.TagResource
	path       string
	collection string
	member     string
}

var tagResources = []tagResource{
	{kind: app.TagNetwork, path: "/networks", collection: "networks", member: "network"},
	{kind: app.TagSubnet, path: "/subnets", collection: "subnets", member: "subnet"},
	{kind: app.TagPort, path: "/ports", collection: "ports", member: "port"},
	{kind: app.TagRouter, path: "/routers", collection: "routers", member: "router"},
	{kind: app.TagSecurityGroup, path: "/security-groups", collection: "security_groups", member: "security_group"},
	{kind: app.TagFloatingIP, path: "/floatingips", collection: "floatingips", member: "floatingip"},
	{kind: app.TagSubnetPool, path: "/subnetpools", collection: "subnetpools", member: "subnetpool"},
	{kind: app.TagTrunk, path: "/trunks", collection: "trunks", member: "trunk"},
	{kind: app.TagQoSPolicy, path: "/qos/policies", collection: "policies", member: "policy"},
}

func (h handler) registerTags(router chi.Router) {
	for _, resource := range tagResources {
		tags := Path + resource.path + "/{resourceID}/tags"
		readAccess := h.withProject
		if resource.kind == app.TagNetwork || resource.kind == app.TagSubnet {
			readAccess = h.withIdentity
		}
		router.Get(tags, readAccess(h.listTags(resource)))
		router.Post(tags, h.withProject(h.addTags(resource)))
		router.Put(tags, h.withProject(h.replaceTags(resource)))
		router.Delete(tags, h.withProject(h.clearTags(resource)))
		router.Get(tags+"/{tag}", readAccess(h.checkTag(resource)))
		router.Put(tags+"/{tag}", h.withProject(h.addTag(resource)))
		router.Delete(tags+"/{tag}", h.withProject(h.removeTag(resource)))
	}
}

func (h handler) listTags(resource tagResource) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		access, err := h.tagReadAccess(r)
		if err != nil {
			writeUnauthorized(w)
			return
		}
		tags, err := h.service.ResourceTagsWithAccess(
			projectID, resource.kind, pathParam(r, "resourceID"), access)
		if err != nil {
			writeTagError(w, resource, "get", "", err)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Tags []string `json:"tags"`
		}{Tags: describeTags(tags)})
	}
}

func (h handler) replaceTags(resource tagResource) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		data, ok := readTagsBody(w, r)
		if !ok {
			return
		}
		body, tags, err := parseTagsBody(data)
		if err != nil {
			writeInvalidTagInput(w, err.Error())
			return
		}
		access, err := h.tagWriteAccess(r)
		if err != nil {
			writeUnauthorized(w)
			return
		}
		err = h.service.ReplaceResourceTagsWithAccess(
			projectID, resource.kind, pathParam(r, "resourceID"), tags, access)
		if err != nil {
			writeTagError(w, resource, "update", "", err)
			return
		}
		writeJSON(w, http.StatusOK, body)
	}
}

func (h handler) addTags(resource tagResource) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		data, ok := readTagsBody(w, r)
		if !ok {
			return
		}
		body, tags, err := parseTagsBody(data)
		if err != nil {
			writeInvalidTagInput(w, err.Error())
			return
		}
		access, err := h.tagWriteAccess(r)
		if err != nil {
			writeUnauthorized(w)
			return
		}
		err = h.service.AddResourceTagsWithAccess(
			projectID, resource.kind, pathParam(r, "resourceID"), tags, access)
		if err != nil {
			writeTagError(w, resource, "create", "", err)
			return
		}
		writeJSON(w, http.StatusOK, body)
	}
}

func (h handler) clearTags(resource tagResource) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		access, err := h.tagWriteAccess(r)
		if err != nil {
			writeUnauthorized(w)
			return
		}
		if err := h.service.ClearResourceTagsWithAccess(
			projectID, resource.kind, pathParam(r, "resourceID"), access); err != nil {
			writeTagError(w, resource, "delete", "", err)
			return
		}
		writeNoContent(w)
	}
}

func (h handler) checkTag(resource tagResource) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		tag, ok := pathTag(w, r)
		if !ok {
			return
		}
		access, err := h.tagReadAccess(r)
		if err != nil {
			writeUnauthorized(w)
			return
		}
		err = h.service.CheckResourceTagWithAccess(
			projectID, resource.kind, pathParam(r, "resourceID"), tag, access)
		if err != nil {
			writeTagError(w, resource, "get", tag, err)
			return
		}
		writeNoContent(w)
	}
}

func (h handler) addTag(resource tagResource) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		tag, ok := pathTag(w, r)
		if !ok {
			return
		}
		access, err := h.tagWriteAccess(r)
		if err != nil {
			writeUnauthorized(w)
			return
		}
		err = h.service.AddResourceTagWithAccess(
			projectID, resource.kind, pathParam(r, "resourceID"), tag, access)
		if err != nil {
			writeTagError(w, resource, "update", tag, err)
			return
		}
		writeJSON(w, http.StatusCreated, nil)
	}
}

func (h handler) removeTag(resource tagResource) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		tag, ok := pathTag(w, r)
		if !ok {
			return
		}
		access, err := h.tagWriteAccess(r)
		if err != nil {
			writeUnauthorized(w)
			return
		}
		err = h.service.RemoveResourceTagWithAccess(
			projectID, resource.kind, pathParam(r, "resourceID"), tag, access)
		if err != nil {
			writeTagError(w, resource, "delete", tag, err)
			return
		}
		writeNoContent(w)
	}
}

func pathTag(w http.ResponseWriter, r *http.Request) (string, bool) {
	tag := chi.URLParam(r, "tag")
	if r.URL.RawPath != "" {
		if unescaped, err := url.PathUnescape(tag); err == nil {
			tag = unescaped
		}
	}
	if utf8.RuneCountInString(tag) > maxTagLength {
		writeInvalidTagInput(w, fmt.Sprintf("'%s' exceeds maximum length of %d", tag, maxTagLength))
		return "", false
	}
	return tag, true
}

// Neutron's tag methods cannot run without a body argument.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L227-L268
func readTagsBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	data, ok := readCreateBody(w, r, "tags")
	if ok && len(data) == 0 {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
		return nil, false
	}
	return data, ok
}

func parseTagsBody(data []byte) (map[string]json.RawMessage, []string, error) {
	invalidBody := errors.New("Invalid tags body")
	var body map[string]json.RawMessage
	if err := json.Unmarshal(data, &body); err != nil || body == nil {
		return nil, nil, invalidBody
	}
	value, ok := body["tags"]
	if !ok {
		return nil, nil, invalidBody
	}
	tags, err := parseTagList(value)
	if err != nil {
		return nil, nil, err
	}
	return body, tags, nil
}

func parseTagList(value json.RawMessage) ([]string, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(value, &items); err != nil || items == nil {
		return nil, fmt.Errorf("'%s' is not a list", pythonText(value))
	}
	var duplicates []string
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		key := pythonRepr(item)
		if seen[key] && !slices.Contains(duplicates, pythonText(item)) {
			duplicates = append(duplicates, pythonText(item))
		}
		seen[key] = true
	}
	if len(duplicates) > 0 {
		return nil, fmt.Errorf("Duplicate items in the list: '%s'", strings.Join(duplicates, ", "))
	}
	tags := make([]string, len(items))
	for i, item := range items {
		if json.Unmarshal(item, &tags[i]) != nil || string(item) == "null" {
			return nil, fmt.Errorf("'%s' is not a valid string", pythonText(item))
		}
		if utf8.RuneCountInString(tags[i]) > maxTagLength {
			return nil, fmt.Errorf("'%s' exceeds maximum length of %d", tags[i], maxTagLength)
		}
	}
	return tags, nil
}

func describeTags(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

func writeInvalidTagInput(w http.ResponseWriter, message string) {
	writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: "+message+".")
}

func writeTagError(w http.ResponseWriter, resource tagResource, action, tag string, err error) {
	var hidden *app.TagResourceHiddenError
	var scope *app.TagScopeError
	switch {
	case errors.As(err, &scope):
		// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/faults.py#L27-L28
		writeError(w, http.StatusForbidden, "InvalidScope", fmt.Sprintf(
			"rule:%s_%s:tags requires a scope of ['project'], request was made with %s scope.",
			action, resource.member, scope.Scope))
	case errors.As(err, &hidden):
		writeError(w, http.StatusNotFound, "TagResourceNotFound",
			fmt.Sprintf("Resource %s %s could not be found.", resource.collection, hidden.ID))
	case errors.Is(err, app.ErrTagResourceNotFound):
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	case errors.Is(err, app.ErrTagResourceForbidden):
		writeError(w, http.StatusForbidden, "PolicyNotAuthorized",
			fmt.Sprintf("rule:%s_%s:tags is disallowed by policy", action, resource.member))
	case errors.Is(err, app.ErrTagNotFound):
		writeError(w, http.StatusNotFound, "TagNotFound", fmt.Sprintf("Tag %s could not be found.", tag))
	case errors.Is(err, app.ErrTagLimitExceeded):
		writeError(w, http.StatusBadRequest, "BadRequest", fmt.Sprintf(
			"Bad %s request: The number of tags exceed the per-resource limit of %d.",
			resource.collection, app.MaxResourceTags,
		))
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to process the tag request.")
	}
}
