package compute

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var errAttachmentRequest = errors.New("expected one volumeAttachment object with a volume UUID and optional device")
var attachmentVolumeUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

const attachmentDevicePattern = `(^/dev/x{0,1}[a-z]{0,1}d{0,1})([a-z]+)[0-9]*$`

var attachmentDevice = regexp.MustCompile(attachmentDevicePattern)

type attachmentRequest struct {
	volumeID            string
	device              string
	tag                 *string
	deleteOnTermination bool
}

func parseAttachmentRequest(data []byte, version microversion) (attachmentRequest, error) {
	if !utf8.Valid(data) {
		return attachmentRequest{}, errAttachmentRequest
	}
	envelope, err := readUniqueObject(data)
	if err != nil || len(envelope) != 1 {
		return attachmentRequest{}, errAttachmentRequest
	}
	fields, err := readUniqueObject(envelope["volumeAttachment"])
	if err != nil {
		return attachmentRequest{}, errAttachmentRequest
	}
	var request attachmentRequest
	for field, value := range fields {
		var target *string
		switch field {
		case "volumeId":
			target = &request.volumeID
		case "device":
			target = &request.device
		case "tag":
			if !version.atLeast(49) {
				return attachmentRequest{}, unexpectedAttachmentField(envelope["volumeAttachment"], version)
			}
			tag, err := checkAttachmentField(value, field, serverTagSchema)
			if err != nil {
				return attachmentRequest{}, err
			}
			request.tag = &tag.text
			continue
		case "delete_on_termination":
			if !version.atLeast(attachmentDeleteOnTerminationVersion) {
				return attachmentRequest{}, unexpectedAttachmentField(envelope["volumeAttachment"], version)
			}
			flag, err := checkAttachmentField(value, field, booleanParameter)
			if err != nil {
				return attachmentRequest{}, err
			}
			request.deleteOnTermination = flag.flag || booleanValues[flag.text]
			continue
		default:
			return attachmentRequest{}, errAttachmentRequest
		}
		if err := json.Unmarshal(value, target); err != nil {
			return attachmentRequest{}, errAttachmentRequest
		}
	}
	if !attachmentVolumeUUID.MatchString(request.volumeID) {
		return attachmentRequest{}, errAttachmentRequest
	}
	if request.device != "" && !attachmentDevice.MatchString(request.device) {
		return attachmentRequest{}, fmt.Errorf("Invalid input for field/attribute device. Value: %s. %s does not match %s",
			request.device, pythonRepr(request.device), pythonRepr(attachmentDevicePattern))
	}
	request.volumeID = strings.ToLower(request.volumeID)
	return request, nil
}

func checkAttachmentField(raw json.RawMessage, field string, rules schema) (pyValue, error) {
	value, err := decodePython(raw)
	if err != nil {
		return pyValue{}, errAttachmentRequest
	}
	if err := rules.check(value, []string{"volumeAttachment", field}); err != nil {
		return pyValue{}, err
	}
	return value, nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L44-L71
func unexpectedAttachmentField(raw json.RawMessage, version microversion) error {
	value, err := decodePython(raw)
	if err != nil {
		return errAttachmentRequest
	}
	allowed := []string{"volumeId", "device"}
	if version.atLeast(49) {
		allowed = append(allowed, "tag")
	}
	if version.atLeast(attachmentDeleteOnTerminationVersion) {
		allowed = append(allowed, "delete_on_termination")
	}
	if err := closedRule(allowed...)(value, []string{"volumeAttachment"}); err != nil {
		return err
	}
	return errAttachmentRequest
}
