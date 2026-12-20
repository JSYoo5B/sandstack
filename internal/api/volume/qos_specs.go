package volume

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const (
	qosSpecsCollection   = "qos-specs"
	qosSpecsPath         = projectPath + "/" + qosSpecsCollection
	qosSpecPath          = qosSpecsPath + "/{qosID}"
	qosSpecsGetAllPolicy = "volume_extension:qos_specs_manage:get_all"
	qosSpecsGetPolicy    = "volume_extension:qos_specs_manage:get"
	qosSpecsCreatePolicy = "volume_extension:qos_specs_manage:create"
	qosSpecsUpdatePolicy = "volume_extension:qos_specs_manage:update"
	qosSpecsDeletePolicy = "volume_extension:qos_specs_manage:delete"
)

var (
	qosSpecsCreateSchema = envelopeSchema("qos_specs", schemaOf(typeIs("object"), properties(
		property("name", schemaOf(typeIs("string"), formatIs("name_skip_leading_trailing_spaces", trimmedName))),
	), required("name")))
	qosSpecsUpdateSchema = envelopeSchema("qos_specs", typeCreateExtraSpecsSchema)
	qosSpecsUnsetSchema  = envelopeSchema("keys", schemaOf(typeIs("array"),
		items(schemaOf(typeIs("string"), minLength(1), maxLength(maxVolumeTextLength))), uniqueItems()))
	qosSpecsAttributes = []string{
		"created_at", "updated_at", "deleted_at", "deleted", "id", "specs_id", "key", "value",
	}
	qosSpecsListControls = []string{"marker", "limit", "offset", "sort", "sort_key", "sort_dir"}
)

type qosSpecsBody struct {
	ID       string             `json:"id"`
	Name     string             `json:"name"`
	Consumer string             `json:"consumer"`
	Specs    map[string]*string `json:"specs"`
}

func (h handler) registerQoSSpecsRoutes(router chi.Router) {
	router.Get(qosSpecsPath, h.withProject(h.listQoSSpecs))
	router.Post(qosSpecsPath, h.withProject(h.createQoSSpecs))
	router.Get(qosSpecPath, h.withProject(h.showQoSSpecs))
	router.Put(qosSpecPath, h.withProject(h.updateQoSSpecs))
	router.Delete(qosSpecPath, h.withProject(h.deleteQoSSpecs))
	router.Put(qosSpecPath+"/delete_keys", h.withProject(h.deleteQoSSpecsKeys))
}

func (h handler) listQoSSpecs(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, qosSpecsGetAllPolicy) {
		return
	}
	options, fault := parseQoSSpecsList(orderedQuery(r.URL.RawQuery))
	if fault != nil {
		writeFault(w, fault.status, fault.kind, fault.message)
		return
	}
	page, err := h.service.ListQoSSpecs(options)
	if errors.Is(err, app.ErrQoSSpecsNotFound) {
		writeQoSSpecsNotFound(w, *options.Marker)
		return
	}
	response := struct {
		QoSSpecs []qosSpecsBody `json:"qos_specs"`
		Links    []volumeLink   `json:"qos_specs_links,omitempty"`
	}{QoSSpecs: make([]qosSpecsBody, len(page.Specs))}
	for i, specs := range page.Specs {
		response.QoSSpecs[i] = describeQoSSpecs(specs)
	}
	if query, err := url.ParseQuery(r.URL.RawQuery); err == nil {
		response.Links = h.detailListLinks(r, query, Path+projectLinkPath(r)+"/"+qosSpecsCollection, page.NextMarker)
	}
	writeJSON(w, http.StatusOK, response)
}

func parseQoSSpecsList(params []queryParam) (app.QoSSpecsListOptions, *messageFault) {
	options := app.QoSSpecsListOptions{Limit: maxDetailPageLimit, Filters: map[string]string{}}
	if text, ok := messageQueryParam(params, "limit"); ok {
		limit, err := parseLimitParam(text)
		if err != nil {
			return options, badMessageQuery(err.Error())
		}
		options.Limit = min(limit, maxDetailPageLimit)
	}
	if marker, ok := messageQueryParam(params, "marker"); ok {
		options.Marker = &marker
	}
	if text, ok := messageQueryParam(params, "offset"); ok {
		offset, err := parseVolumeListOffset(text)
		if err != nil {
			return options, badMessageQuery(err.Error())
		}
		options.Offset = offset
	}
	sortKeys, sortDirs, fault := messageSortParams(params)
	if fault != nil {
		return options, fault
	}
	if fault := checkSortDirections(sortDirs); fault != nil {
		return options, fault
	}
	for _, param := range params {
		if !slices.Contains(qosSpecsListControls, param.key) {
			options.Filters[param.key] = param.value
		}
	}
	for key := range options.Filters {
		if !slices.Contains(qosSpecsAttributes, strings.TrimRight(key, "~")) {
			options.MatchNothing = true
		}
	}
	if options.MatchNothing {
		return options, nil
	}
	return options, checkSortKeys(sortKeys, qosSpecsAttributes)
}

func (h handler) createQoSSpecs(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readValidBody(w, r, qosSpecsCreateSchema)
	if !ok || !h.authorize(w, r, projectID, qosSpecsCreatePolicy) {
		return
	}
	fields := body.fields["qos_specs"]
	specs := map[string]domain.NullableText{}
	for _, key := range fields.keys {
		if key == "name" {
			continue
		}
		value := fields.fields[key]
		if message := qosSpecLengthError(key, value); message != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: "+message)
			return
		}
		specs[key] = domain.NullableText{Value: value.text, Valid: value.kind == kindString}
	}
	created, err := h.service.CreateQoSSpecs(pythontext.TrimSpace(fields.fields["name"].text), specs)
	var exists app.QoSSpecsExistsError
	switch {
	case errors.As(err, &exists):
		writeFault(w, http.StatusConflict, "conflictingRequest", exists.Error())
	case errors.Is(err, app.ErrInvalidQoSConsumer):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid qos specs: "+err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		h.writeQoSSpecsDetail(w, r, created)
	}
}

func qosSpecLengthError(key string, value *jsonValue) string {
	if length := utf8.RuneCountInString(key); length < 1 || length > maxVolumeTextLength {
		return qosLengthMessage(`Key "`+key+`"`, length, 1)
	}
	switch value.kind {
	case kindNull:
		return ""
	case kindString:
		if length := utf8.RuneCountInString(value.text); length > maxVolumeTextLength {
			return qosLengthMessage(`Value for key "`+key+`"`, length, 0)
		}
		return ""
	}
	return `Value for key "` + key + `" is not a string or unicode`
}

func qosLengthMessage(name string, length, minimum int) string {
	if length < minimum {
		return name + " has " + strconv.Itoa(length) + " characters, less than " + strconv.Itoa(minimum) + "."
	}
	return name + " has " + strconv.Itoa(length) + " characters, more than " + strconv.Itoa(maxVolumeTextLength) + "."
}

func (h handler) showQoSSpecs(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, qosSpecsGetPolicy) {
		return
	}
	id := pathParam(r, "qosID")
	specs, err := h.service.GetQoSSpecs(id)
	if err != nil {
		writeQoSSpecsNotFound(w, id)
		return
	}
	h.writeQoSSpecsDetail(w, r, specs)
}

func (h handler) updateQoSSpecs(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readValidBody(w, r, qosSpecsUpdateSchema)
	if !ok || !h.authorize(w, r, projectID, qosSpecsUpdatePolicy) {
		return
	}
	id := pathParam(r, "qosID")
	err := h.service.UpdateQoSSpecs(id, jsonSpecs(body.fields["qos_specs"]))
	switch {
	case errors.Is(err, app.ErrQoSSpecsNotFound):
		writeQoSSpecsNotFound(w, id)
	case errors.Is(err, app.ErrInvalidQoSConsumer):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid qos specs: "+err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeJSON(w, http.StatusOK, body.raw)
	}
}

func (h handler) deleteQoSSpecs(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, qosSpecsDeletePolicy) {
		return
	}
	query, _ := url.ParseQuery(r.URL.RawQuery)
	if values, present := query["force"]; present {
		force := values[len(values)-1]
		if _, valid := parseBoolString(strings.ToLower(force)); !valid {
			writeFault(w, http.StatusBadRequest, "badRequest", "Value '"+force+"' for 'force' is not a boolean.")
			return
		}
	}
	id := pathParam(r, "qosID")
	if err := h.service.DeleteQoSSpecs(id); err != nil {
		writeQoSSpecsNotFound(w, id)
		return
	}
	writeEmptyBody(w, http.StatusAccepted)
}

func (h handler) deleteQoSSpecsKeys(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readValidBody(w, r, qosSpecsUnsetSchema)
	if !ok || !h.authorize(w, r, projectID, qosSpecsDeletePolicy) {
		return
	}
	var keys []string
	for _, item := range body.fields["keys"].items {
		keys = append(keys, item.text)
	}
	id := pathParam(r, "qosID")
	err := h.service.DeleteQoSSpecsKeys(id, keys)
	var missingKey app.QoSSpecsKeyNotFoundError
	switch {
	case errors.As(err, &missingKey):
		writeFault(w, http.StatusNotFound, "itemNotFound", missingKey.Error())
	case err != nil:
		writeQoSSpecsNotFound(w, id)
	default:
		writeEmptyBody(w, http.StatusAccepted)
	}
}

func (h handler) writeQoSSpecsDetail(w http.ResponseWriter, r *http.Request, specs domain.QoSSpecs) {
	resourcePath := projectLinkPath(r) + "/" + qosSpecsCollection + "/" + specs.ID
	writeJSON(w, http.StatusOK, struct {
		QoSSpecs qosSpecsBody `json:"qos_specs"`
		Links    []volumeLink `json:"links"`
	}{
		QoSSpecs: describeQoSSpecs(specs),
		Links: []volumeLink{
			{Href: h.endpointURL(r, Path+resourcePath), Rel: "self"},
			{Href: h.endpointURL(r, serviceRoot+resourcePath), Rel: "bookmark"},
		},
	})
}

func describeQoSSpecs(specs domain.QoSSpecs) qosSpecsBody {
	body := qosSpecsBody{ID: specs.ID, Name: specs.Name, Consumer: specs.Consumer, Specs: map[string]*string{}}
	for key, value := range specs.Specs {
		if value.Valid {
			text := value.Value
			body.Specs[key] = &text
		} else {
			body.Specs[key] = nil
		}
	}
	return body
}

func writeQoSSpecsNotFound(w http.ResponseWriter, id string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "No such QoS spec "+id+".")
}
