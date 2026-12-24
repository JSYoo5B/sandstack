package dns

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

func (h handler) listAllRecordSets(c call) error {
	return h.writeRecordSets(c, "", "/recordsets", app.RecordSetSortKeys)
}

func (h handler) listRecordSets(c call) error {
	zoneID := c.path("zone_id")
	return h.writeRecordSets(c, zoneID, "/zones/"+zoneID+"/recordsets", app.ZoneRecordSetSortKeys)
}

func (h handler) writeRecordSets(c call, zoneID, path string, sortKeys []string) error {
	query, err := c.listQuery(sortKeys, "name", "type", "ttl", "data", "status", "description")
	if err != nil {
		return err
	}
	page, err := h.service.ListRecordSets(c.caller, zoneID, query)
	if err != nil {
		return err
	}
	sets := viewAll(page, c.viewRecordSet)
	var metadata any = listMetadata{TotalCount: page.Total}
	// Designate skips only this count, and only for a page with items.
	// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/base.py#L392-L415
	if len(sets) > 0 && isTrue(c.request.Header.Get("OpenStack-DNS-Hide-Counts")) {
		metadata = struct{}{}
	}
	writeJSON(c, http.StatusOK, struct {
		RecordSets []recordSetView `json:"recordsets"`
		Links      listLinks       `json:"links"`
		Metadata   any             `json:"metadata"`
	}{
		RecordSets: sets,
		Links:      c.links(path, len(sets), query.Limit, func() string { return sets[len(sets)-1].ID }),
		Metadata:   metadata,
	})
	return nil
}

// locateRecordSet redirects to the record set below its zone.
func (h handler) locateRecordSet(c call) error {
	set, err := h.service.FindRecordSet(c.caller, c.path("recordset_id"))
	if err != nil {
		return err
	}
	location := c.url("/zones/" + set.ZoneID + "/recordsets/" + set.ID)
	c.Header().Set("Location", location)
	return movedTo(location)
}

func (h handler) createRecordSet(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	set, err := h.service.CreateRecordSet(c.caller, c.path("zone_id"), body)
	if err != nil {
		return err
	}
	view := c.viewRecordSet(set)
	c.Header().Set("Location", view.Links.Self)
	status := http.StatusCreated
	if set.Status() == domain.StatusPending {
		status = http.StatusAccepted
	}
	writeJSON(c, status, view)
	return nil
}

func (h handler) showRecordSet(c call) error {
	set, err := h.service.GetRecordSet(c.caller, c.path("zone_id"), c.path("recordset_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewRecordSet(set))
	return nil
}

func (h handler) updateRecordSet(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	set, err := h.service.UpdateRecordSet(c.caller, c.path("zone_id"), c.path("recordset_id"), body)
	if err != nil {
		return err
	}
	writeJSON(c, changeStatus(set.Status()), c.viewRecordSet(set))
	return nil
}

func (h handler) deleteRecordSet(c call) error {
	set, err := h.service.DeleteRecordSet(c.caller, c.path("zone_id"), c.path("recordset_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusAccepted, c.viewRecordSet(set))
	return nil
}
