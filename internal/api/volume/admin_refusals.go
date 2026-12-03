package volume

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	clustersPath            = projectPath + "/clusters"
	manageableVolumesPath   = projectPath + "/manageable_volumes"
	manageableSnapshotsPath = projectPath + "/manageable_snapshots"
	servicesPath            = projectPath + "/os-services"
)

const (
	metadataKeySource = `^[a-zA-Z0-9-_:. /]{1,255}$`
	cinderHostSource  = `^[a-zA-Z0-9-._#@:/+\[\]]*$`
	hostnameSource    = `^[a-zA-Z0-9-._#@:/+]*$`
	serviceIDSource   = `^[0-9]*$`
)

var (
	metadataKeyPattern = regexp.MustCompile(`^[a-zA-Z0-9\-_:. /]{1,255}\n?$`)
	cinderHostPattern  = regexp.MustCompile(`^[a-zA-Z0-9\-._#@:/+\[\]]*\n?$`)
	hostnamePattern    = regexp.MustCompile(`^[a-zA-Z0-9\-._#@:/+]*\n?$`)
	serviceIDPattern   = regexp.MustCompile(`^[0-9]*\n?$`)
)

func (h handler) registerAdminRefusalRoutes(router chi.Router) {
	router.Get(clustersPath, h.withProject(fromVersion(3, 7, refusePolicy("clusters:get_all"))))
	router.Get(clustersPath+"/detail", h.withProject(fromVersion(3, 7, refusePolicy("clusters:get_all"))))
	router.Get(clustersPath+"/{clusterName}", h.withProject(fromVersion(3, 7, refusePolicy("clusters:get"))))
	router.Put(clustersPath+"/enable", h.withProject(refuseValidBody(7, enableClusterSchema, "clusters:update")))
	router.Put(clustersPath+"/disable", h.withProject(refuseValidBody(7, disableClusterSchema, "clusters:update")))

	listVolumes := fromVersion(3, 8, refusePolicy("volume_extension:list_manageable"))
	router.Get(manageableVolumesPath, h.withProject(listVolumes))
	router.Get(manageableVolumesPath+"/detail", h.withProject(listVolumes))
	router.Post(manageableVolumesPath, h.withProject(manageVolume))
	listSnapshots := fromVersion(3, 8, refusePolicy("snapshot_extension:list_manageable"))
	router.Get(manageableSnapshotsPath, h.withProject(listSnapshots))
	router.Get(manageableSnapshotsPath+"/detail", h.withProject(listSnapshots))
	router.Post(manageableSnapshotsPath, h.withProject(h.manageSnapshot))

	router.Post(projectPath+"/workers/cleanup",
		h.withProject(refuseValidBody(24, workerCleanupSchema, "workers:cleanup")))
	router.Put(servicesPath+"/set-log",
		h.withProject(refuseValidBody(32, setLogSchema, "volume_extension:services:update")))
	router.Put(servicesPath+"/get-log",
		h.withProject(refuseValidBody(32, getLogSchema, "volume_extension:services:update")))
}

func refusePolicy(rule string) projectHandler {
	return func(w http.ResponseWriter, _ *http.Request, _ string) {
		writePolicyRefusal(w, rule)
	}
}

func refuseValidBody(minor int, schema schemaRule, rule string) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, _ string) {
		body, ok := readSchemaBody(w, r)
		if !ok || !versionAllows(w, r, 3, minor) || !validateBody(w, body, schema) {
			return
		}
		writePolicyRefusal(w, rule)
	}
}

func manageVolume(w http.ResponseWriter, r *http.Request, _ string) {
	body, ok := readSchemaBody(w, r)
	if !ok {
		return
	}
	schema := manageVolumeSchema
	if volumeVersion(r).AtLeast(3, 16) {
		schema = manageClusterVolumeSchema
	}
	if !validateBody(w, body, schema) || !versionAllows(w, r, 3, 8) {
		return
	}
	writePolicyRefusal(w, "volume_extension:volume_manage")
}

func (h handler) manageSnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readSchemaBody(w, r)
	if !ok || !validateBody(w, body, manageSnapshotSchema) || !versionAllows(w, r, 3, 8) {
		return
	}
	var request struct {
		Snapshot struct {
			VolumeID string `json:"volume_id"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	volumeID := request.Snapshot.VolumeID
	_, err := h.service.Lookup(projectID, volumeID)
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume "+volumeID+" could not be found.")
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writePolicyRefusal(w, "snapshot_extension:snapshot_manage")
	}
}

func readSchemaBody(w http.ResponseWriter, r *http.Request) (json.RawMessage, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBody))
	if err != nil {
		var sizeError *http.MaxBytesError
		if errors.As(err, &sizeError) {
			writeFault(w, http.StatusRequestEntityTooLarge, "overLimit", "The request is too large.")
			return nil, false
		}
		writeFault(w, http.StatusBadRequest, "badRequest", "Unable to read the request.")
		return nil, false
	}
	contentTypes, typed := r.Header["Content-Type"]
	if len(data) == 0 || !typed {
		return nil, true
	}
	mediaType, _, err := mime.ParseMediaType(strings.Join(contentTypes, ","))
	if err != nil || (mediaType != "application/json" && mediaType != "application/vnd.openstack.volume+json") {
		writeFault(w, http.StatusUnsupportedMediaType, "badMediaType", "Unsupported Content-Type")
		return nil, false
	}
	if !json.Valid(data) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Malformed request body")
		return nil, false
	}
	return data, true
}

func validateBody(w http.ResponseWriter, body json.RawMessage, schema schemaRule) bool {
	if body == nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return false
	}
	if failure := schema(body); failure != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", failure.String())
		return false
	}
	return true
}

var (
	nullableText   = allOf(typed("string", "null"), maxLength(255))
	cinderHostRule = allOf(typed("string", "null"), minLength(1), maxLength(255),
		matches(cinderHostPattern, cinderHostSource))
	hostnameRule = allOf(typed("string", "null"), minLength(1), maxLength(255),
		matches(hostnamePattern, hostnameSource))
	cinderBooleanRule = allOf(typed("boolean", "string"), enum(cinderBooleanEnum, func(raw json.RawMessage) bool {
		_, valid := parseCinderBoolean(raw)
		return valid
	}))
	metadataRule  = allOf(typed("object", "null"), metadataEntries(allOf(typed("string"), maxLength(255))))
	logBinaryRule = allOf(typed("string"),
		stringEnum("cinder-scheduler", "cinder-volume", "cinder-backup", "cinder-api", "", "*"))
)

var enableClusterSchema = object([]schemaField{
	{"name", allOf(typed("string"), minLength(1), maxLength(255), nameFormat)},
	{"binary", nullableText},
}, "name")

var disableClusterSchema = object([]schemaField{
	{"name", allOf(typed("string"), minLength(1), maxLength(255), nameFormat)},
	{"binary", nullableText},
	{"disabled_reason", allOf(typed("string", "null"), disabledReasonFormat)},
}, "name")

var workerCleanupSchema = object([]schemaField{
	{"cluster_name", hostnameRule},
	{"disabled", cinderBooleanRule},
	{"host", hostnameRule},
	{"is_up", cinderBooleanRule},
	{"binary", stringEnum("cinder-volume", "cinder-scheduler")},
	{"resource_id", oneOf(typed("null"), allOf(typed("string"), uuidFormat))},
	{"resource_type", allOf(typed("string", "null"), maxLength(40))},
	{"service_id", allOf(typed("integer", "string", "null"), matches(serviceIDPattern, serviceIDSource),
		maxLength(11))},
})

var setLogSchema = object([]schemaField{
	{"binary", logBinaryRule},
	{"server", nullableText},
	{"prefix", nullableText},
	{"level", allOf(typed("string", "null"), levelFormat)},
})

var getLogSchema = object([]schemaField{
	{"binary", logBinaryRule},
	{"server", nullableText},
	{"prefix", nullableText},
})

var manageVolumeFields = []schemaField{
	{"description", nullableText},
	{"availability_zone", nullableText},
	{"bootable", cinderBooleanRule},
	{"volume_type", nullableText},
	{"name", nullableText},
	{"host", cinderHostRule},
	{"ref", typed("object", "string")},
	{"metadata", metadataRule},
}

var manageVolumeSchema = object([]schemaField{
	{"volume", object(manageVolumeFields, "ref")},
}, "volume")

var manageClusterVolumeSchema = object([]schemaField{
	{"volume", object(append(slices.Clone(manageVolumeFields), schemaField{"cluster", nullableText}), "ref")},
}, "volume")

var manageSnapshotSchema = object([]schemaField{
	{"type", func(json.RawMessage) *schemaFailure { return nil }},
	{"snapshot", object([]schemaField{
		{"description", nullableText},
		{"metadata", metadataRule},
		{"name", nullableText},
		{"volume_id", allOf(typed("string"), uuidFormat)},
		{"ref", typed("object", "null", "string")},
	}, "ref", "volume_id")},
}, "snapshot")

type schemaFailure struct {
	field   string
	value   json.RawMessage
	message string
	detail  string
}

func (f schemaFailure) String() string {
	switch {
	case f.detail != "":
		return f.detail
	case f.field != "":
		return invalidActionInput(f.field, f.value, f.message)
	default:
		return f.message
	}
}

type schemaRule func(json.RawMessage) *schemaFailure

type schemaField struct {
	name string
	rule schemaRule
}

type jsonMember struct {
	key   string
	value json.RawMessage
}

func failure(raw json.RawMessage, message string) *schemaFailure {
	return &schemaFailure{value: raw, message: pythonRepr(raw) + " " + message}
}

func allOf(rules ...schemaRule) schemaRule {
	return func(raw json.RawMessage) *schemaFailure {
		for _, rule := range rules {
			if found := rule(raw); found != nil {
				return found
			}
		}
		return nil
	}
}

func object(fields []schemaField, required ...string) schemaRule {
	return allOf(typed("object"), properties(fields), requiredFields(required), closedFields(fields))
}

func typed(types ...string) schemaRule {
	quoted := make([]string, len(types))
	for i, name := range types {
		quoted[i] = pythonString(name)
	}
	return func(raw json.RawMessage) *schemaFailure {
		if slices.Contains(types, jsonKind(raw)) {
			return nil
		}
		return failure(raw, "is not of type "+strings.Join(quoted, ", "))
	}
}

func minLength(limit int) schemaRule {
	return func(raw json.RawMessage) *schemaFailure {
		if text, ok := jsonString(raw); ok && utf8.RuneCountInString(text) < limit {
			if limit == 1 {
				return failure(raw, "should be non-empty")
			}
			return failure(raw, "is too short")
		}
		return nil
	}
}

func maxLength(limit int) schemaRule {
	return func(raw json.RawMessage) *schemaFailure {
		if text, ok := jsonString(raw); ok && utf8.RuneCountInString(text) > limit {
			return failure(raw, "is too long")
		}
		return nil
	}
}

func matches(pattern *regexp.Regexp, source string) schemaRule {
	return func(raw json.RawMessage) *schemaFailure {
		if text, ok := jsonString(raw); ok && !pattern.MatchString(text) {
			return failure(raw, "does not match "+pythonString(source))
		}
		return nil
	}
}

func enum(display string, allowed func(json.RawMessage) bool) schemaRule {
	return func(raw json.RawMessage) *schemaFailure {
		if allowed(raw) {
			return nil
		}
		return failure(raw, "is not one of "+display)
	}
}

func stringEnum(values ...string) schemaRule {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = pythonString(value)
	}
	return enum("["+strings.Join(quoted, ", ")+"]", func(raw json.RawMessage) bool {
		text, ok := jsonString(raw)
		return ok && slices.Contains(values, text)
	})
}

func oneOf(rules ...schemaRule) schemaRule {
	return func(raw json.RawMessage) *schemaFailure {
		for _, rule := range rules {
			if rule(raw) == nil {
				return nil
			}
		}
		return failure(raw, "is not valid under any of the given schemas")
	}
}

func nameFormat(raw json.RawMessage) *schemaFailure {
	if text, ok := jsonString(raw); ok && pythonStrip(text) == "" {
		return &schemaFailure{detail: "An invalid 'name' value was provided. The 'name' can not be empty."}
	}
	return nil
}

func disabledReasonFormat(raw json.RawMessage) *schemaFailure {
	text, ok := jsonString(raw)
	if !ok || text == "" {
		return nil
	}
	if length := utf8.RuneCountInString(pythonStrip(text)); length < 1 || length > 255 {
		return failure(raw, "is not a 'disabled_reason'")
	}
	return nil
}

func levelFormat(raw json.RawMessage) *schemaFailure {
	text, _ := jsonString(raw)
	if slices.Contains([]string{"INFO", "WARNING", "ERROR", "DEBUG"}, strings.ToUpper(text)) {
		return nil
	}
	return &schemaFailure{detail: "Invalid input received: " + text + " is not a valid log level."}
}

func uuidFormat(raw json.RawMessage) *schemaFailure {
	if text, ok := jsonString(raw); ok && isUUIDLike(text) {
		return nil
	}
	return failure(raw, "is not a 'uuid'")
}

func properties(fields []schemaField) schemaRule {
	return func(raw json.RawMessage) *schemaFailure {
		members, ok := jsonMembers(raw)
		if !ok {
			return nil
		}
		for _, field := range fields {
			index := slices.IndexFunc(members, func(member jsonMember) bool { return member.key == field.name })
			if index < 0 {
				continue
			}
			if found := field.rule(members[index].value); found != nil {
				if found.field == "" {
					found.field = field.name
				}
				return found
			}
		}
		return nil
	}
}

func requiredFields(names []string) schemaRule {
	return func(raw json.RawMessage) *schemaFailure {
		members, ok := jsonMembers(raw)
		if !ok {
			return nil
		}
		for _, name := range names {
			if !slices.ContainsFunc(members, func(member jsonMember) bool { return member.key == name }) {
				return &schemaFailure{value: raw, message: pythonString(name) + " is a required property"}
			}
		}
		return nil
	}
}

func closedFields(fields []schemaField) schemaRule {
	return func(raw json.RawMessage) *schemaFailure {
		members, _ := jsonMembers(raw)
		var extras []string
		for _, member := range members {
			if !slices.ContainsFunc(fields, func(field schemaField) bool { return field.name == member.key }) {
				extras = append(extras, member.key)
			}
		}
		if len(extras) == 0 {
			return nil
		}
		slices.Sort(extras)
		verb := "was"
		if len(extras) > 1 {
			verb = "were"
		}
		return &schemaFailure{value: raw, message: "Additional properties are not allowed (" +
			quotedList(extras) + " " + verb + " unexpected)"}
	}
}

func metadataEntries(valueRule schemaRule) schemaRule {
	return func(raw json.RawMessage) *schemaFailure {
		members, _ := jsonMembers(raw)
		var extras []string
		for _, member := range members {
			if !metadataKeyPattern.MatchString(member.key) {
				extras = append(extras, member.key)
				continue
			}
			if found := valueRule(member.value); found != nil {
				if found.field == "" {
					found.field = member.key
				}
				return found
			}
		}
		if len(extras) == 0 {
			return nil
		}
		slices.Sort(extras)
		verb := "does"
		if len(extras) > 1 {
			verb = "do"
		}
		return &schemaFailure{value: raw, message: quotedList(extras) + " " + verb +
			" not match any of the regexes: " + pythonString(metadataKeySource)}
	}
}

func quotedList(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = pythonString(value)
	}
	return strings.Join(quoted, ", ")
}

func jsonKind(raw json.RawMessage) string {
	text := bytes.TrimSpace(raw)
	if len(text) == 0 {
		return ""
	}
	switch text[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	if bytes.ContainsAny(text, ".eE") {
		return "number"
	}
	return "integer"
}

func jsonMembers(raw json.RawMessage) ([]jsonMember, bool) {
	if jsonKind(raw) != "object" {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if _, err := decoder.Token(); err != nil {
		return nil, false
	}
	var members []jsonMember
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, false
		}
		key, _ := token.(string)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, false
		}
		if index := slices.IndexFunc(members, func(member jsonMember) bool { return member.key == key }); index >= 0 {
			members[index].value = value
			continue
		}
		members = append(members, jsonMember{key: key, value: value})
	}
	return members, true
}

func pythonStrip(text string) string {
	return strings.TrimFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
	})
}
