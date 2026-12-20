package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

var nullAttribute = json.RawMessage("null")

type providerNetworkBody struct {
	NetworkType     json.RawMessage `json:"provider:network_type,omitempty"`
	PhysicalNetwork json.RawMessage `json:"provider:physical_network,omitempty"`
	SegmentationID  json.RawMessage `json:"provider:segmentation_id,omitempty"`
}

func describeProviderNetwork(segment domain.Segment, caller policyCaller, target policy.Target) providerNetworkBody {
	var body providerNetworkBody
	if caller.allowed("get_network:provider:network_type", target) {
		body.NetworkType = optionalStringAttribute(segment.NetworkType)
	}
	if caller.allowed("get_network:provider:physical_network", target) {
		body.PhysicalNetwork = nullAttribute
		if segment.PhysicalNetwork != nil {
			body.PhysicalNetwork, _ = json.Marshal(*segment.PhysicalNetwork)
		}
	}
	if caller.allowed("get_network:provider:segmentation_id", target) {
		body.SegmentationID = nullAttribute
		if segment.SegmentationID != nil {
			body.SegmentationID = json.RawMessage(strconv.Itoa(*segment.SegmentationID))
		}
	}
	return body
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
)

var providerFields = []string{providerNetworkTypeField, providerPhysicalNetworkField, providerSegmentationIDField}

func parseProviderRequest(fields map[string]json.RawMessage) (app.ProviderRequest, []app.PolicyAttribute, error) {
	var request app.ProviderRequest
	var attributes []app.PolicyAttribute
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
	var flat *app.FlatNetworkInUseError
	var inUse *app.SegmentationIDInUseError
	switch {
	case errors.As(err, &input):
		writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: "+input.Message+".")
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
	case errors.Is(err, app.ErrNoNetworkAvailable):
		writeError(w, http.StatusServiceUnavailable, "NoNetworkAvailable",
			"Unable to create the network. No project network is available for allocation.")
	default:
		return false
	}
	return true
}

func writeRequestError(w http.ResponseWriter, err error) bool {
	var requestErr *resourceRequestError
	if !errors.As(err, &requestErr) {
		return false
	}
	writeResourceRequestError(w, requestErr)
	return true
}
