package image

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func registerMetadefTags(router chi.Router, h handler) {
	collection := metadefNamespacesPath + "/{namespace}/tags"
	router.Get(collection, h.withProject(h.listMetadefTags))
	router.Post(collection, h.withProject(h.createMetadefTags))
	router.Delete(collection, h.withProject(h.deleteMetadefTags))
	resource := collection + "/{tag}"
	router.Get(resource, h.withProject(rejectBody(h.showMetadefTag)))
	router.Post(resource, h.withProject(rejectBody(h.createMetadefTag)))
	router.Put(resource, h.withProject(h.updateMetadefTag))
	router.Delete(resource, h.withProject(rejectBody(h.deleteMetadefTag)))
	router.Get(Path+"/schemas/metadefs/tag", h.withProject(rejectBody(showSchema(metadefTagSchema))))
	router.Get(Path+"/schemas/metadefs/tags", h.withProject(rejectBody(showSchema(metadefTagListSchema))))
}

type metadefTagName struct {
	Name string `json:"name"`
}

type metadefTagBody struct {
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

func describeTag(tag domain.MetadefTag) metadefTagBody {
	return metadefTagBody{
		Name:      tag.Name,
		CreatedAt: tag.CreatedAt.UTC().Format(metadefTimeLayout),
		UpdatedAt: tag.UpdatedAt.UTC().Format(metadefTimeLayout),
	}
}

func tagNames(tags []domain.MetadefTag) []metadefTagName {
	names := make([]metadefTagName, len(tags))
	for i, tag := range tags {
		names[i] = metadefTagName{Name: tag.Name}
	}
	return names
}

func convertTag(object map[string]any) (string, bool) {
	for key, value := range object {
		if key != "name" && key != "created_at" && key != "updated_at" {
			return "", false
		}
		if _, text := value.(string); !text && value != nil {
			return "", false
		}
	}
	name, named := object["name"].(string)
	return name, named
}

func metadefTagPath(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	namespace, ok := metadefNamespaceName(w, r)
	if !ok {
		return "", "", false
	}
	name := pathParam(r, "tag")
	if strings.Contains(name, "/") {
		writeError(w, r, resourceNotFound, http.StatusNotFound)
		return "", "", false
	}
	return namespace, name, true
}

func (h handler) listMetadefTags(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, r, "The tag list query is malformed.", http.StatusBadRequest)
		return
	}
	query := app.MetadefTagQuery{Marker: values.Get("marker"), SortKey: "created_at", SortDir: "desc"}
	if values.Has("sort_key") {
		query.SortKey = values.Get("sort_key")
	}
	if values.Has("sort_dir") {
		query.SortDir = values.Get("sort_dir")
	}
	message := checkMetadefContentQuery(values)
	if text := values.Get("limit"); message == "" && text != "" {
		var limit int
		if limit, message = parseMetadefLimit(text); message == "" && limit < 0 {
			message = "limit param must be positive"
		}
		query.Limit = &limit
	}
	if message != "" {
		writeError(w, r, message, http.StatusBadRequest)
		return
	}
	namespace, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	tags, err := h.service.ListMetadefTags(caller, namespace, query)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeMetadefTags(w, http.StatusOK, tags)
}

func writeMetadefTags(w http.ResponseWriter, status int, tags []domain.MetadefTag) {
	writeJSON(w, status, struct {
		Tags []metadefTagName `json:"tags"`
	}{Tags: tagNames(tags)})
}

func (h handler) showMetadefTag(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	namespace, name, ok := metadefTagPath(w, r)
	if !ok {
		return
	}
	tag, err := h.service.GetMetadefTag(caller, namespace, name)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, describeTag(tag))
}

func (h handler) createMetadefTag(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	namespace, name, ok := metadefTagPath(w, r)
	if !ok {
		return
	}
	var refusal string
	if err := validateMetadef(metadefTagSchema, map[string]any{"name": name}); err != nil {
		refusal = err.Error()
	}
	tag, err := h.service.CreateMetadefTag(caller, namespace, name, refusal)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, describeTag(tag))
}

func (h handler) createMetadefTags(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	_, object, ok := readMetadefBody(w, r, []string{"created_at", "updated_at"})
	if !ok {
		return
	}
	if err := validateMetadef(metadefTagBatchSchema, object); err != nil {
		writeError(w, r, err.Error(), http.StatusBadRequest)
		return
	}
	namespace, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	tags, present := object["tags"].([]any)
	batch := app.MetadefTagBatch{
		Missing: !present,
		Append: slices.Contains([]string{"1", "t", "true", "on", "y", "yes"},
			strings.ToLower(strings.TrimSpace(r.Header.Get("X-Openstack-Append")))),
	}
	for _, item := range tags {
		name, _ := convertTag(item.(map[string]any))
		batch.Names = append(batch.Names, name)
	}
	created, err := h.service.CreateMetadefTags(caller, namespace, batch)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeMetadefTags(w, http.StatusCreated, created)
}

func (h handler) updateMetadefTag(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	_, object, ok := readMetadefBody(w, r, []string{"created_at", "updated_at"})
	if !ok {
		return
	}
	if err := validateMetadef(metadefTagSchema, object); err != nil {
		writeError(w, r, err.Error(), http.StatusBadRequest)
		return
	}
	namespace, name, ok := metadefTagPath(w, r)
	if !ok {
		return
	}
	newName, _ := object["name"].(string)
	tag, err := h.service.UpdateMetadefTag(caller, namespace, name, newName)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, describeTag(tag))
}

func (h handler) deleteMetadefTag(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	namespace, name, ok := metadefTagPath(w, r)
	if !ok {
		return
	}
	if err := h.service.DeleteMetadefTag(caller, namespace, name); err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeNoContent(w)
}

func (h handler) deleteMetadefTags(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	namespace, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	if err := h.service.DeleteMetadefTags(caller, namespace); err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeNoContent(w)
}
