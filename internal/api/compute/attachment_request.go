package compute

import "strings"

const attachmentDevicePattern = `(^/dev/x{0,1}[a-z]{0,1}d{0,1})([a-z]+)[0-9]*$`

var attachmentDeviceSchema = schema{
	typeRule("string", "null"),
	patternRule(anchoredPattern(attachmentDevicePattern, attachmentDevicePattern)),
}

type attachmentRequest struct {
	volumeID            string
	device              string
	tag                 *string
	deleteOnTermination bool
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L44-L71
func attachmentCreateSchema(version microversion) schema {
	properties := []property{
		{"volumeId", attachmentVolumeID},
		{"device", attachmentDeviceSchema},
	}
	if version.atLeast(49) {
		properties = append(properties, property{"tag", serverTagSchema})
	}
	if version.atLeast(attachmentDeleteOnTerminationVersion) {
		properties = append(properties, property{"delete_on_termination", booleanParameter})
	}
	names := make([]string, len(properties))
	for i, property := range properties {
		names[i] = property.name
	}
	return envelopeSchema("volumeAttachment", schema{
		typeRule("object"),
		propertiesRule(properties...),
		requiredRule("volumeId"),
		closedRule(names...),
	})
}

func attachmentRequestOf(body pyValue) attachmentRequest {
	fields := body.fields["volumeAttachment"]
	request := attachmentRequest{
		volumeID: strings.ToLower(fields.fields["volumeId"].text),
		device:   fields.fields["device"].text,
	}
	if tag, ok := fields.field("tag"); ok {
		request.tag = &tag.text
	}
	if flag, ok := fields.field("delete_on_termination"); ok {
		request.deleteOnTermination = flag.flag || booleanValues[flag.text]
	}
	return request
}
