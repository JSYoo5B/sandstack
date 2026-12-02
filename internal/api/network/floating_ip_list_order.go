package network

import (
	"errors"
	"net/url"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func parseFloatingIPListOrder(query url.Values) (app.FloatingIPListOrder, error) {
	empty := func(value string) bool { return value == "" }
	keys := slices.DeleteFunc(slices.Clone(query["sort_key"]), empty)
	directions := slices.DeleteFunc(slices.Clone(query["sort_dir"]), empty)
	if len(keys) == 0 && len(directions) == 0 {
		return app.FloatingIPOrderID, nil
	}
	if len(keys) == 1 && keys[0] == "floating_ip_address" && len(directions) == 1 {
		switch directions[0] {
		case "asc":
			return app.FloatingIPOrderAddressAscending, nil
		case "desc":
			return app.FloatingIPOrderAddressDescending, nil
		}
	}
	return app.FloatingIPOrderID, errors.New("Floating IP address sorting requires sort_key=floating_ip_address and sort_dir=asc or desc.")
}
