package volume

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const (
	typesPath          = projectPath + "/types"
	typePath           = typesPath + "/{typeID}"
	typeExtraSpecsPath = typePath + "/extra_specs"
	typeExtraSpecPath  = typeExtraSpecsPath + "/{key}"
)

var (
	typeExtraSpecKeyPattern = schemaPattern{
		text:    "^[a-zA-Z0-9-_:. /]{1,255}$",
		pattern: regexp.MustCompile(`^[a-zA-Z0-9_:. /-]{1,255}\n?$`),
		schema:  schemaOf(typeIs("string", "null"), maxLength(maxVolumeTextLength)),
	}
	typeCreateExtraSpecsSchema = schemaOf(typeIs("object"), patternProperties(typeExtraSpecKeyPattern),
		noAdditionalProperties(nil, typeExtraSpecKeyPattern))

	volumeTypeCreateSchema = envelopeSchema("volume_type", closedObject([]schemaProperty{
		property("name", nameSchema),
		property("description", optionalTextSchema),
		property("extra_specs", typeCreateExtraSpecsSchema),
		property("os-volume-type-access:is_public", booleanSchema),
	}, required("name")))
	volumeTypeUpdateSchema = envelopeSchema("volume_type", closedObject([]schemaProperty{
		property("name", schemaOf(typeIs("string", "null"), minLength(1), maxLength(maxVolumeTextLength))),
		property("description", optionalTextSchema),
		property("is_public", booleanSchema),
	}))
	extraSpecsCreateSchema = actionSchema("extra_specs", groupSpecsSchema)
	typeAccessSchema       = func(action string) jsonSchema {
		return envelopeSchema(action, closedObject([]schemaProperty{
			property("project", schemaOf(typeIs("string"), minLength(1), maxLength(maxVolumeTextLength))),
		}, required("project")))
	}
)

func (h handler) registerTypeManageRoutes(router chi.Router) {
	h.registerTypeEncryptionRoutes(router)
	router.Post(typesPath, h.withProject(h.createVolumeType))
	router.Put(typePath, h.withProject(h.updateVolumeType))
	router.Delete(typePath, h.withProject(h.deleteVolumeType))
	router.Post(typePath+"/action", h.withProject(h.volumeTypeAction))
	router.Get(typePath+"/os-volume-type-access", h.withProject(h.listVolumeTypeAccess))
	router.Post(typeExtraSpecsPath, h.withProject(h.createVolumeTypeExtraSpecs))
	router.Put(typeExtraSpecPath, h.withProject(h.updateVolumeTypeExtraSpec))
	router.Delete(typeExtraSpecPath, h.withProject(h.deleteVolumeTypeExtraSpec))
}

func readValidBody(w http.ResponseWriter, r *http.Request, schema jsonSchema) (*jsonValue, bool) {
	body, ok := readSchemaBody(w, r)
	if !ok || !validateBody(w, body, schema) {
		return nil, false
	}
	value, _ := decodeValidJSON(bytes.TrimSpace(body))
	return value, true
}

func (h handler) createVolumeType(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readValidBody(w, r, volumeTypeCreateSchema)
	if !ok || !h.authorize(w, r, projectID, volumeTypeCreatePolicy) {
		return
	}
	fields := body.fields["volume_type"]
	request := app.VolumeTypeCreate{
		Name:        fields.fields["name"].text,
		Description: optionalJSONText(fields.fields["description"]),
		Public:      true,
		ExtraSpecs:  jsonSpecs(fields.fields["extra_specs"]),
	}
	if public, present := fields.fields["os-volume-type-access:is_public"]; present {
		request.Public, _ = parseCinderBoolean(public.raw)
	}
	volumeType, err := h.service.CreateVolumeType(request)
	var exists app.VolumeTypeExistsError
	switch {
	case errors.As(err, &exists):
		writeFault(w, http.StatusConflict, "conflictingRequest", exists.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		view := volumeTypeView{allExtraSpecs: true, legacyPublic: h.allowed(r, projectID, volumeTypeAccessViewPolicy)}
		writeJSON(w, http.StatusOK, struct {
			VolumeType volumeTypeBody `json:"volume_type"`
		}{VolumeType: view.describe(volumeType)})
	}
}

func (h handler) updateVolumeType(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readValidBody(w, r, volumeTypeUpdateSchema)
	if !ok || !h.authorize(w, r, projectID, volumeTypeUpdatePolicy) {
		return
	}
	fields := body.fields["volume_type"]
	var changes app.VolumeTypeUpdate
	changes.Name = optionalJSONText(fields.fields["name"])
	changes.Description = optionalJSONText(fields.fields["description"])
	if public, present := fields.fields["is_public"]; present {
		parsed, _ := parseCinderBoolean(public.raw)
		changes.Public = &parsed
	}
	if changes.Name != nil && *changes.Name != "" && pythontext.TrimSpace(*changes.Name) == "" {
		writeFault(w, http.StatusBadRequest, "badRequest", "Volume type name can not be empty.")
		return
	}
	if changes.Name == nil && changes.Description == nil && changes.Public == nil {
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Specify volume type name, description, is_public or a combination thereof.")
		return
	}
	typeID := pathParam(r, "typeID")
	volumeType, err := h.service.UpdateVolumeType(typeID, changes)
	var exists app.VolumeTypeExistsError
	switch {
	case errors.Is(err, app.ErrVolumeTypeNotFound):
		writeVolumeTypeIDNotFound(w, typeID)
	case errors.As(err, &exists):
		writeFault(w, http.StatusConflict, "conflictingRequest", exists.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeJSON(w, http.StatusOK, struct {
			VolumeType volumeTypeBody `json:"volume_type"`
		}{VolumeType: volumeTypeView{allExtraSpecs: true}.describe(volumeType)})
	}
}

func (h handler) deleteVolumeType(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, volumeTypeDeletePolicy) {
		return
	}
	typeID := pathParam(r, "typeID")
	switch err := h.service.DeleteVolumeType(typeID); {
	case errors.Is(err, app.ErrVolumeTypeNotFound):
		writeVolumeTypeIDNotFound(w, typeID)
	case errors.Is(err, app.ErrDefaultVolumeTypeDeletion):
		writeFault(w, http.StatusBadRequest, "badRequest",
			"The volume type "+typeID+" is a default volume type and cannot be deleted.")
	case errors.Is(err, app.ErrVolumeTypeInUse):
		writeFault(w, http.StatusBadRequest, "badRequest", "Target volume type is still in use.")
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeEmptyBody(w, http.StatusAccepted)
	}
}

func (h handler) volumeTypeAction(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readSchemaBody(w, r)
	if !ok {
		return
	}
	if !checkActionPeek(w, r, projectID, body) {
		return
	}
	value, valid := decodeValidJSON(bytes.TrimSpace(body))
	if !valid || value.kind != kindObject || len(value.keys) != 1 {
		writeFault(w, http.StatusBadRequest, "badRequest", malformedBodyMessage)
		return
	}
	action := value.keys[0]
	var rule string
	var change func(string, string) error
	switch action {
	case "addProjectAccess":
		rule, change = volumeTypeAccessAddPolicy, h.service.AddVolumeTypeAccess
	case "removeProjectAccess":
		rule, change = volumeTypeAccessRemovePolicy, h.service.RemoveVolumeTypeAccess
	default:
		writeFault(w, http.StatusBadRequest, "badRequest", "There is no such action: "+action+
			". Verify the request body and Content-Type header and try again.")
		return
	}
	if !validateBody(w, body, typeAccessSchema(action)) || !h.authorize(w, r, projectID, rule) {
		return
	}
	typeID, project := pathParam(r, "typeID"), value.fields[action].fields["project"].text
	switch err := change(typeID, project); {
	case errors.Is(err, app.ErrVolumeTypeNotFound):
		writeVolumeTypeIDNotFound(w, typeID)
	case errors.Is(err, app.ErrPublicVolumeTypeAccess):
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Invalid volume type: Type access modification is not applicable to public volume type.")
	case errors.Is(err, app.ErrVolumeTypeAccessExists):
		writeFault(w, http.StatusConflict, "conflictingRequest",
			"Volume type access for "+typeID+" / "+project+" combination already exists.")
	case errors.Is(err, app.ErrVolumeTypeAccessNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"Volume type access not found for "+typeID+" / "+project+" combination.")
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeEmptyBody(w, http.StatusAccepted)
	}
}

type volumeTypeAccessBody struct {
	VolumeTypeID string `json:"volume_type_id"`
	ProjectID    string `json:"project_id"`
}

func (h handler) listVolumeTypeAccess(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, volumeTypeAccessListPolicy) {
		return
	}
	typeID := pathParam(r, "typeID")
	projects, err := h.service.VolumeTypeAccess(typeID)
	switch {
	case errors.Is(err, app.ErrVolumeTypeNotFound):
		writeVolumeTypeIDNotFound(w, typeID)
	case errors.Is(err, app.ErrPublicVolumeTypeAccess):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Access list not available for public volume types.")
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		access := make([]volumeTypeAccessBody, len(projects))
		for i, project := range projects {
			access[i] = volumeTypeAccessBody{VolumeTypeID: typeID, ProjectID: project}
		}
		writeJSON(w, http.StatusOK, struct {
			Access []volumeTypeAccessBody `json:"volume_type_access"`
		}{Access: access})
	}
}

func (h handler) createVolumeTypeExtraSpecs(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readSchemaBody(w, r)
	if !ok || !validateBody(w, body, extraSpecsCreateSchema) ||
		!h.authorize(w, r, projectID, volumeTypeExtraSpecCreatePolicy) {
		return
	}
	value, _ := decodeValidJSON(bytes.TrimSpace(body))
	typeID := pathParam(r, "typeID")
	if err := h.service.CreateVolumeTypeExtraSpecs(typeID, jsonSpecs(value.fields["extra_specs"])); err != nil {
		writeExtraSpecChangeError(w, typeID, err)
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(bytes.TrimSpace(body)))
}

func (h handler) updateVolumeTypeExtraSpec(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readSchemaBody(w, r)
	if !ok || !validateBody(w, body, groupSpecUpdateSchema) ||
		!h.authorize(w, r, projectID, volumeTypeExtraSpecUpdatePolicy) {
		return
	}
	typeID, key := pathParam(r, "typeID"), pathParam(r, "key")
	value, _ := decodeValidJSON(bytes.TrimSpace(body))
	specs := jsonSpecs(value)
	if _, present := specs[key]; !present {
		if err := h.service.CheckVolumeTypeChangeable(typeID); err != nil {
			writeExtraSpecChangeError(w, typeID, err)
			return
		}
		writeFault(w, http.StatusBadRequest, "badRequest", "Request body and URI mismatch")
		return
	}
	h.setExtraSpecs(w, typeID, specs, body)
}

func (h handler) setExtraSpecs(
	w http.ResponseWriter, typeID string, specs map[string]domain.NullableText, body json.RawMessage,
) {
	if err := h.service.SetVolumeTypeExtraSpecs(typeID, specs); err != nil {
		writeExtraSpecChangeError(w, typeID, err)
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(bytes.TrimSpace(body)))
}

func (h handler) deleteVolumeTypeExtraSpec(w http.ResponseWriter, r *http.Request, projectID string) {
	typeID, key := pathParam(r, "typeID"), pathParam(r, "key")
	if _, ok := h.requireVisibleVolumeType(w, r, projectID, typeID); !ok ||
		!h.authorize(w, r, projectID, volumeTypeExtraSpecDeletePolicy) {
		return
	}
	switch err := h.service.DeleteVolumeTypeExtraSpec(typeID, key); {
	case errors.Is(err, app.ErrVolumeTypeExtraSpecNotFound):
		writeExtraSpecNotFound(w, typeID, key)
	case err != nil:
		writeExtraSpecChangeError(w, typeID, err)
	default:
		writeEmptyJSON(w, http.StatusAccepted)
	}
}

func writeExtraSpecChangeError(w http.ResponseWriter, typeID string, err error) {
	switch {
	case errors.Is(err, app.ErrVolumeTypeInUse):
		writeFault(w, http.StatusBadRequest, "badRequest", "Volume Type is currently in use.")
	case errors.Is(err, app.ErrVolumeTypeNotFound):
		writeVolumeTypeIDNotFound(w, typeID)
	case errors.Is(err, app.ErrCacheableMultiattach):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	}
}

func optionalJSONText(value *jsonValue) *string {
	if value == nil || value.kind != kindString {
		return nil
	}
	text := value.text
	return &text
}

func jsonSpecs(value *jsonValue) map[string]domain.NullableText {
	if value == nil || value.kind != kindObject {
		return nil
	}
	specs := make(map[string]domain.NullableText, len(value.keys))
	for _, key := range value.keys {
		field := value.fields[key]
		specs[key] = domain.NullableText{Value: field.text, Valid: field.kind == kindString}
	}
	return specs
}
