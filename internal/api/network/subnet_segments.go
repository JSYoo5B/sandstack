package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const segmentIDField = "segment_id"

func parseSubnetSegmentID(value json.RawMessage) (*string, error) {
	var segmentID *string
	attributes := resourceAttributes{fields: map[string]json.RawMessage{segmentIDField: value}}
	if err := attributes.uuidOrNone(segmentIDField, &segmentID); err != nil {
		return nil, err
	}
	return segmentID, nil
}

func withSegmentAttribute(attributes []app.PolicyAttribute, set bool) []app.PolicyAttribute {
	if set {
		attributes = append(attributes, app.PolicyAttribute{Name: segmentIDField})
	}
	return attributes
}

// presentSubnet shows the segment and tags only to callers who may read them.
func (h handler) presentSubnet(r *http.Request, subnet domain.Subnet) subnetBody {
	body := describeSubnet(subnet)
	caller := h.policyCaller(r)
	target, _ := h.service.SubnetTarget(caller.credentials.ProjectID, subnet.ID)
	body.Tags = describeShownTags(subnet.Tags, caller.allowed(subnetTagsRule, target))
	if !caller.unscoped && caller.allowed("get_subnet:segment_id", target) {
		body.SegmentID, _ = json.Marshal(optionalString(subnet.SegmentID))
	}
	return body
}

func writeSubnetSegmentError(w http.ResponseWriter, err error) bool {
	var refused *app.SubnetSegmentError
	var exhausted *app.HostRoutesExhaustedError
	switch {
	case errors.As(err, &exhausted):
		writeError(w, http.StatusBadRequest, "HostRoutesExhausted", err.Error())
	case errors.As(err, &refused):
		writeSubnetSegmentRefusal(w, refused)
	case errors.Is(err, app.ErrSubnetSegmentMissing):
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	default:
		return false
	}
	return true
}

func writeSubnetSegmentRefusal(w http.ResponseWriter, refused *app.SubnetSegmentError) {
	status, kind, message := http.StatusBadRequest, "", ""
	switch refused.Problem {
	case app.SubnetSegmentUnknown:
		status, kind = http.StatusNotFound, "SegmentNotFound"
		message = fmt.Sprintf("Segment %s could not be found.", refused.SegmentID)
	case app.SubnetSegmentsMixed:
		kind = "SubnetsNotAllAssociatedWithSegments"
		message = fmt.Sprintf("All of the subnets on network '%s' must either all be associated with segments "+
			"or all not associated with any segment.", refused.NetworkID)
	case app.SubnetSegmentChange:
		kind = "SubnetSegmentAssociationChangeNotAllowed"
		message = "A subnet that is already associated with a segment cannot have its segment association changed."
	case app.SubnetSegmentMultiple:
		kind = "NoUpdateSubnetWhenMultipleSegmentsOnNetwork"
		message = fmt.Sprintf("The network '%s' has multiple segments, it is only possible to associate an "+
			"existing subnet with a segment on networks with a single segment.", refused.NetworkID)
	case app.SubnetSegmentOtherNetwork:
		kind = "NetworkIdsDontMatch"
		message = fmt.Sprintf("The subnet's network id, '%s', doesn't match the network_id of segment '%s'",
			refused.NetworkID, refused.SegmentID)
	}
	writeError(w, status, kind, message)
}
