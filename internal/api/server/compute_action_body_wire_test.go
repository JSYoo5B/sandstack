package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L347-L368
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L507-L633
func TestComputeActionBodyRefusalsWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	token := clients.compute.ProviderClient.Token()
	cases := map[string]string{
		`{}`:                       "Malformed request body",
		`{"os-start":1,"other":1}`: "Malformed request body",
		`{"addSecurityGroup":{}}`:  "Invalid input for field/attribute addSecurityGroup. Value: {}. 'name' is a required property",
		`{"os-getConsoleOutput":{"length":"-2"}}`: "Invalid input for field/attribute length. Value: -2. -2 is less than the minimum of -1",
		`{"resize":{},"resize":null}`:             "Invalid input for field/attribute resize. Value: None. None is not of type 'object'",
		`{"trigger_crash_dump":1}`:                "Invalid input for field/attribute trigger_crash_dump. Value: 1. 1 is not of type 'null'",
		`{"os-unknown":null}`:                     "There is no such action: os-unknown",
		`{"reboot":null}`:                         "Invalid input for field/attribute reboot. Value: None. None is not of type 'object'",
		`{"reboot":{}}`:                           "Invalid input for field/attribute reboot. Value: {}. 'type' is a required property",
		`{"reboot":{"type":1}}`:                   "Invalid input for field/attribute type. Value: 1. 1 is not of type 'string'",
		`{"reboot":{"type":"x"}}`:                 "Invalid input for field/attribute type. Value: x. 'x' is not one of ['HARD', 'Hard', 'hard', 'SOFT', 'Soft', 'soft']",
		`{"lock":1}`:                              "Invalid input for field/attribute lock. Value: 1. 1 is not of type 'object', 'null'",
		`{"lock":{"other":1}}`:                    "Invalid input for field/attribute lock. Value: {'other': 1}. Additional properties are not allowed ('other' was unexpected)",
		`{"lock":{"locked_reason":""}}`:           "Invalid input for field/attribute locked_reason. Value: . '' should be non-empty",
		`{"createImage":{}}`:                      "Invalid input for field/attribute createImage. Value: {}. 'name' is a required property",
		`{"resize":{"flavorRef":""}}`:             "Invalid input for field/attribute flavorRef. Value: . '' should be non-empty",
		`{"rebuild":{"imageRef":"x"}}`:            "Invalid input for field/attribute imageRef. Value: x. 'x' is not a 'uuid'",
		`{"rescue":{"adminPass":null}}`:           "Invalid input for field/attribute adminPass. Value: None. None is not of type 'string'",
	}
	for body, message := range cases {
		t.Run(body, func(t *testing.T) {
			status, _, response := computeVersionCall(t, instance, token, "2.79", http.MethodPost,
				"/servers/"+fixtureServerID+"/action", body)

			require.Equal(t, http.StatusBadRequest, status, "%s", response)
			var refusal struct {
				BadRequest struct {
					Message string `json:"message"`
				} `json:"badRequest"`
			}
			require.NoError(t, json.Unmarshal(response, &refusal))
			assert.Equal(t, message, refusal.BadRequest.Message)
		})
	}
}
