package dns

import "errors"

// Kind is the type Designate gives an error in its response body.
type Kind string

const (
	KindUnknown                  Kind = "unknown"
	KindBadRequest               Kind = "bad_request"
	KindBlacklistNotFound        Kind = "blacklist_not_found"
	KindDuplicateBlacklist       Kind = "duplicate_blacklist"
	KindDuplicateRecordSet       Kind = "duplicate_recordset"
	KindDuplicateShare           Kind = "duplicate_shared_zone"
	KindDuplicateTLD             Kind = "duplicate_tld"
	KindDuplicateTSIGKey         Kind = "duplicate_tsigkey"
	KindDuplicateTransferRequest Kind = "duplicate_zone_transfer_request"
	KindDuplicateZone            Kind = "duplicate_zone"
	KindExportNotFound           Kind = "zone_export_not_found"
	KindForbidden                Kind = "forbidden"
	KindIllegalChild             Kind = "illegal_child"
	KindIllegalParent            Kind = "illegal_parent"
	KindImportNotFound           Kind = "zone_import_not_found"
	KindInvalidKey               Kind = "invalid_key"
	KindInvalidMarker            Kind = "invalid_marker"
	KindInvalidObject            Kind = "invalid_object"
	KindInvalidProject           Kind = "invalid_project"
	KindInvalidRecordSetLocation Kind = "invalid_recordset_location"
	KindInvalidRecordSetName     Kind = "invalid_recordset_name"
	KindInvalidSortKey           Kind = "invalid_sort_key"
	KindInvalidTSIGKey           Kind = "invalid_tsigkey"
	KindInvalidTokenScope        Kind = "invalid_token_scope"
	KindInvalidTransfer          Kind = "invalid_zone_transfer_request"
	KindInvalidZoneName          Kind = "invalid_zone_name"
	KindMarkerNotFound           Kind = "marker_not_found"
	KindMissingProjectID         Kind = "missing_project_id"
	KindNoEndpoint               Kind = "no_endpoint"
	KindNotFound                 Kind = "not_found"
	KindOverQuota                Kind = "over_quota"
	KindPoolNotFound             Kind = "pool_not_found"
	KindRecordSetNotFound        Kind = "recordset_not_found"
	KindShareHasRecordSets       Kind = "shared_zone_has_recordsets"
	KindShareHasSubzone          Kind = "shared_zone_has_sub_zone"
	KindShareNotFound            Kind = "shared_zone_not_found"
	KindTLDNotFound              Kind = "tld_not_found"
	KindTSIGKeyNotFound          Kind = "tsigkey_not_found"
	KindTransferAcceptNotFound   Kind = "zone_transfer_accept_not_found"
	KindTransferRequestNotFound  Kind = "zone_transfer_request_not_found"
	KindZoneHasSubzone           Kind = "zone_has_sub_zone"
	KindZoneNotFound             Kind = "zone_not_found"
	KindZoneShared               Kind = "zone_is_shared"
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
	ErrImportNotFound  = &Error{Kind: KindImportNotFound, Message: "Could not find ZoneImport"}
	ErrExportNotFound  = &Error{Kind: KindExportNotFound, Message: "Could not find ZoneExport"}
	ErrTaskFinished    = errors.New("the task has already finished")

	errRecordSetNotFound       = &Error{Kind: KindRecordSetNotFound, Message: "Could not find RecordSet"}
	errTransferRequestNotFound = &Error{
		Kind: KindTransferRequestNotFound, Message: "Could not find ZoneTransferRequest",
	}
	errTransferAcceptNotFound = &Error{
		Kind: KindTransferAcceptNotFound, Message: "Could not find ZoneTransferAccept",
	}
	errShareNotFound     = &Error{Kind: KindShareNotFound, Message: "Could not find SharedZone"}
	errPoolNotFound      = &Error{Kind: KindPoolNotFound, Message: "Could not find Pool"}
	errTLDNotFound       = &Error{Kind: KindTLDNotFound, Message: "Could not find Tld"}
	errBlacklistNotFound = &Error{Kind: KindBlacklistNotFound, Message: "Could not find Blacklist"}
	errTSIGKeyNotFound   = &Error{Kind: KindTSIGKeyNotFound, Message: "Could not find TsigKey"}
	errDeletingZone      = &Error{Kind: KindBadRequest, Message: "Can not update a deleting zone"}
)

func badRequest(message string) error {
	return &Error{Kind: KindBadRequest, Message: message}
}

func invalidObject(details ...Detail) error {
	return &Error{Kind: KindInvalidObject, Details: details}
}
