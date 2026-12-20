package network

import (
	"encoding/json"
	"strconv"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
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
		body.PhysicalNetwork = optionalStringAttribute(segment.PhysicalNetwork)
	}
	if caller.allowed("get_network:provider:segmentation_id", target) {
		body.SegmentationID = nullAttribute
		if segment.SegmentationID != 0 {
			body.SegmentationID = json.RawMessage(strconv.Itoa(segment.SegmentationID))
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
