package compute

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

type flavorBody struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	RAM        int            `json:"ram"`
	Disk       int            `json:"disk"`
	VCPUs      int            `json:"vcpus"`
	Swap       any            `json:"swap"`
	Ephemeral  int            `json:"OS-FLV-EXT-DATA:ephemeral"`
	Disabled   bool           `json:"OS-FLV-DISABLED:disabled"`
	Public     bool           `json:"os-flavor-access:is_public"`
	RxTxFactor pythonFloat    `json:"rxtx_factor"`
	Links      []resourceLink `json:"links"`
}

type flavorSummary struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Links []resourceLink `json:"links"`
}

func (h handler) showFlavor(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if scope.projectID == "" {
		writeFault(w, http.StatusForbidden, "forbidden", "A project-scoped token is required.")
		return
	}
	flavor, err := h.service.GetFlavor(pathParam(r, "flavorID"))
	if errors.Is(err, appcompute.ErrFlavorNotFound) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Flavor "+pathParam(r, "flavorID")+" could not be found.")
		return
	}
	if err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the flavor.")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Flavor flavorBody `json:"flavor"`
	}{Flavor: h.describeFlavor(r, flavor, scope.pathProject)})
}

func (h handler) listFlavorsDetailed(w http.ResponseWriter, r *http.Request, scope requestScope) {
	results, ok := h.filteredFlavors(w, r)
	if !ok {
		return
	}
	flavors := make([]flavorBody, len(results))
	for index, flavor := range results {
		flavors[index] = h.describeFlavor(r, flavor, scope.pathProject)
	}
	writeJSON(w, http.StatusOK, struct {
		Flavors []flavorBody `json:"flavors"`
	}{Flavors: flavors})
}

func (h handler) listFlavorsBasic(w http.ResponseWriter, r *http.Request, scope requestScope) {
	results, ok := h.filteredFlavors(w, r)
	if !ok {
		return
	}
	flavors := make([]flavorSummary, len(results))
	for index, flavor := range results {
		flavors[index] = flavorSummary{
			ID: flavor.ID, Name: flavor.Name,
			Links: h.flavorLinks(r, flavor.ID, scope.pathProject),
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Flavors []flavorSummary `json:"flavors"`
	}{Flavors: flavors})
}

func (h handler) filteredFlavors(w http.ResponseWriter, r *http.Request) ([]domaincompute.Flavor, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", "The flavor list query is malformed.")
		return nil, false
	}

	var minRAM, minDisk int
	for parameter, values := range query {
		if len(values) != 1 || (parameter != "minRam" && parameter != "minDisk") {
			writeFault(w, http.StatusBadRequest, "badRequest", "Only one minRam and one minDisk query parameter are supported.")
			return nil, false
		}
		value, err := strconv.Atoi(values[0])
		if err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", "Flavor minimums must be integers.")
			return nil, false
		}
		if parameter == "minRam" {
			minRAM = value
		} else {
			minDisk = value
		}
	}

	return h.service.ListFlavors(minRAM, minDisk), true
}

func (h handler) describeFlavor(r *http.Request, flavor domaincompute.Flavor, pathProject string) flavorBody {
	var swap any = flavor.SwapMiB
	if flavor.SwapMiB == 0 {
		swap = ""
	}
	return flavorBody{
		ID:         flavor.ID,
		Name:       flavor.Name,
		RAM:        flavor.RAMMiB,
		Disk:       flavor.DiskGiB,
		VCPUs:      flavor.VCPUs,
		Swap:       swap,
		Ephemeral:  flavor.EphemeralGiB,
		Disabled:   flavor.Disabled,
		Public:     flavor.Public,
		RxTxFactor: pythonFloat(flavor.RxTxFactor),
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
	text := strconv.FormatFloat(float64(f), 'f', -1, 64)
	if !strings.Contains(text, ".") {
		text += ".0"
	}
	return []byte(text), nil
}
