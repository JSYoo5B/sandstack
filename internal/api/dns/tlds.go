package dns

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

type tldView struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description *string  `json:"description"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   *string  `json:"updated_at"`
	Links       selfLink `json:"links"`
}

func (c call) viewTLD(tld domain.TLD) tldView {
	return tldView{
		ID: tld.ID, Name: tld.Name, Description: tld.Description,
		CreatedAt: tld.CreatedAt.Format(timeFormat), UpdatedAt: formatTime(tld.UpdatedAt),
		Links: selfLink{Self: c.url("/tlds/" + tld.ID)},
	}
}

func (h handler) createTLD(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	tld, err := h.service.CreateTLD(c.caller, body)
	if err != nil {
		return err
	}
	view := c.viewTLD(tld)
	c.Header().Set("Location", view.Links.Self)
	writeJSON(c, http.StatusCreated, view)
	return nil
}

func (h handler) listTLDs(c call) error {
	query, err := c.listQuery(app.TLDSortKeys, "name", "description")
	if err != nil {
		return err
	}
	found, err := h.service.ListTLDs(c.caller, query)
	if err != nil {
		return err
	}
	views := viewAll(found, c.viewTLD)
	links := c.links("/tlds", len(views), query.Limit, func() string { return views[len(views)-1].ID })
	writeJSON(c, http.StatusOK, page("tlds", views, links))
	return nil
}

func (h handler) showTLD(c call) error {
	tld, err := h.service.GetTLD(c.caller, c.path("tld_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewTLD(tld))
	return nil
}

func (h handler) updateTLD(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	tld, err := h.service.UpdateTLD(c.caller, c.path("tld_id"), body)
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewTLD(tld))
	return nil
}

func (h handler) deleteTLD(c call) error {
	if err := h.service.DeleteTLD(c.caller, c.path("tld_id")); err != nil {
		return err
	}
	c.WriteHeader(http.StatusNoContent)
	return nil
}
