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
		h.withProject(rejectBody(showSchema(metadefAssociationSchema.served()))))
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
	CreatedAt        string  `json:"created_at"`
	UpdatedAt        string  `json:"updated_at"`
}

func describeAssociation(association domain.MetadefResourceTypeAssociation) metadefAssociationBody {
	return metadefAssociationBody{
		Name:             association.Name,
		Prefix:           association.Prefix,
		PropertiesTarget: association.PropertiesTarget,
		CreatedAt:        association.CreatedAt.UTC().Format(metadefTimeLayout),
		UpdatedAt:        association.UpdatedAt.UTC().Format(metadefTimeLayout),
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

func modelledAssociation(object map[string]any) bool {
	for key, value := range object {
		if _, known := metadefAssociationSchema.object("properties").lookup(key); !known {
			return false
		}
		if _, text := value.(string); !text && value != nil {
			return false
		}
	}
	_, named := object["name"].(string)
	return named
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
	data, object, ok := readMetadefBody(w, r, []string{"created_at", "updated_at"})
	if !ok {
		return
	}
	if err := validateMetadefBody(metadefAssociationSchema, data); err != nil {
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
