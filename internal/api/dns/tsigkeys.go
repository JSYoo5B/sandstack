package dns

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

type tsigKeyView struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	Algorithm  string           `json:"algorithm"`
	Secret     string           `json:"secret"`
	Scope      domain.TSIGScope `json:"scope"`
	ResourceID string           `json:"resource_id"`
	CreatedAt  string           `json:"created_at"`
	UpdatedAt  *string          `json:"updated_at"`
	Links      selfLink         `json:"links"`
}

func (c call) viewTSIGKey(key domain.TSIGKey) tsigKeyView {
	return tsigKeyView{
		ID: key.ID, Name: key.Name, Algorithm: key.Algorithm, Secret: key.Secret,
		Scope: key.Scope, ResourceID: key.ResourceID,
		CreatedAt: key.CreatedAt.Format(timeFormat), UpdatedAt: formatTime(key.UpdatedAt),
		Links: selfLink{Self: c.url("/tsigkeys/" + key.ID)},
	}
}

func (h handler) createTSIGKey(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	key, err := h.service.CreateTSIGKey(c.caller, body)
	if err != nil {
		return err
	}
	view := c.viewTSIGKey(key)
	c.Header().Set("Location", view.Links.Self)
	writeJSON(c, http.StatusCreated, view)
	return nil
}

func (h handler) listTSIGKeys(c call) error {
	query, err := c.listQuery(app.TSIGKeySortKeys, "name", "algorithm", "scope")
	if err != nil {
		return err
	}
	found, err := h.service.ListTSIGKeys(c.caller, query)
	if err != nil {
		return err
	}
	views := viewAll(found, c.viewTSIGKey)
	links := c.links("/tsigkeys", len(views), query.Limit, func() string { return views[len(views)-1].ID })
	writeJSON(c, http.StatusOK, page("tsigkeys", views, links))
	return nil
}

func (h handler) showTSIGKey(c call) error {
	key, err := h.service.GetTSIGKey(c.caller, c.path("tsigkey_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewTSIGKey(key))
	return nil
}

func (h handler) updateTSIGKey(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	key, err := h.service.UpdateTSIGKey(c.caller, c.path("tsigkey_id"), body)
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewTSIGKey(key))
	return nil
}

func (h handler) deleteTSIGKey(c call) error {
	if err := h.service.DeleteTSIGKey(c.caller, c.path("tsigkey_id")); err != nil {
		return err
	}
	c.WriteHeader(http.StatusNoContent)
	return nil
}
