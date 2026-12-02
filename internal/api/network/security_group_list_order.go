package network

import (
	"errors"
	"net/url"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func parseSecurityGroupListOrder(query url.Values) (app.SecurityGroupListOrder, error) {
	empty := func(value string) bool { return value == "" }
	keys := slices.DeleteFunc(slices.Clone(query["sort_key"]), empty)
	directions := slices.DeleteFunc(slices.Clone(query["sort_dir"]), empty)
	if len(keys) == 0 && len(directions) == 0 {
		return app.SecurityGroupOrderID, nil
	}
	if len(keys) == 1 && keys[0] == "name" && len(directions) == 1 {
		switch directions[0] {
		case "asc":
			return app.SecurityGroupOrderNameAscending, nil
		case "desc":
			return app.SecurityGroupOrderNameDescending, nil
		}
	}
	return app.SecurityGroupOrderID, errors.New("Security group name sorting requires sort_key=name and sort_dir=asc or desc.")
}
