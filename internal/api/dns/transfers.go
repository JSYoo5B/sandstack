package dns

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

func (h handler) createTransferRequest(c call) error {
	body, err := c.body()
	return h.offerZone(c, c.path("zone_id"), body, err)
}

// createNamedTransferRequest serves the collection of all zones, where Pecan
// takes the zone from a parameter or from a JSON body. Designate finds nothing
// without one.
//
// https://github.com/openstack/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py#L511-L530
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/utils.py#L138-L164
func (h handler) createNamedTransferRequest(c call) error {
	var named []any
	for _, given := range c.query {
		if given.name == "zone_id" {
			named = append(named, given.value)
		}
	}
	body, err := c.body()
	if object, ok := body.(*app.Object); ok {
		if value, ok := object.Get("zone_id"); ok {
			named = append(named, value)
		}
	}
	if len(named) == 0 {
		return &app.Error{Kind: app.KindNotFound}
	}
	zoneID, isText := named[0].(string)
	if len(named) > 1 || !isText || !uuids.IsLike(zoneID) {
		var value any = named
		if len(named) == 1 {
			value = named[0]
		}
		return invalidUUID("zone_id", app.Text(value))
	}
	return h.offerZone(c, zoneID, body, err)
}

// offerZone takes a missing body for an empty one.
func (h handler) offerZone(c call, zoneID string, body any, err error) error {
	if errors.Is(err, errEmptyBody) {
		body, err = &app.Object{}, nil
	}
	if err != nil {
		return err
	}
	request, err := h.service.CreateTransferRequest(c.caller, zoneID, body)
	if err != nil {
		return err
	}
	view := c.viewTransferRequest(request)
	c.Header().Set("Location", view.Links.Self)
	writeJSON(c, http.StatusCreated, view)
	return nil
}

func (h handler) listTransferRequests(c call) error {
	query, err := c.listQuery(app.TransferSortKeys, "status")
	if err != nil {
		return err
	}
	page, err := h.service.ListTransferRequests(c.caller, query)
	if err != nil {
		return err
	}
	requests := viewAll(page, c.viewTransferRequest)
	writeJSON(c, http.StatusOK, struct {
		TransferRequests []transferRequestView `json:"transfer_requests"`
		Links            listLinks             `json:"links"`
	}{
		TransferRequests: requests,
		Links: c.links("/zones/tasks/transfer_requests", len(requests), query.Limit,
			func() string { return requests[len(requests)-1].ID }),
	})
	return nil
}

func (h handler) showTransferRequest(c call) error {
	request, err := h.service.GetTransferRequest(c.caller, c.path("zone_transfer_request_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewTransferRequest(request))
	return nil
}

func (h handler) updateTransferRequest(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	request, err := h.service.UpdateTransferRequest(c.caller, c.path("zone_transfer_request_id"), body)
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewTransferRequest(request))
	return nil
}

func (h handler) deleteTransferRequest(c call) error {
	if err := h.service.DeleteTransferRequest(c.caller, c.path("zone_transfer_request_id")); err != nil {
		return err
	}
	c.WriteHeader(http.StatusNoContent)
	return nil
}

func (h handler) createTransferAccept(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	accept, err := h.service.AcceptTransfer(c.caller, body)
	if err != nil {
		return err
	}
	view := c.viewTransferAccept(accept)
	c.Header().Set("Location", view.Links.Self)
	writeJSON(c, http.StatusCreated, view)
	return nil
}

func (h handler) listTransferAccepts(c call) error {
	query, err := c.listQuery(app.TransferSortKeys, "status")
	if err != nil {
		return err
	}
	page, err := h.service.ListTransferAccepts(c.caller, query)
	if err != nil {
		return err
	}
	accepts := viewAll(page, c.viewTransferAccept)
	writeJSON(c, http.StatusOK, struct {
		TransferAccepts []transferAcceptView `json:"transfer_accepts"`
		Links           listLinks            `json:"links"`
		Metadata        listMetadata         `json:"metadata"`
	}{
		TransferAccepts: accepts,
		Links: c.links("/zones/tasks/transfer_accepts", len(accepts), query.Limit,
			func() string { return accepts[len(accepts)-1].ID }),
		Metadata: listMetadata{TotalCount: page.Total},
	})
	return nil
}

func (h handler) showTransferAccept(c call) error {
	accept, err := h.service.GetTransferAccept(c.caller, c.path("transfer_accept_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewTransferAccept(accept))
	return nil
}
