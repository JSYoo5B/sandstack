package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

var nullAttribute = json.RawMessage("null")

type providerNetworkBody struct {
	NetworkType     json.RawMessage       `json:"provider:network_type,omitempty"`
	PhysicalNetwork json.RawMessage       `json:"provider:physical_network,omitempty"`
	SegmentationID  json.RawMessage       `json:"provider:segmentation_id,omitempty"`
	Segments        []providerSegmentBody `json:"segments,omitempty"`
}

type providerSegmentBody struct {
	NetworkType     json.RawMessage `json:"provider:network_type"`
	PhysicalNetwork json.RawMessage `json:"provider:physical_network"`
	SegmentationID  json.RawMessage `json:"provider:segmentation_id"`
}

func describeProviderNetwork(segments []domain.Segment, caller policyCaller, target policy.Target) providerNetworkBody {
	if len(segments) > 1 {
		if !caller.allowed("get_network:segments", target) {
			return providerNetworkBody{}
		}
		body := providerNetworkBody{Segments: make([]providerSegmentBody, 0, len(segments))}
		for _, segment := range segments {
			body.Segments = append(body.Segments, providerSegmentBody{
				NetworkType:     optionalStringAttribute(segment.NetworkType),
				PhysicalNetwork: physicalNetworkAttribute(segment),
				SegmentationID:  segmentationIDAttribute(segment),
			})
		}
		return body
	}
	if len(segments) == 0 {
		return providerNetworkBody{}
	}
	segment := segments[0]
	var body providerNetworkBody
	if caller.allowed("get_network:provider:network_type", target) {
		body.NetworkType = optionalStringAttribute(segment.NetworkType)
	}
	if caller.allowed("get_network:provider:physical_network", target) {
		body.PhysicalNetwork = physicalNetworkAttribute(segment)
	}
	if caller.allowed("get_network:provider:segmentation_id", target) {
		body.SegmentationID = segmentationIDAttribute(segment)
	}
	return body
}

func physicalNetworkAttribute(segment domain.Segment) json.RawMessage {
	if segment.PhysicalNetwork == nil {
		return nullAttribute
	}
	encoded, _ := json.Marshal(*segment.PhysicalNetwork)
	return encoded
}

func segmentationIDAttribute(segment domain.Segment) json.RawMessage {
	if segment.SegmentationID == nil {
		return nullAttribute
	}
	return json.RawMessage(strconv.Itoa(*segment.SegmentationID))
}

func optionalStringAttribute(value string) json.RawMessage {
	if value == "" {
		return nullAttribute
	}
	encoded, _ := json.Marshal(value)
	return encoded
}

const (
	providerNetworkTypeField     = "provider:network_type"
	providerPhysicalNetworkField = "provider:physical_network"
	providerSegmentationIDField  = "provider:segmentation_id"
	maxNetworkTypeLength         = 32
	maxPhysicalNetworkLength     = 64
	segmentsField                = "segments"
)

var providerFields = []string{providerNetworkTypeField, providerPhysicalNetworkField, providerSegmentationIDField}

// segmentPolicyKeys lists the attributes of every segment. The validation gives
// each segment those that the request left out.
//
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/validators/multiprovidernet.py#L26-L45
func segmentPolicyKeys(segments json.RawMessage) []string {
	var items []json.RawMessage
	_ = json.Unmarshal(segments, &items)
	var keys []string
	for _, item := range items {
		sent := policyKeys(item)
		keys = append(keys, sent...)
		for _, field := range providerFields {
			if !slices.Contains(sent, field) {
				keys = append(keys, field)
			}
		}
	}
	return keys
}

func parseProviderRequest(fields map[string]json.RawMessage) (app.ProviderRequest, []app.PolicyAttribute, error) {
	var request app.ProviderRequest
	var attributes []app.PolicyAttribute
	if raw, found := fields[segmentsField]; found {
		segments, err := parseSegments(raw)
		if err != nil {
			return app.ProviderRequest{}, nil, err
		}
		request.Segments, request.SegmentsSet = segments, true
		attributes = append(attributes, app.PolicyAttribute{Name: segmentsField, ItemKeys: segmentPolicyKeys(raw)})
	}
	for _, field := range providerFields {
		raw, found := fields[field]
		if !found {
			continue
		}
		attributes = append(attributes, app.PolicyAttribute{Name: field})
		switch field {
		case providerNetworkTypeField:
			value, err := providerString(field, raw, maxNetworkTypeLength)
			if err != nil {
				return app.ProviderRequest{}, nil, err
			}
			request.NetworkType = &value
		case providerPhysicalNetworkField:
			value, err := providerString(field, raw, maxPhysicalNetworkLength)
			if err != nil {
				return app.ProviderRequest{}, nil, err
			}
			request.PhysicalNetwork = &value
		case providerSegmentationIDField:
			value, ok := pythonInteger(raw)
			if !ok {
				return app.ProviderRequest{}, nil, invalidResourceInput("'%s' is not an integer", pythonText(raw))
			}
			request.SegmentationID = &value
		}
	}
	return request, attributes, nil
}

func parseSegments(raw json.RawMessage) ([]app.SegmentRequest, error) {
	var entries []map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		return nil, errInvalidCreateRequest
	}
	segments := make([]app.SegmentRequest, 0, len(entries))
	for _, entry := range entries {
		if entry == nil {
			return nil, errInvalidCreateRequest
		}
		var segment app.SegmentRequest
		var unknown []string
		for key, value := range entry {
			switch key {
			case providerNetworkTypeField:
				if !decodeOptionalString(value, &segment.NetworkType) {
					return nil, errInvalidCreateRequest
				}
			case providerPhysicalNetworkField:
				if !decodeOptionalString(value, &segment.PhysicalNetwork) {
					return nil, errInvalidCreateRequest
				}
			case providerSegmentationIDField:
				if pythonFalsy(value) {
					continue
				}
				id, ok := pythonInteger(value)
				if !ok {
					return nil, invalidResourceInput("'%s' is not an integer", pythonText(value))
				}
				segment.SegmentationID = &id
			default:
				unknown = append(unknown, key)
			}
		}
		if len(unknown) > 0 {
			slices.Sort(unknown)
			return nil, badResourceRequest("Unrecognized attribute(s) '%s'", strings.Join(unknown, ", "))
		}
		segments = append(segments, segment)
	}
	return segments, nil
}

func decodeOptionalString(raw json.RawMessage, target **string) bool {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return true
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	*target = &value
	return true
}

func pythonFalsy(raw json.RawMessage) bool {
	switch string(bytes.TrimSpace(raw)) {
	case "null", "false", `""`, "[]", "{}":
		return true
	}
	var number float64
	return json.Unmarshal(raw, &number) == nil && number == 0
}

func providerString(field string, raw json.RawMessage, maxLength int) (string, error) {
	var value string
	if !decodeCreateField(raw, &value) {
		return "", invalidAttribute(field, fmt.Sprintf("'%s' is not a valid string", pythonText(raw)))
	}
	if utf8.RuneCountInString(value) > maxLength {
		return "", invalidAttribute(field, fmt.Sprintf("'%s' exceeds maximum length of %d", value, maxLength))
	}
	return value, nil
}

func parseIntegerFilter(values []string) ([]string, error) {
	var converted []string
	for _, value := range values {
		parsed, ok := integers.Parse(value)
		if !ok {
			return nil, invalidResourceInput("'%s' is not an integer", value)
		}
		converted = append(converted, parsed)
	}
	return converted, nil
}

func parseProviderFilter(query url.Values) (app.ProviderFilter, error) {
	filter := app.ProviderFilter{
		NetworkTypes:     query[providerNetworkTypeField],
		PhysicalNetworks: query[providerPhysicalNetworkField],
	}
	for _, value := range query[providerSegmentationIDField] {
		parsed, ok := integers.Parse(value)
		if !ok {
			return app.ProviderFilter{}, invalidResourceInput("'%s' is not an integer", value)
		}
		filter.SegmentationIDs = append(filter.SegmentationIDs, parsed)
	}
	return filter, nil
}

func writeProviderSegmentError(w http.ResponseWriter, err error) bool {
	var input *app.ProviderInputError
	var multi *app.MultiProviderError
	var flat *app.FlatNetworkInUseError
	var inUse *app.SegmentationIDInUseError
	switch {
	case errors.As(err, &input):
		writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: "+input.Message+".")
	case errors.As(err, &multi):
		writeError(w, http.StatusBadRequest, multi.Kind, multi.Message)
	case errors.As(err, &flat):
		writeError(w, http.StatusConflict, "FlatNetworkInUse", fmt.Sprintf(
			"Unable to create the flat network. Physical network %s is in use.", flat.PhysicalNetwork))
	case errors.As(err, &inUse) && inUse.NetworkType == domain.NetworkTypeVLAN:
		writeError(w, http.StatusConflict, "VlanIdInUse", fmt.Sprintf(
			"Unable to create the network. The VLAN %d on physical network %s is in use.",
			inUse.SegmentationID, inUse.PhysicalNetwork))
	case errors.As(err, &inUse):
		writeError(w, http.StatusConflict, "TunnelIdInUse", fmt.Sprintf(
			"Unable to create the network. The tunnel ID %d is in use.", inUse.SegmentationID))
	case errors.Is(err, app.ErrColumnOverflow):
		writeInternalError(w)
	case errors.Is(err, app.ErrNoNetworkAvailable):
		writeError(w, http.StatusServiceUnavailable, "NoNetworkAvailable",
			"Unable to create the network. No project network is available for allocation.")
	default:
		return false
	}
	return true
}

func writeRequestError(w http.ResponseWriter, err error) bool {
	var booleanErr booleanFilterError
	if errors.As(err, &booleanErr) {
		writeError(w, http.StatusBadRequest, "InvalidInput", booleanErr.Error())
		return true
	}
	var requestErr *resourceRequestError
	if !errors.As(err, &requestErr) {
		return false
	}
	writeResourceRequestError(w, requestErr)
	return true
}
