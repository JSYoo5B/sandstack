package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const (
	flavorExtraSpecsMicroversion = 61
	flavorCleanupVersion         = 102
	flavorExtraSpecsIndexRule    = "os_compute_api:os-flavor-extra-specs:index"
)

type flavorBody struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	RAM        int            `json:"ram"`
	Disk       int            `json:"disk"`
	VCPUs      int            `json:"vcpus"`
	Swap       any            `json:"swap"`
	Ephemeral  int            `json:"OS-FLV-EXT-DATA:ephemeral"`
	Disabled   *bool          `json:"OS-FLV-DISABLED:disabled,omitempty"`
	Public     bool           `json:"os-flavor-access:is_public"`
	RxTxFactor *pythonFloat   `json:"rxtx_factor,omitempty"`
	Links      []resourceLink `json:"links"`
}

type flavorBodyV255 struct {
	flavorBody
	Description *string `json:"description"`
}

type flavorBodyV261 struct {
	flavorBodyV255
	ExtraSpecs map[string]string `json:"extra_specs"`
}

type flavorSummary struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Links []resourceLink `json:"links"`
}

type flavorSummaryV255 struct {
	flavorSummary
	Description *string `json:"description"`
}

func (s requestScope) flavorAccess() appcompute.FlavorAccess {
	return appcompute.FlavorAccess{ProjectID: s.projectID, Admin: s.admin}
}

func (h handler) showFlavor(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if scope.projectID == "" && scope.credentials.DomainID == "" && !scope.credentials.System {
		writeFault(w, http.StatusForbidden, "forbidden", "A project-scoped token is required.")
		return
	}
	flavor, err := h.service.FindFlavor(scope.flavorAccess(), pathParam(r, "flavorID"))
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	h.writeFlavor(w, r, scope, flavor)
}

func (h handler) writeFlavor(w http.ResponseWriter, r *http.Request, scope requestScope, flavor domaincompute.Flavor) {
	writeJSON(w, http.StatusOK, struct {
		Flavor any `json:"flavor"`
	}{Flavor: h.describeFlavor(r, flavor, scope, h.flavorExtraSpecsVisible(scope))})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L101-L112
func (h handler) flavorExtraSpecsVisible(scope requestScope) bool {
	if !scope.version.atLeast(flavorExtraSpecsMicroversion) {
		return false
	}
	target := policy.Target{"project_id": scope.projectID, "user_id": scope.userID}
	return h.policy.Authorize(flavorExtraSpecsIndexRule, scope.credentials, target) == nil
}

func writeFlavorError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, appcompute.ErrFlavorNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", err.Error())
	case errors.Is(err, appcompute.ErrFlavorConflict):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to process the flavor request.")
	}
}

func (h handler) describeFlavor(
	r *http.Request, flavor domaincompute.Flavor, scope requestScope, extraSpecs bool,
) any {
	body := h.describeFlavorV21(r, flavor, scope.pathProject)
	if scope.version.atLeast(apiCleanupVersion) {
		body.Swap = flavor.SwapMiB
	}
	if scope.version.atLeast(flavorCleanupVersion) {
		body.Disabled, body.RxTxFactor = nil, nil
	}
	if !scope.version.atLeast(55) {
		return body
	}
	described := flavorBodyV255{flavorBody: body, Description: flavor.Description}
	if !extraSpecs {
		return described
	}
	specs, err := h.service.FlavorExtraSpecs(appcompute.FlavorAccess{Admin: true}, flavor.ID)
	if err != nil || specs == nil {
		specs = map[string]string{}
	}
	return flavorBodyV261{flavorBodyV255: described, ExtraSpecs: specs}
}

func (h handler) describeFlavorV21(r *http.Request, flavor domaincompute.Flavor, pathProject string) flavorBody {
	var swap any = flavor.SwapMiB
	if flavor.SwapMiB == 0 {
		swap = ""
	}
	rxtxFactor := pythonFloat(flavor.RxTxFactor)
	return flavorBody{
		ID:         flavor.ID,
		Name:       flavor.Name,
		RAM:        flavor.RAMMiB,
		Disk:       flavor.DiskGiB,
		VCPUs:      flavor.VCPUs,
		Swap:       swap,
		Ephemeral:  flavor.EphemeralGiB,
		Disabled:   &flavor.Disabled,
		Public:     flavor.Public,
		RxTxFactor: &rxtxFactor,
		Links:      h.flavorLinks(r, flavor.ID, pathProject),
	}
}

func (h handler) flavorLinks(r *http.Request, flavorID, pathProject string) []resourceLink {
	projectPath := ""
	if pathProject != "" {
		projectPath = "/" + pathProject
	}
	resourcePath := projectPath + "/flavors/" + flavorID
	return []resourceLink{
		{Rel: "self", Href: h.endpointURL(r, Path+resourcePath)},
		{Rel: "bookmark", Href: h.endpointURL(r, computeRoot+resourcePath)},
	}
}

type pythonFloat float64

func (f pythonFloat) MarshalJSON() ([]byte, error) {
	return []byte(pythontext.FloatRepr(float64(f))), nil
}
