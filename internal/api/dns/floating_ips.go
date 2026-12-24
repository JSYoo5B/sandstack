package dns

import (
	"net/http"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

const floatingIPsPath = "/reverse/floatingips"

type floatingIPView struct {
	ID          string        `json:"id"`
	Description *string       `json:"description"`
	Address     string        `json:"address"`
	Name        string        `json:"ptrdname"`
	TTL         int64         `json:"ttl"`
	Action      domain.Action `json:"action"`
	Status      domain.Status `json:"status"`
	Links       selfLink      `json:"links"`
}

func (c call) viewFloatingIP(name domain.FloatingIPName) floatingIPView {
	return floatingIPView{
		ID: name.Key(), Description: name.Description, Address: name.Address, Name: name.Name, TTL: name.TTL,
		Action: name.Action, Status: name.Status, Links: selfLink{Self: c.url(floatingIPsPath + "/" + name.Key())},
	}
}

// listFloatingIPs ignores paging parameters and filters, as Designate does.
func (h handler) listFloatingIPs(c call) error {
	names, err := h.service.ListFloatingIPs(c.caller)
	if err != nil {
		return err
	}
	views := make([]floatingIPView, len(names))
	for i, name := range names {
		views[i] = c.viewFloatingIP(name)
	}
	writeJSON(c, http.StatusOK, page("floatingips", views, c.links(floatingIPsPath, 0, 0, nil)))
	return nil
}

func (h handler) showFloatingIP(c call) error {
	name, err := h.service.GetFloatingIP(c.caller, c.path("floating_ip_key"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewFloatingIP(name))
	return nil
}

// updateFloatingIP answers null when the request set no name.
func (h handler) updateFloatingIP(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	name, err := h.service.UpdateFloatingIP(c.caller, c.path("floating_ip_key"), body)
	if err != nil {
		return err
	}
	if name == nil {
		writeJSON(c, http.StatusAccepted, nil)
		return nil
	}
	writeJSON(c, http.StatusAccepted, c.viewFloatingIP(*name))
	return nil
}
