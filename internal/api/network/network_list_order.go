package network

import (
	"errors"
	"net/url"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func parseNetworkListOrder(query url.Values) (app.NetworkListOrder, error) {
	empty := func(value string) bool { return value == "" }
	keys := slices.DeleteFunc(slices.Clone(query["sort_key"]), empty)
	directions := slices.DeleteFunc(slices.Clone(query["sort_dir"]), empty)
	if len(keys) == 0 && len(directions) == 0 {
		return app.NetworkOrderID, nil
	}
	if len(keys) == 1 && len(directions) == 1 {
		switch [2]string{keys[0], directions[0]} {
		case [2]string{"name", "asc"}:
			return app.NetworkOrderNameAscending, nil
		case [2]string{"name", "desc"}:
			return app.NetworkOrderNameDescending, nil
		case [2]string{"mtu", "asc"}:
			return app.NetworkOrderMTUAscending, nil
		case [2]string{"mtu", "desc"}:
			return app.NetworkOrderMTUDescending, nil
		}
	}
	return app.NetworkOrderID, errors.New("Network sorting requires sort_key=name or sort_key=mtu and sort_dir=asc or desc.")
}
