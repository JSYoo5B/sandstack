package image

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func registerMetadefResourceTypes(router chi.Router, h handler) {
	router.Get(Path+"/metadefs/resource_types", h.withProject(rejectBody(h.listMetadefResourceTypes)))
	collection := metadefNamespacesPath + "/{namespace}/resource_types"
	router.Get(collection, h.withProject(rejectBody(h.listMetadefAssociations)))
	router.Post(collection, h.withProject(h.createMetadefAssociation))
	router.Delete(collection+"/{resourceType}", h.withProject(rejectBody(h.deleteMetadefAssociation)))
	router.Get(Path+"/schemas/metadefs/resource_type",
		h.withProject(rejectBody(showSchema(metadefAssociationSchema))))
	router.Get(Path+"/schemas/metadefs/resource_types",
		h.withProject(rejectBody(showSchema(metadefAssociationListSchema))))
}

type metadefResourceTypeBody struct {
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type metadefAssociationBody struct {
	Name             string  `json:"name"`
	Prefix           *string `json:"prefix,omitempty"`
	PropertiesTarget *string `json:"properties_target,omitempty"`
	CreatedAt        *string `json:"created_at,omitempty"`
	UpdatedAt        *string `json:"updated_at,omitempty"`
}

func describeAssociation(association domain.MetadefResourceTypeAssociation) metadefAssociationBody {
	created := association.CreatedAt.UTC().Format(metadefTimeLayout)
	updated := association.UpdatedAt.UTC().Format(metadefTimeLayout)
	return metadefAssociationBody{
		Name:             association.Name,
		Prefix:           association.Prefix,
		PropertiesTarget: association.PropertiesTarget,
		CreatedAt:        &created,
		UpdatedAt:        &updated,
	}
}

func describeAssociations(associations []domain.MetadefResourceTypeAssociation) []metadefAssociationBody {
	bodies := make([]metadefAssociationBody, len(associations))
	for i, association := range associations {
		bodies[i] = describeAssociation(association)
	}
	return bodies
}

func associationFields(object map[string]any) app.MetadefAssociationFields {
	name, _ := object["name"].(string)
	return app.MetadefAssociationFields{
		Name:             name,
		Prefix:           textMember(object, "prefix"),
		PropertiesTarget: textMember(object, "properties_target"),
	}
}

func echoedAssociation(object map[string]any) (metadefAssociationBody, bool) {
	if _, named := object["name"].(string); !named {
		return metadefAssociationBody{}, false
	}
	for _, key := range []string{"created_at", "updated_at"} {
		if value, present := object[key]; present && value != nil && textMember(object, key) == nil {
			return metadefAssociationBody{}, false
		}
	}
	fields := associationFields(object)
	return metadefAssociationBody{
		Name:             fields.Name,
		Prefix:           fields.Prefix,
		PropertiesTarget: fields.PropertiesTarget,
		CreatedAt:        textMember(object, "created_at"),
		UpdatedAt:        textMember(object, "updated_at"),
	}, true
}

func (h handler) listMetadefResourceTypes(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	types, err := h.service.ListMetadefResourceTypes(caller)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	bodies := make([]metadefResourceTypeBody, len(types))
	for i, resourceType := range types {
		bodies[i] = metadefResourceTypeBody{
			Name:      resourceType.Name,
			CreatedAt: resourceType.CreatedAt.UTC().Format(metadefTimeLayout),
			UpdatedAt: resourceType.UpdatedAt.UTC().Format(metadefTimeLayout),
		}
	}
	writeJSON(w, http.StatusOK, struct {
		ResourceTypes []metadefResourceTypeBody `json:"resource_types"`
	}{ResourceTypes: bodies})
}

func (h handler) listMetadefAssociations(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	name, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	associations, err := h.service.ListMetadefAssociations(caller, name)
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Associations []metadefAssociationBody `json:"resource_type_associations"`
	}{Associations: describeAssociations(associations)})
}

func (h handler) createMetadefAssociation(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	_, object, ok := readMetadefBody(w, r, []string{"created_at", "updated_at"})
	if !ok {
		return
	}
	if err := validateMetadef(metadefAssociationSchema, metadefAssociationFields, object); err != nil {
		writeError(w, r, err.Error(), http.StatusBadRequest)
		return
	}
	name, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	association, err := h.service.CreateMetadefAssociation(caller, name, associationFields(object))
	if err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, describeAssociation(association))
}

func (h handler) deleteMetadefAssociation(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	name, ok := metadefNamespaceName(w, r)
	if !ok {
		return
	}
	resourceType := pathParam(r, "resourceType")
	if strings.Contains(resourceType, "/") {
		writeError(w, r, resourceNotFound, http.StatusNotFound)
		return
	}
	if err := h.service.DeleteMetadefAssociation(caller, name, resourceType); err != nil {
		writeMetadefError(w, r, err)
		return
	}
	writeNoContent(w)
}
