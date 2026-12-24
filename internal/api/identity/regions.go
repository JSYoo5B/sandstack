package identity

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func registerRegions(router chi.Router, h handler) {
	regionsPath := identityPath + "/regions"
	regionPath := regionsPath + "/{regionID}"
	getAndHead(router, regionsPath, h.listRegions)
	router.Post(regionsPath, h.createRegion)
	getAndHead(router, regionPath, h.getRegion)
	router.Put(regionPath, h.putRegion)
	router.Patch(regionPath, h.updateRegion)
	router.Delete(regionPath, h.deleteRegion)
}

func (h handler) listRegions(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	if detail, valid := regionListQuerySchema.validate(firstValues(query)); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	regions, err := h.service.ListRegions(token,
		appidentity.NewListFilters(query, appidentity.RegionListFilters...))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_regions", "Unable to list regions.")
		return
	}
	bodies := make([]map[string]any, 0, len(regions))
	for _, region := range regions {
		bodies = append(bodies, h.regionBody(r, region))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Regions []map[string]any `json:"regions"`
		Links   projectListLinks `json:"links"`
	}{Regions: bodies, Links: projectListLinks{Self: h.requestURL(r)}})
}

func (h handler) getRegion(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	region, err := h.service.GetRegion(token, pathParam(r, "regionID"))
	h.writeRegion(w, r, http.StatusOK, region, err, "identity:get_region")
}

func (h handler) createRegion(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, regionCreateSchema)
	if !ok {
		return
	}
	region, err := h.service.CreateRegion(token, member(body, "region"))
	h.writeRegion(w, r, http.StatusCreated, region, err, "identity:create_region")
}

func (h handler) putRegion(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, regionCreateSchema)
	if !ok {
		return
	}
	region, err := h.service.PutRegion(token, pathParam(r, "regionID"), member(body, "region"))
	h.writeRegion(w, r, http.StatusCreated, region, err, "identity:create_region")
}

func (h handler) updateRegion(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, regionUpdateSchema)
	if !ok {
		return
	}
	region, err := h.service.UpdateRegion(token, pathParam(r, "regionID"), member(body, "region"))
	h.writeRegion(w, r, http.StatusOK, region, err, "identity:update_region")
}

func (h handler) deleteRegion(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteRegion(authToken(r), pathParam(r, "regionID")); err != nil {
		h.writeServiceError(w, r, err, "identity:delete_region", "Unable to delete the region.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) writeRegion(
	w http.ResponseWriter, r *http.Request, status int, region domainidentity.Region, err error, action string,
) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the region.")
		return
	}
	writeJSON(w, r, status, struct {
		Region map[string]any `json:"region"`
	}{Region: h.regionBody(r, region)})
}

func (h handler) regionBody(r *http.Request, region domainidentity.Region) map[string]any {
	body := appidentity.RegionTarget(region)
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/regions/"+region.ID)}
	return body
}

func member(body map[string]any, key string) map[string]any {
	value, _ := body[key].(map[string]any)
	return value
}
