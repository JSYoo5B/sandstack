package volume

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	defaultTypeSetPolicy    = "volume_extension:default_set_or_update"
	defaultTypeGetPolicy    = "volume_extension:default_get"
	defaultTypeGetAllPolicy = "volume_extension:default_get_all"
	defaultTypeUnsetPolicy  = "volume_extension:default_unset"

	defaultTypesPath = projectPath + "/default-types"
	defaultTypePath  = defaultTypesPath + "/{defaultTypeProjectID}"

	notAuthorizedMessage = "You are not authorized to perform this operation."
)

var defaultTypeSetSchema = schemaOf(
	typeIs("object"),
	properties(property("default_type", closedObject([]schemaProperty{
		property("volume_type", nameSchema),
	}, required("volume_type")))),
)

type defaultTypeBody struct {
	ProjectID    string `json:"project_id"`
	VolumeTypeID string `json:"volume_type_id"`
}

func describeDefaultType(defaultType domain.ProjectDefaultType) defaultTypeBody {
	return defaultTypeBody{ProjectID: defaultType.ProjectID, VolumeTypeID: defaultType.VolumeTypeID}
}

func (h handler) registerDefaultTypeRoutes(router chi.Router) {
	router.Put(defaultTypePath, h.withProject(fromVersion(3, 62, h.setDefaultType)))
	router.Get(defaultTypesPath, h.withProject(fromVersion(3, 62, h.listDefaultTypes)))
	router.Get(defaultTypePath, h.withProject(fromVersion(3, 62, h.showDefaultType)))
	router.Delete(defaultTypePath, h.withProject(fromVersion(3, 62, h.unsetDefaultType)))
}

type projectCheck int

const (
	projectAuthorized projectCheck = iota
	projectMissing
	projectRefused
)

func (h handler) checkDefaultTypeProject(w http.ResponseWriter, r *http.Request, projectID, target, rule string) projectCheck {
	if !h.projectExists(target) {
		return projectMissing
	}
	if target != projectID && !h.isAdmin(r) {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return projectRefused
	}
	if !h.allowed(r, target, rule) {
		writeFault(w, http.StatusForbidden, "forbidden", notAuthorizedMessage)
		return projectRefused
	}
	return projectAuthorized
}

func (h handler) authorizeDefaultTypeProject(w http.ResponseWriter, r *http.Request, projectID, target, rule string) bool {
	switch h.checkDefaultTypeProject(w, r, projectID, target, rule) {
	case projectMissing:
		writeFault(w, http.StatusNotFound, "itemNotFound", "Project with id "+target+" not found.")
		return false
	case projectRefused:
		return false
	}
	return true
}

func (h handler) setDefaultType(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readValidBody(w, r, defaultTypeSetSchema)
	if !ok {
		return
	}
	request, present := body.fields["default_type"]
	if !present {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	target := pathParam(r, "defaultTypeProjectID")
	if !h.authorizeDefaultTypeProject(w, r, projectID, target, defaultTypeSetPolicy) {
		return
	}
	defaultType, err := h.service.SetProjectDefaultType(target, request.fields["volume_type"].text)
	var selectorErr app.VolumeTypeSelectorError
	switch {
	case errors.As(err, &selectorErr):
		writeFault(w, http.StatusBadRequest, "badRequest", selectorErr.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeJSON(w, http.StatusOK, struct {
			DefaultType defaultTypeBody `json:"default_type"`
		}{DefaultType: describeDefaultType(defaultType)})
	}
}

func (h handler) showDefaultType(w http.ResponseWriter, r *http.Request, projectID string) {
	target := pathParam(r, "defaultTypeProjectID")
	if !h.authorizeDefaultTypeProject(w, r, projectID, target, defaultTypeGetPolicy) {
		return
	}
	defaultType, err := h.service.ProjectDefaultType(target)
	switch {
	case errors.Is(err, app.ErrProjectDefaultTypeNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Default type for project "+target+" not found.")
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeJSON(w, http.StatusOK, struct {
			DefaultType defaultTypeBody `json:"default_type"`
		}{DefaultType: describeDefaultType(defaultType)})
	}
}

func (h handler) listDefaultTypes(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.allowed(r, projectID, defaultTypeGetAllPolicy) {
		writeFault(w, http.StatusForbidden, "forbidden", notAuthorizedMessage)
		return
	}
	defaults := h.service.ProjectDefaultTypes()
	bodies := make([]defaultTypeBody, len(defaults))
	for i, defaultType := range defaults {
		bodies[i] = describeDefaultType(defaultType)
	}
	writeJSON(w, http.StatusOK, struct {
		DefaultTypes []defaultTypeBody `json:"default_types"`
	}{DefaultTypes: bodies})
}

func (h handler) unsetDefaultType(w http.ResponseWriter, r *http.Request, projectID string) {
	target := pathParam(r, "defaultTypeProjectID")
	if h.checkDefaultTypeProject(w, r, projectID, target, defaultTypeUnsetPolicy) == projectRefused {
		return
	}
	h.service.UnsetProjectDefaultType(target)
	writeEmptyJSON(w, http.StatusNoContent)
}
