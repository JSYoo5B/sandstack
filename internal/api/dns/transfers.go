package dns

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
)

func (h handler) createTransferRequest(c call) error {
	body, err := c.body()
	if errors.Is(err, errEmptyBody) {
		body, err = &app.Object{}, nil
	}
	if err != nil {
		return err
	}
	request, err := h.service.CreateTransferRequest(c.caller, c.path("zone_id"), body)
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
