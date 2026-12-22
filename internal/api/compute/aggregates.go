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
		fields = []viewField{{key: "hosts", value: []string{}}, {key: "metadata", value: aggregate.Metadata}}
	}
	if version.atLeast(aggregateUUIDMicroversion) {
		fields = append(fields, viewField{key: "uuid", value: aggregate.UUID})
	}
	return versionedView(body, fields)
}

func (h handler) authorizeAggregate(w http.ResponseWriter, scope requestScope, action string) bool {
	return h.authorize(w, scope, aggregatePolicyPrefix+action, policy.Target{})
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
		writeAggregateError(w, err, "", domaincompute.Aggregate{Name: normalized})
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
		writeAggregateError(w, err, rawID, aggregate)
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
		writeAggregateError(w, err, rawID, aggregate)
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
		writeAggregateError(w, err, rawID, domaincompute.Aggregate{})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeEmpty(w, http.StatusOK)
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

func writeAggregateError(w http.ResponseWriter, err error, rawID string, aggregate domaincompute.Aggregate) {
	switch {
	case errors.Is(err, appcompute.ErrAggregateNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Aggregate "+rawID+" could not be found.")
	case errors.Is(err, appcompute.ErrAggregateNameExists):
		writeFault(w, http.StatusConflict, "conflictingRequest", "Aggregate "+aggregate.Name+" already exists.")
	case errors.Is(err, appcompute.ErrAggregateEmptyZone):
		writeFault(w, http.StatusBadRequest, "badRequest", "Cannot update aggregate "+strconv.Itoa(aggregate.ID)+
			". Reason: Aggregate "+aggregate.Name+" does not support empty named availability zone.")
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to process the aggregate request.")
	}
}
