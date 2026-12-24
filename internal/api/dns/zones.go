package dns

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

func (h handler) listZones(c call) error {
	query, err := c.listQuery(
		app.ZoneSortKeys, "name", "type", "email", "status", "description", "ttl", "pool_id")
	if err != nil {
		return err
	}
	page, err := h.service.ListZones(c.caller, query)
	if err != nil {
		return err
	}
	zones := viewAll(page, c.viewZone)
	writeJSON(c, http.StatusOK, struct {
		Zones    []zoneView   `json:"zones"`
		Links    listLinks    `json:"links"`
		Metadata listMetadata `json:"metadata"`
	}{
		Zones:    zones,
		Links:    c.links("/zones", len(zones), query.Limit, func() string { return zones[len(zones)-1].ID }),
		Metadata: listMetadata{TotalCount: page.Total},
	})
	return nil
}

func (h handler) createZone(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	zone, err := h.service.CreateZone(c.caller, body)
	if err != nil {
		return err
	}
	view := c.viewZone(zone)
	c.Header().Set("Location", view.Links.Self)
	writeJSON(c, http.StatusAccepted, view)
	return nil
}

func (h handler) showZone(c call) error {
	zone, err := h.service.GetZone(c.caller, c.path("zone_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewZone(zone))
	return nil
}

func (h handler) updateZone(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	zone, err := h.service.UpdateZone(c.caller, c.path("zone_id"), body)
	if err != nil {
		return err
	}
	writeJSON(c, changeStatus(zone.Status), c.viewZone(zone))
	return nil
}

// changeStatus answers 202 while name servers still have to apply a change.
func changeStatus(status domain.Status) int {
	if status == domain.StatusPending {
		return http.StatusAccepted
	}
	return http.StatusOK
}

func (h handler) deleteZone(c call) error {
	zone, err := h.service.DeleteZone(c.caller, c.path("zone_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusAccepted, c.viewZone(zone))
	return nil
}

func (h handler) listNameServers(c call) error {
	servers, err := h.service.ZoneNameServers(c.caller, c.path("zone_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, map[string][]nameServerView{"nameservers": viewNameServers(servers)})
	return nil
}

type nameServerView struct {
	Hostname string `json:"hostname"`
	Priority int    `json:"priority"`
}

func viewNameServers(servers []domain.NameServer) []nameServerView {
	views := make([]nameServerView, len(servers))
	for i, server := range servers {
		views[i] = nameServerView(server)
	}
	return views
}

func (h handler) abandonZone(c call) error {
	if err := h.service.AbandonZone(c.caller, c.path("zone_id")); err != nil {
		return err
	}
	c.WriteHeader(http.StatusNoContent)
	return nil
}

func (h handler) transferZone(c call) error {
	if err := h.service.TransferZone(c.caller, c.path("zone_id")); err != nil {
		return err
	}
	writeJSON(c, http.StatusAccepted, "")
	return nil
}

func (h handler) moveZone(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	return h.service.MoveZone(c.caller, c.path("zone_id"), body)
}
