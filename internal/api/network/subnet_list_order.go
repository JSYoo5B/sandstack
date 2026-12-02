package network

import (
	"errors"
	"net/url"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func parseSubnetListOrder(query url.Values) (app.SubnetListOrder, error) {
	empty := func(value string) bool { return value == "" }
	keys := slices.DeleteFunc(slices.Clone(query["sort_key"]), empty)
	directions := slices.DeleteFunc(slices.Clone(query["sort_dir"]), empty)
	if len(keys) == 0 && len(directions) == 0 {
		return app.SubnetOrderID, nil
	}
	if len(keys) == 1 && keys[0] == "name" && len(directions) == 1 {
		switch directions[0] {
		case "asc":
			return app.SubnetOrderNameAscending, nil
		case "desc":
			return app.SubnetOrderNameDescending, nil
		}
	}
	return app.SubnetOrderID, errors.New("Subnet name sorting requires sort_key=name and sort_dir=asc or desc.")
}
