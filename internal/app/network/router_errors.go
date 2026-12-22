package network

import (
	"fmt"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type routerRefusal struct {
	kind    error
	message string
}

func (e *routerRefusal) Error() string { return e.message }

func (e *routerRefusal) Unwrap() error { return e.kind }

func refuseRouter(kind error, format string, args ...any) error {
	return &routerRefusal{kind: kind, message: fmt.Sprintf(format, args...)}
}

func routerInUse(routerID string, portIDs []string) error {
	slices.Sort(portIDs)
	return refuseRouter(ErrRouterInUse, "Router %s has ports still attached: %s", routerID, strings.Join(portIDs, ", "))
}

func gatewayInUseByFloatingIP(routerID, networkID string) error {
	return refuseRouter(ErrRouterGatewayInUseByFloatingIP,
		"Gateway cannot be updated for router %s, since a gateway to external network %s "+
			"is required by one or more floating IPs.", routerID, networkID)
}

func invalidRouterRoutes(routes []domain.RouterRoute, reason string) error {
	entries := make([]string, len(routes))
	for i, route := range routes {
		entries[i] = fmt.Sprintf("{'destination': '%s', 'nexthop': '%s'}", route.Destination, route.NextHop)
	}
	return refuseRouter(ErrInvalidRouterRoutes, "Invalid format for routes: [%s], %s",
		strings.Join(entries, ", "), reason)
}
