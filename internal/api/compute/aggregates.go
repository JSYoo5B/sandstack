package compute

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const (
	aggregateUUIDMicroversion = 41
	aggregatePolicyPrefix     = "os_compute_api:os-aggregates:"
)

const invalidSpacedNameMessage = "An invalid 'name' value was provided. The name must be: " +
	"printable characters with at least one non space character"

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/aggregates.py#L19-L77
var (
	aggregateName = schema{typeRule("string"), nameFormatRule(), minLengthRule(1), maxLengthRule(255)}

	spacedAggregateName = schema{typeRule("string"), spacedNameRule(), minLengthRule(1), maxLengthRule(255)}

	aggregateZone = schema{aggregateZoneRule()}

	aggregateCreateSchema = envelopeSchema("aggregate", schema{
		typeRule("object"),
		propertiesRule(property{"name", aggregateName}, property{"availability_zone", aggregateZone}),
		requiredRule("name"),
		closedRule("name", "availability_zone"),
	})

	aggregateUpdateSchema = envelopeSchema("aggregate", schema{
		typeRule("object"),
		propertiesRule(property{"name", spacedAggregateName}, property{"availability_zone", aggregateZone}),
		closedRule("name", "availability_zone"),
		anyPropertyRule("name", "availability_zone"),
	})
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/aggregates.py#L80-L134
var aggregateActionSchemas = map[string]schema{
	"add_host":    aggregateHostSchema("add_host"),
	"remove_host": aggregateHostSchema("remove_host"),
	"set_metadata": envelopeSchema("set_metadata", schema{
		typeRule("object"),
		propertiesRule(property{"metadata", schema{
			typeRule("object"),
			patternPropertiesRule(extraSpecKeyPattern, schema{typeRule("string", "null"), maxLengthRule(255)}),
			closedPatternRule(extraSpecKeyPattern),
		}}),
		requiredRule("metadata"),
		closedRule("metadata"),
	}),
}

func aggregateHostSchema(action string) schema {
	return envelopeSchema(action, schema{
		typeRule("object"),
		propertiesRule(property{"host", fqdnParameter}),
		requiredRule("host"),
		closedRule("host"),
	})
}

func spacedNameRule() schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyString || validSpacedName(value.text) {
			return nil
		}
		return &schemaError{path: path, instance: value, cause: invalidSpacedNameMessage}
	}
}

func validSpacedName(name string) bool {
	visible := false
	for _, r := range strings.TrimSuffix(name, "\n") {
		if !novaPrintable(r) {
			return false
		}
		visible = visible || !unicode.Is(unicode.Zs, r)
	}
	return visible
}

func aggregateZoneRule() schemaRule {
	named := schema{typeRule("string"), minLengthRule(1), maxLengthRule(255)}
	return func(value pyValue, path []string) *schemaError {
		if value.kind == pyNull || (named.check(value, path) == nil &&
			validNovaName(value.text) && !strings.Contains(value.text, ":")) {
			return nil
		}
		return invalid(value, path, "%s is not valid under any of the given schemas", value.repr())
	}
}

func anyPropertyRule(names ...string) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		for _, name := range names {
			if _, ok := value.field(name); ok {
				return nil
			}
		}
		return invalid(value, path, "%s is not valid under any of the given schemas", value.repr())
	}
}

type aggregateBody struct {
	ID               int     `json:"id"`
	Name             string  `json:"name"`
	AvailabilityZone *string `json:"availability_zone"`
	CreatedAt        string  `json:"created_at"`
	UpdatedAt        *string `json:"updated_at"`
	DeletedAt        *string `json:"deleted_at"`
	Deleted          bool    `json:"deleted"`
}

type aggregateResponse struct {
	Aggregate any `json:"aggregate"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/aggregates.py#L270-L291
func describeAggregate(aggregate domaincompute.Aggregate, version microversion, members bool) any {
	body := aggregateBody{
		ID: aggregate.ID, Name: aggregate.Name,
		CreatedAt: aggregate.CreatedAt.UTC().Format(actionTimeLayout),
	}
	if zone, ok := aggregate.Metadata[domaincompute.AggregateZoneKey]; ok {
		body.AvailabilityZone = &zone
	}
	if aggregate.UpdatedAt != nil {
		updated := aggregate.UpdatedAt.UTC().Format(actionTimeLayout)
		body.UpdatedAt = &updated
	}
	var fields []viewField
	if members {
		fields = []viewField{{key: "hosts", value: aggregate.Hosts}, {key: "metadata", value: aggregate.Metadata}}
	}
	if version.atLeast(aggregateUUIDMicroversion) {
		fields = append(fields, viewField{key: "uuid", value: aggregate.UUID})
	}
	return versionedView(body, fields)
}

func (h handler) authorizeAggregate(w http.ResponseWriter, scope requestScope, action string) bool {
	rule := aggregatePolicyPrefix + action
	if action == "images" {
		rule = "compute:aggregates:images"
	}
	return h.authorize(w, scope, rule, policy.Target{})
}

func (h handler) listAggregates(w http.ResponseWriter, _ *http.Request, scope requestScope) {
	if !h.authorizeAggregate(w, scope, "index") {
		return
	}
	aggregates := h.aggregates.List()
	response := struct {
		Aggregates []any `json:"aggregates"`
	}{Aggregates: make([]any, len(aggregates))}
	for i, aggregate := range aggregates {
		response.Aggregates[i] = describeAggregate(aggregate, scope.version, true)
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) createAggregate(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "aggregate")
	if !ok || !validateNovaBody(w, body, aggregateCreateSchema) || !h.authorizeAggregate(w, scope, "create") {
		return
	}
	fields, _ := body.field("aggregate")
	name, _ := fields.field("name")
	zone, _ := fields.field("availability_zone")
	normalized := pythontext.TrimSpace(name.text)
	aggregate, err := h.aggregates.Create(normalized, pythontext.TrimSpace(zone.text))
	if err != nil {
		writeAggregateError(w, err, "", domaincompute.Aggregate{Name: normalized}, aggregateEdit)
		return
	}
	writeJSON(w, http.StatusOK, aggregateResponse{describeAggregate(aggregate, scope.version, false)})
}

func (h handler) showAggregate(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorizeAggregate(w, scope, "show") {
		return
	}
	rawID := pathParam(r, "aggregateID")
	id, ok := parseAggregateID(w, rawID)
	if !ok {
		return
	}
	aggregate, err := h.aggregates.Get(id)
	if err != nil {
		writeAggregateError(w, err, rawID, aggregate, aggregateEdit)
		return
	}
	writeJSON(w, http.StatusOK, aggregateResponse{describeAggregate(aggregate, scope.version, true)})
}

func (h handler) updateAggregate(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "aggregate")
	if !ok || !validateNovaBody(w, body, aggregateUpdateSchema) || !h.authorizeAggregate(w, scope, "update") {
		return
	}
	fields, _ := body.field("aggregate")
	var update appcompute.AggregateUpdate
	if name, present := fields.field("name"); present {
		normalized := pythontext.TrimSpace(name.text)
		update.Name = &normalized
	}
	if zone, present := fields.field("availability_zone"); present {
		update.SetZone, update.Zone = true, zone.text
	}
	rawID := pathParam(r, "aggregateID")
	id, ok := parseAggregateID(w, rawID)
	if !ok {
		return
	}
	aggregate, err := h.aggregates.Update(id, update)
	if err != nil {
		if update.Name != nil && errors.Is(err, appcompute.ErrAggregateNameExists) {
			aggregate.Name = *update.Name
		}
		writeAggregateError(w, err, rawID, aggregate, aggregateEdit)
		return
	}
	writeJSON(w, http.StatusOK, aggregateResponse{describeAggregate(aggregate, scope.version, true)})
}

func (h handler) deleteAggregate(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorizeAggregate(w, scope, "delete") {
		return
	}
	rawID := pathParam(r, "aggregateID")
	id, ok := parseAggregateID(w, rawID)
	if !ok {
		return
	}
	if err := h.aggregates.Delete(id); err != nil {
		writeAggregateError(w, err, rawID, domaincompute.Aggregate{}, aggregateDeletion)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeEmpty(w, http.StatusOK)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/aggregates.py#L175-L268
func (h handler) aggregateAction(w http.ResponseWriter, r *http.Request, scope requestScope) {
	action, body, ok := readAction(w, r, "aggregate action")
	if !ok {
		return
	}
	rules, known := aggregateActionSchemas[action]
	if !known {
		writeFault(w, http.StatusBadRequest, "badRequest", "There is no such action: "+action)
		return
	}
	if !validateNovaBody(w, body, rules) || !h.authorizeAggregate(w, scope, action) {
		return
	}
	rawID := pathParam(r, "aggregateID")
	id, ok := parseAggregateID(w, rawID)
	if !ok {
		return
	}
	arguments := body.fields[action].fields
	host := arguments["host"].text
	var aggregate domaincompute.Aggregate
	var err error
	switch action {
	case "add_host":
		aggregate, err = h.aggregates.AddHost(id, host)
		if errors.Is(err, appcompute.ErrComputeHostNotFound) {
			writeFault(w, http.StatusNotFound, "itemNotFound", "Compute host "+host+" could not be found.")
			return
		}
		if errors.Is(err, appcompute.ErrAggregateHostExists) {
			writeFault(w, http.StatusConflict, "conflictingRequest",
				"Aggregate "+strconv.Itoa(aggregate.ID)+" already has host "+host+".")
			return
		}
		if err != nil {
			writeAggregateError(w, err, rawID, aggregate, aggregateAdd)
			return
		}
	case "remove_host":
		aggregate, err = h.aggregates.RemoveHost(id, host)
		if errors.Is(err, appcompute.ErrComputeHostNotFound) || errors.Is(err, appcompute.ErrAggregateNotFound) ||
			errors.Is(err, appcompute.ErrAggregateHostNotFound) {
			writeFault(w, http.StatusNotFound, "itemNotFound",
				"Cannot remove host "+host+" in aggregate "+rawID)
			return
		}
		if err != nil {
			writeAggregateError(w, err, rawID, aggregate, aggregateRemove)
			return
		}
	default:
		items := map[string]*string{}
		for key, value := range arguments["metadata"].fields {
			items[key] = nil
			if value.kind == pyString {
				items[key] = &value.text
			}
		}
		aggregate, err = h.aggregates.SetMetadata(id, items)
		if err != nil {
			writeAggregateError(w, err, rawID, aggregate, aggregateMetadata)
			return
		}
	}
	writeJSON(w, http.StatusOK, aggregateResponse{describeAggregate(aggregate, scope.version, true)})
}

func parseAggregateID(w http.ResponseWriter, raw string) (int, bool) {
	canonical, ok := integers.Parse(raw)
	if !ok {
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: id must be an integer")
		return 0, false
	}
	id, err := strconv.Atoi(canonical)
	if err != nil {
		return 0, true
	}
	return id, true
}

type aggregateChange struct {
	prefix     string
	status     int
	usesPathID bool
}

var (
	aggregateAdd      = aggregateChange{prefix: "add host to aggregate", status: http.StatusConflict}
	aggregateRemove   = aggregateChange{prefix: "remove host from aggregate", status: http.StatusConflict}
	aggregateEdit     = aggregateChange{prefix: "update aggregate", status: http.StatusBadRequest}
	aggregateMetadata = aggregateChange{prefix: "update metadata of aggregate", status: http.StatusBadRequest}
	aggregateDeletion = aggregateChange{
		prefix: "remove host from aggregate", status: http.StatusBadRequest, usesPathID: true,
	}
)

func writeAggregateError(
	w http.ResponseWriter, err error, rawID string, aggregate domaincompute.Aggregate, change aggregateChange,
) {
	var refusal *appcompute.AggregateRefusal
	switch {
	case errors.As(err, &refusal):
		writeAggregateRefusal(w, refusal, rawID, change)
	case errors.Is(err, appcompute.ErrAggregateNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Aggregate "+rawID+" could not be found.")
	case errors.Is(err, appcompute.ErrAggregateNameExists):
		writeFault(w, http.StatusConflict, "conflictingRequest", "Aggregate "+aggregate.Name+" already exists.")
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to process the aggregate request.")
	}
}

func writeAggregateRefusal(
	w http.ResponseWriter, refusal *appcompute.AggregateRefusal, rawID string, change aggregateChange,
) {
	kind, id, reason := "badRequest", strconv.Itoa(refusal.ID), refusal.Reason
	if change.status == http.StatusConflict {
		kind = "conflictingRequest"
	}
	if change.usesPathID {
		id = rawID
	}
	if refusal.Zones != nil {
		reason = "One or more hosts already in availability zone(s) [" + reprList(refusal.Zones) + "]"
	}
	writeFault(w, change.status, kind, "Cannot "+change.prefix+" "+id+". Reason: "+reason+".")
}
