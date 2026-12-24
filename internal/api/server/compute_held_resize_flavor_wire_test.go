package server_test

import (
	"encoding/json"
	"net/http"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
)

// Nova hands the flavor of the request to the resize, so deleting the flavor
// meanwhile changes nothing.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4631-L4637
func (s *heldActionSuite) TestHeldResizeKeepsAFlavorDeletedMeanwhile() {
	admin := adminComputeClient(s.T(), s.instance, "2.60")
	disk := 1
	flavor, err := flavors.Create(s.T().Context(), admin, flavors.CreateOpts{
		Name: "brief", RAM: 1024, VCPUs: 1, Disk: &disk,
	}).Extract()
	s.Require().NoError(err)
	_, err = flavors.CreateExtraSpecs(s.T().Context(), admin, flavor.ID,
		flavors.ExtraSpecsOpts{"hw:mem_page_size": "small"}).Extract()
	s.Require().NoError(err)
	s.accept(`{"resize":{"flavorRef":"` + flavor.ID + `"}}`)
	s.Require().NoError(flavors.Delete(s.T().Context(), admin, flavor.ID).ExtractErr())

	s.Require().Equal(http.StatusNoContent, s.finish("complete-action"))

	status, _, body := computeVersionCall(s.T(), s.instance, admin.TokenID, "2.60", http.MethodGet,
		"/servers/"+s.serverID, "")
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var shown struct {
		Server struct {
			Status string
			Flavor struct {
				Name       string            `json:"original_name"`
				ExtraSpecs map[string]string `json:"extra_specs"`
			}
		}
	}
	s.Require().NoError(json.Unmarshal(body, &shown))
	s.Equal("VERIFY_RESIZE", shown.Server.Status)
	s.Equal("brief", shown.Server.Flavor.Name)
	s.Equal(map[string]string{"hw:mem_page_size": "small"}, shown.Server.Flavor.ExtraSpecs)
}
