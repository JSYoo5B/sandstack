package volume

import (
	"cmp"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const (
	manageableSnapshotsMember = "manageable-snapshots"
	manageableMaxLimit        = 1000
)

type manageableSort struct {
	key, direction string
}

func manageableSorts(query map[string]string) []manageableSort {
	sorts, sorted := query["sort"]
	if !sorted {
		key, keyed := query["sort_key"]
		if !keyed {
			key = "reference"
		}
		direction, directed := query["sort_dir"]
		if !directed {
			direction = "desc"
		}
		return []manageableSort{{strings.TrimSpace(key), strings.TrimSpace(direction)}}
	}
	var result []manageableSort
	for part := range strings.SplitSeq(strings.TrimSpace(sorts), ",") {
		key, direction, _ := strings.Cut(part, ":")
		if direction == "" {
			direction = "desc"
		}
		result = append(result, manageableSort{strings.TrimSpace(key), strings.TrimSpace(direction)})
	}
	return result
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_utils.py#L869-L926
func pageManageable(objects []app.BackendObject, query map[string]string) ([]app.BackendObject, string) {
	sorts := manageableSorts(query)
	slices.SortFunc(objects, func(a, b app.BackendObject) int {
		for _, order := range sorts {
			compared := strings.Compare(a.Name, b.Name)
			if order.key == "size" {
				compared = cmp.Compare(a.Size, b.Size)
			}
			if order.direction != "asc" {
				compared = -compared
			}
			if compared != 0 {
				return compared
			}
		}
		return strings.Compare(a.Name, b.Name)
	})
	start := 0
	if marker := query["marker"]; marker != "" {
		var reference any
		if json.Unmarshal([]byte(marker), &reference) != nil {
			return nil, "marker " + marker + " can not be analysed, please use json like format"
		}
		fields, _ := reference.(map[string]any)
		name, _ := fields["source-name"].(string)
		index := slices.IndexFunc(objects, func(object app.BackendObject) bool { return object.Name == name })
		if len(fields) != 1 || index < 0 {
			return nil, "marker not found: " + referenceRepr(reference)
		}
		start = index + 1
	}
	limit := manageableMaxLimit
	if value, found := query["limit"]; found {
		requested, _ := strconv.Atoi(strings.TrimSpace(value))
		limit = min(requested, manageableMaxLimit)
	}
	offset, _ := parseVolumeListOffset(cmp.Or(query["offset"], "0"))
	first := min(start+offset, len(objects))
	last := min(start+offset+limit, len(objects))
	return objects[first:max(first, last)], ""
}

func referenceRepr(value any) string {
	switch typed := value.(type) {
	case nil:
		return "None"
	case bool:
		if typed {
			return "True"
		}
		return "False"
	case string:
		return pythontext.Repr(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case []any:
		parts := make([]string, len(typed))
		for i, item := range typed {
			parts[i] = referenceRepr(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		var parts []string
		for _, key := range slices.Sorted(maps.Keys(typed)) {
			parts = append(parts, pythontext.Repr(key)+": "+referenceRepr(typed[key]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return ""
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/manageable_volumes.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/manageable_snapshots.py
func (h handler) writeManageable(w http.ResponseWriter, r *http.Request, member string, query map[string]string) {
	snapshots := member == manageableSnapshotsMember
	objects := h.service.BackendVolumes()
	if snapshots {
		objects = h.service.BackendSnapshots()
	}
	objects, fault := pageManageable(objects, query)
	if fault != "" {
		writeInvalidInput(w, fault)
		return
	}
	detail := strings.HasSuffix(r.URL.Path, "/detail")
	views := make([]map[string]any, 0, len(objects))
	for _, object := range objects {
		view := map[string]any{
			"reference":      map[string]string{"source-name": object.Name},
			"size":           object.Size,
			"safe_to_manage": object.CinderID == "",
		}
		if snapshots {
			var origin any
			if object.Origin != "" {
				origin = object.Origin
			}
			view["source_reference"] = map[string]any{"source-name": origin}
		}
		if detail {
			view["reason_not_safe"], view["cinder_id"], view["extra_info"] = nil, nil, nil
			if object.CinderID != "" {
				view["reason_not_safe"], view["cinder_id"] = "already managed", object.CinderID
			}
		}
		views = append(views, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{member: views})
}
