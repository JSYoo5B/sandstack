package identity

import (
	"net/http"

	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type regionBody struct {
	ID             string       `json:"id"`
	Description    string       `json:"description"`
	ParentRegionID *string      `json:"parent_region_id"`
	Links          projectLinks `json:"links"`
}

func (h handler) listRegions(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireToken(w, r); !ok {
		return
	}
	regions := h.service.Regions()
	bodies := make([]regionBody, 0, len(regions))
	for _, region := range regions {
		bodies = append(bodies, h.regionBody(r, region))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Regions []regionBody     `json:"regions"`
		Links   projectListLinks `json:"links"`
	}{
		Regions: bodies,
		Links:   projectListLinks{Self: h.requestURL(r)},
	})
}

func (h handler) getRegion(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireToken(w, r); !ok {
		return
	}
	requested := pathParam(r, "regionID")
	for _, region := range h.service.Regions() {
		if region.ID == requested {
			writeJSON(w, r, http.StatusOK, struct {
				Region regionBody `json:"region"`
			}{Region: h.regionBody(r, region)})
			return
		}
	}
	h.writeError(w, r, http.StatusNotFound, "Could not find region: "+requested+".")
}

func (h handler) regionBody(r *http.Request, region domainidentity.Region) regionBody {
	body := regionBody{
		ID:          region.ID,
		Description: region.Description,
		Links:       projectLinks{Self: h.endpointURL(r, identityPath+"/regions/"+region.ID)},
	}
	if region.ParentRegionID != "" {
		parent := region.ParentRegionID
		body.ParentRegionID = &parent
	}
	return body
}
