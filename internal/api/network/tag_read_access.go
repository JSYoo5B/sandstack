package network

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

func (h handler) tagReadAccess(r *http.Request) (app.TagReadAccess, error) {
	context, err := h.tokenContext(r.Header.Get("X-Auth-Token"))
	if err != nil {
		return app.TagReadAccess{}, err
	}
	var access app.TagReadAccess
	switch {
	case context.System:
		access.ForeignScope = policy.ScopeSystem
	case context.DomainID != "":
		access.ForeignScope = policy.ScopeDomain
	}
	for _, role := range context.Roles {
		switch pythontext.Lower(role.Name) {
		case "reader":
			access.Reader = true
		case "admin":
			access.Admin = true
		case "advsvc":
			access.Advsvc = true
		}
	}
	return access, nil
}
