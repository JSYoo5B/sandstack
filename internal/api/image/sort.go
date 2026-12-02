package image

import (
	"errors"
	"net/url"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

func trimImageSortValue(value string) string {
	return pythontext.TrimSpace(value)
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1603-L1658
func parseImageSort(query url.Values) (app.SortOrder, error) {
	keys, hasKey := query["sort_key"]
	directions, hasDirection := query["sort_dir"]
	expressions, hasExpression := query["sort"]
	key, direction := "created_at", "desc"
	if hasExpression {
		if hasKey || hasDirection {
			return 0, errors.New("Old and new sorting syntax cannot be combined")
		}
		if len(expressions) != 1 {
			return 0, errors.New("the image list sort accepts one expression")
		}
		expression := trimImageSortValue(expressions[0])
		if strings.Contains(expression, ",") {
			return 0, errors.New("the image list sort expression supports one key")
		}
		key, direction, _ = strings.Cut(expression, ":")
		if direction == "" {
			direction = "desc"
		}
		key, direction = trimImageSortValue(key), trimImageSortValue(direction)
	} else {
		if hasKey {
			if len(keys) != 1 {
				return 0, errors.New("image list parameters accept one value each")
			}
			key = trimImageSortValue(keys[0])
		}
		if hasDirection {
			if len(directions) != 1 {
				return 0, errors.New("image list parameters accept one value each")
			}
			direction = trimImageSortValue(directions[0])
		}
	}
	if key != "created_at" && key != "name" {
		return 0, errors.New("the image list supports only sort_key=created_at or name")
	}
	if direction != "asc" && direction != "desc" {
		return 0, errors.New("the image list sort_dir must be asc or desc")
	}
	switch {
	case key == "name" && direction == "asc":
		return app.SortNameAscending, nil
	case key == "name":
		return app.SortNameDescending, nil
	case direction == "asc":
		return app.SortCreatedAtAscending, nil
	default:
		return app.SortCreatedAtDescending, nil
	}
}
