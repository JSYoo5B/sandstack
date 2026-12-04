package identity

import "net/http"

const regionID = "RegionOne"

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
	writeJSON(w, r, http.StatusOK, struct {
		Regions []regionBody     `json:"regions"`
		Links   projectListLinks `json:"links"`
	}{
		Regions: []regionBody{h.regionBody(r)},
		Links:   projectListLinks{Self: h.requestURL(r)},
	})
}

func (h handler) getRegion(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireToken(w, r); !ok {
		return
	}
	if requested := pathParam(r, "regionID"); requested != regionID {
		h.writeError(w, r, http.StatusNotFound, "Could not find region: "+requested+".")
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Region regionBody `json:"region"`
	}{Region: h.regionBody(r)})
}

func (h handler) regionBody(r *http.Request) regionBody {
	return regionBody{
		ID:    regionID,
		Links: projectLinks{Self: h.endpointURL(r, identityPath+"/regions/"+regionID)},
	}
}
