package network

import (
	"math"
	"net/http"
	"slices"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const ovnQoSDriver = "OVNQosDriver"

var unsupportedQoSRuleTypes = []string{"minimum_packet_rate", "packet_rate_limit"}

type qosParameter struct {
	Name   string `json:"parameter_name"`
	Values any    `json:"parameter_values"`
	Type   string `json:"parameter_type"`
}

type qosDriver struct {
	Name       string         `json:"name"`
	Parameters []qosParameter `json:"supported_parameters"`
}

func qosRange(name string) qosParameter {
	return qosParameter{Name: name, Values: map[string]int{"start": 0, "end": math.MaxInt32}, Type: "range"}
}

func qosChoices(name string, values any) qosParameter {
	return qosParameter{Name: name, Values: values, Type: "choices"}
}

func qosRuleTypeDrivers(ruleType string) []qosDriver {
	directions := qosChoices("direction", []string{domain.QoSDirectionIngress, domain.QoSDirectionEgress})
	var parameters []qosParameter
	switch ruleType {
	case domain.QoSRuleBandwidthLimit:
		parameters = []qosParameter{qosRange("max_kbps"), qosRange("max_burst_kbps"), directions}
	case domain.QoSRuleDSCPMarking:
		parameters = []qosParameter{qosChoices("dscp_mark", qosDSCPMarks)}
	case domain.QoSRuleMinimumBandwidth:
		parameters = []qosParameter{qosRange("min_kbps"), directions}
	default:
		return []qosDriver{}
	}
	return []qosDriver{{Name: ovnQoSDriver, Parameters: parameters}}
}

// Upstream only validates the filter names, and any converted value of
// all_rules or all_supported counts as set.
func (h handler) listQoSRuleTypes(w http.ResponseWriter, r *http.Request, _ string) {
	query, ok := parseQoSListQuery(w, r, "type", "all_rules", "all_supported")
	if !ok {
		return
	}
	for _, name := range []string{"all_rules", "all_supported"} {
		if _, err := parseNativeBooleanFilters(query[name]); err != nil {
			writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
			return
		}
	}
	if _, err := parseSort(query); err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		return
	}
	names := []string{}
	for _, kind := range qosRuleKinds {
		names = append(names, kind.name)
	}
	if len(query["all_rules"]) > 0 {
		names = append(names, unsupportedQoSRuleTypes...)
	}
	response := struct {
		RuleTypes []any `json:"rule_types"`
	}{RuleTypes: []any{}}
	if h.policyCaller(r).allowed("get_rule_type", policy.Target{}) {
		for _, name := range names {
			response.RuleTypes = append(response.RuleTypes,
				selectFields(map[string]string{"type": name}, requestedFields(query)))
		}
	}
	writeJSON(w, http.StatusOK, response)
}

// The plugin admits only administrators to one rule type and accepts any type
// its field enumerates, including the packet rate types it does not list.
func (h handler) showQoSRuleType(w http.ResponseWriter, r *http.Request, _ string) {
	name := pathParam(r, "ruleType")
	caller := h.policyCaller(r)
	if !caller.unscoped && !caller.admin() {
		writeError(w, http.StatusForbidden, "NotAuthorized", "Not authorized.")
		return
	}
	known := slices.ContainsFunc(qosRuleKinds, func(kind qosRuleKind) bool { return kind.name == name })
	if !known && !slices.Contains(unsupportedQoSRuleTypes, name) {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
		return
	}
	body := map[string]any{"type": name, "drivers": qosRuleTypeDrivers(name)}
	writeJSON(w, http.StatusOK, map[string]any{
		"rule_type": selectFields(body, requestedFields(r.URL.Query())),
	})
}
