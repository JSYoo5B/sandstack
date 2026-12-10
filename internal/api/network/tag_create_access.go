package network

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

func (h handler) tagCreateAccess(r *http.Request) (app.TagCreateAccess, error) {
	context, err := h.tokenContext(r.Header.Get("X-Auth-Token"))
	if err != nil {
		return app.TagCreateAccess{}, err
	}
	var access app.TagCreateAccess
	for _, role := range context.Roles {
		switch pythontext.Lower(role.Name) {
		case "member":
			access.Member = true
		case "admin":
			access.Admin = true
		case "advsvc":
			access.Advsvc = true
		}
	}
	return access, nil
}
