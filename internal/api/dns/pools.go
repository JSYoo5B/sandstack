package dns

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

// poolView has no value for the properties the migrations leave empty.
type poolView struct {
	ID          string            `json:"id"`
	ProjectID   *string           `json:"project_id"`
	Name        string            `json:"name"`
	Description *string           `json:"description"`
	Attributes  map[string]string `json:"attributes"`
	NameServers []nameServerView  `json:"ns_records"`
	CreatedAt   *string           `json:"created_at"`
	UpdatedAt   *string           `json:"updated_at"`
	Links       selfLink          `json:"links"`
}

func (c call) viewPool(pool domain.Pool) poolView {
	return poolView{
		ID: pool.ID, Name: pool.Name, Attributes: map[string]string{}, NameServers: viewNameServers(pool.NameServers),
		Links: selfLink{Self: c.url("/pools/" + pool.ID)},
	}
}

func (h handler) listPools(c call) error {
	query, err := c.listQuery(app.PoolSortKeys, "name")
	if err != nil {
		return err
	}
	pools, err := h.service.ListPools(c.caller, query)
	if err != nil {
		return err
	}
	views := make([]poolView, len(pools))
	for i, pool := range pools {
		views[i] = c.viewPool(pool)
	}
	links := c.links("/pools", len(views), query.Limit, func() string { return views[len(views)-1].ID })
	writeJSON(c, http.StatusOK, page("pools", views, links))
	return nil
}

func (h handler) showPool(c call) error {
	pool, err := h.service.GetPool(c.caller, c.path("pool_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewPool(pool))
	return nil
}
