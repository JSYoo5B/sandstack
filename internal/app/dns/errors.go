package dns

import "errors"

// Kind is the type Designate gives an error in its response body.
type Kind string

const (
	KindUnknown                  Kind = "unknown"
	KindBadRequest               Kind = "bad_request"
	KindDuplicateRecordSet       Kind = "duplicate_recordset"
	KindDuplicateTransferRequest Kind = "duplicate_zone_transfer_request"
	KindDuplicateZone            Kind = "duplicate_zone"
	KindForbidden                Kind = "forbidden"
	KindIllegalChild             Kind = "illegal_child"
	KindIllegalParent            Kind = "illegal_parent"
	KindInvalidKey               Kind = "invalid_key"
	KindInvalidMarker            Kind = "invalid_marker"
	KindInvalidObject            Kind = "invalid_object"
	KindInvalidRecordSetLocation Kind = "invalid_recordset_location"
	KindInvalidRecordSetName     Kind = "invalid_recordset_name"
	KindInvalidSortKey           Kind = "invalid_sort_key"
	KindInvalidTokenScope        Kind = "invalid_token_scope"
	KindInvalidTransfer          Kind = "invalid_zone_transfer_request"
	KindInvalidZoneName          Kind = "invalid_zone_name"
	KindMarkerNotFound           Kind = "marker_not_found"
	KindMissingProjectID         Kind = "missing_project_id"
	KindOverQuota                Kind = "over_quota"
	KindRecordSetNotFound        Kind = "recordset_not_found"
	KindTransferAcceptNotFound   Kind = "zone_transfer_accept_not_found"
	KindTransferRequestNotFound  Kind = "zone_transfer_request_not_found"
	KindZoneHasSubzone           Kind = "zone_has_sub_zone"
	KindZoneNotFound             Kind = "zone_not_found"
)

// Error is a refusal in the terms of designate.exceptions.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/exceptions.py
type Error struct {
	Kind    Kind
	Message string
	Details []Detail
}

// Detail names one property that failed validation.
type Detail struct {
	Path           []any
	Validator      string
	ValidatorValue any
	Message        string
}

func (e *Error) Error() string {
	if e.Message == "" {
		return string(e.Kind)
	}
	return e.Message
}

var (
	ErrZoneNotFound    = &Error{Kind: KindZoneNotFound, Message: "Could not find Zone"}
	ErrNoPendingChange = errors.New("the zone has no change that can reach the outcome")

	errRecordSetNotFound       = &Error{Kind: KindRecordSetNotFound, Message: "Could not find RecordSet"}
	errTransferRequestNotFound = &Error{
		Kind: KindTransferRequestNotFound, Message: "Could not find ZoneTransferRequest",
	}
	errTransferAcceptNotFound = &Error{
		Kind: KindTransferAcceptNotFound, Message: "Could not find ZoneTransferAccept",
	}
	errDeletingZone = &Error{Kind: KindBadRequest, Message: "Can not update a deleting zone"}
)

func badRequest(message string) error {
	return &Error{Kind: KindBadRequest, Message: message}
}

func invalidObject(details ...Detail) error {
	return &Error{Kind: KindInvalidObject, Details: details}
}
