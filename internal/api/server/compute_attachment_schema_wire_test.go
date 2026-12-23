package server_test

import (
	"net/http"
	"testing"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L44-L104
func TestComputeAttachmentSchemaMessagesWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	collection := "/servers/" + fixtureServerID + "/os-volume_attachments"
	item := collection + "/" + fixtureVolumeID

	for _, version := range []string{"2.1", "2.49", "2.79", "2.96"} {
		for _, test := range []struct{ body, message string }{
			{`{}`, "'volumeAttachment' is a required property"},
			{`{"volumeAttachment":{}}`, "Invalid input for field/attribute volumeAttachment. " +
				"Value: {}. 'volumeId' is a required property"},
			{`{"volumeAttachment":{"volumeId":"x"}}`,
				"Invalid input for field/attribute volumeId. Value: x. 'x' is not a 'uuid'"},
			{`{"volumeAttachment":{"volumeId":1}}`,
				"Invalid input for field/attribute volumeId. Value: 1. 1 is not of type 'string'"},
		} {
			for method, path := range map[string]string{http.MethodPost: collection, http.MethodPut: item} {
				status, headers, body := computeVersionCall(t, instance, token, version, method, path, test.body)

				requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
			}
		}
	}
}
