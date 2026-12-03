package volume

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const maxDetailPageLimit = 1000

type detailListOptions struct {
	filter           app.ListFilter
	snapshotVolumeID *string
	marker           *string
	limit            int
	offset           int
	sort             app.SortOrder
}

func parseDetailListQuery(query url.Values, resource string, version Version) (detailListOptions, error) {
	options := detailListOptions{limit: maxDetailPageLimit}
	if resource == "volume" || resource == "snapshot" || resource == "backup" {
		options.sort = app.SortCreatedAtDescending
	}
	for field, values := range query {
		if field == "volume_id" && resource == "snapshot" {
			if len(values) == 0 {
				return detailListOptions{}, errors.New("the snapshot volume_id filter requires a value")
			}
			value := values[len(values)-1]
			options.snapshotVolumeID = &value
			continue
		}
		if field == "metadata" && resource == "volume" {
			options.filter.Metadata = parseVolumeMetadataFilter(values[len(values)-1])
			continue
		}
		if field == "bootable" && resource == "volume" && !version.AtLeast(3, 2) {
			bootable := parseBootableListFilter(values[len(values)-1])
			options.filter.Bootable = &bootable
			continue
		}
		if len(values) != 1 {
			return detailListOptions{}, errors.New(resource + " list parameters accept one value each")
		}
		switch field {
		case "name":
			options.filter.Name = &values[0]
		case "status":
			status := domain.State(values[0])
			options.filter.Status = &status
		case "marker":
			options.marker = &values[0]
		case "limit":
			limit, err := strconv.Atoi(strings.TrimSpace(values[0]))
			if err != nil || limit < 0 {
				return detailListOptions{}, errors.New("the " + resource + " list limit must be a nonnegative integer")
			}
			options.limit = min(limit, maxDetailPageLimit)
		case "offset":
			if resource != "volume" {
				return detailListOptions{}, errors.New("the " + resource + " list query contains an unsupported parameter")
			}
			offset, err := parseVolumeListOffset(values[0])
			if err != nil {
				return detailListOptions{}, err
			}
			options.offset = offset
		case "sort":
			if values[0] == "created_at:desc" &&
				(resource == "volume" || resource == "snapshot" || resource == "backup") {
				options.sort = app.SortCreatedAtDescending
			} else if (resource == "volume" || resource == "snapshot" || resource == "backup") &&
				values[0] == "created_at:asc" {
				options.sort = app.SortCreatedAtAscending
			} else if resource == "volume" && values[0] == "name:asc" {
				options.sort = app.SortNameAscending
			} else if resource == "volume" && values[0] == "name:desc" {
				options.sort = app.SortNameDescending
			} else if values[0] == "id:asc" {
				options.sort = app.SortIDAscending
			} else {
				if resource == "volume" {
					return detailListOptions{}, errors.New("the volume list supports id:asc, created_at:asc, created_at:desc, name:asc, or name:desc sorting")
				}
				return detailListOptions{}, errors.New("the " + resource + " list supports id:asc, created_at:asc, or created_at:desc sorting")
			}
		default:
			return detailListOptions{}, errors.New("the " + resource + " list query contains an unsupported parameter")
		}
	}
	return options, nil
}

func (h handler) detailListLinks(r *http.Request, query url.Values, path, nextMarker string) []volumeLink {
	if nextMarker == "" {
		return nil
	}
	query.Set("marker", nextMarker)
	return []volumeLink{{Rel: "next", Href: h.endpointURL(r, path) + "?" + query.Encode()}}
}
