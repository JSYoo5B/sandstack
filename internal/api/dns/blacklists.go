package dns

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

type blacklistView struct {
	ID          string   `json:"id"`
	Pattern     string   `json:"pattern"`
	Description *string  `json:"description"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   *string  `json:"updated_at"`
	Links       selfLink `json:"links"`
}

func (c call) viewBlacklist(blacklist domain.Blacklist) blacklistView {
	return blacklistView{
		ID: blacklist.ID, Pattern: blacklist.Pattern, Description: blacklist.Description,
		CreatedAt: blacklist.CreatedAt.Format(timeFormat), UpdatedAt: formatTime(blacklist.UpdatedAt),
		Links: selfLink{Self: c.url("/blacklists/" + blacklist.ID)},
	}
}

func (h handler) createBlacklist(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	blacklist, err := h.service.CreateBlacklist(c.caller, body)
	if err != nil {
		return err
	}
	view := c.viewBlacklist(blacklist)
	c.Header().Set("Location", view.Links.Self)
	writeJSON(c, http.StatusCreated, view)
	return nil
}

func (h handler) listBlacklists(c call) error {
	query, err := c.listQuery(app.BlacklistSortKeys, "pattern")
	if err != nil {
		return err
	}
	found, err := h.service.ListBlacklists(c.caller, query)
	if err != nil {
		return err
	}
	views := viewAll(found, c.viewBlacklist)
	links := c.links("/blacklists", len(views), query.Limit, func() string { return views[len(views)-1].ID })
	writeJSON(c, http.StatusOK, page("blacklists", views, links))
	return nil
}

func (h handler) showBlacklist(c call) error {
	blacklist, err := h.service.GetBlacklist(c.caller, c.path("blacklist_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewBlacklist(blacklist))
	return nil
}

func (h handler) updateBlacklist(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	blacklist, err := h.service.UpdateBlacklist(c.caller, c.path("blacklist_id"), body)
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewBlacklist(blacklist))
	return nil
}

func (h handler) deleteBlacklist(c call) error {
	if err := h.service.DeleteBlacklist(c.caller, c.path("blacklist_id")); err != nil {
		return err
	}
	c.WriteHeader(http.StatusNoContent)
	return nil
}
