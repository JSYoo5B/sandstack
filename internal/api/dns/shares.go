package dns

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

type shareView struct {
	ID              string    `json:"id"`
	ZoneID          string    `json:"zone_id"`
	ProjectID       string    `json:"project_id"`
	TargetProjectID string    `json:"target_project_id"`
	CreatedAt       string    `json:"created_at"`
	UpdatedAt       *string   `json:"updated_at"`
	Links           zoneLinks `json:"links"`
}

func (c call) viewShare(share domain.Share) shareView {
	zone := "/zones/" + share.ZoneID
	return shareView{
		ID: share.ID, ZoneID: share.ZoneID, ProjectID: share.ProjectID, TargetProjectID: share.TargetProjectID,
		CreatedAt: share.CreatedAt.Format(timeFormat), UpdatedAt: formatTime(share.UpdatedAt),
		Links: zoneLinks{Self: c.url(zone + "/shares/" + share.ID), Zone: c.url(zone)},
	}
}

func (h handler) createShare(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	share, err := h.service.ShareZone(c.caller, c.path("zone_id"), body, h.hasProject)
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusCreated, c.viewShare(share))
	return nil
}

func (h handler) listShares(c call) error {
	query, err := c.listQuery(app.ShareSortKeys, "target_project_id")
	if err != nil {
		return err
	}
	zoneID := c.path("zone_id")
	found, err := h.service.ListShares(c.caller, zoneID, query)
	if err != nil {
		return err
	}
	shares := viewAll(found, c.viewShare)
	links := c.links("/zones/"+zoneID+"/shares", len(shares), query.Limit,
		func() string { return shares[len(shares)-1].ID })
	writeJSON(c, http.StatusOK, page("shared_zones", shares, links))
	return nil
}

func (h handler) showShare(c call) error {
	share, err := h.service.GetShare(c.caller, c.path("zone_id"), c.path("zone_share_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewShare(share))
	return nil
}

func (h handler) deleteShare(c call) error {
	if err := h.service.UnshareZone(c.caller, c.path("zone_id"), c.path("zone_share_id")); err != nil {
		return err
	}
	c.WriteHeader(http.StatusNoContent)
	return nil
}
