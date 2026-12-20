package identity

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	jsonMediaType     = "application/json"
	jsonHomeMediaType = "application/json-home"
)

//go:embed json_home.json
var jsonHomeSource []byte

var (
	jsonHomeV3   = compactJSONHome(jsonHomeSource)
	jsonHomeRoot = []byte(strings.NewReplacer(
		`"href":"/`, `"href":"/v3/`,
		`"href-template":"/`, `"href-template":"/v3/`,
	).Replace(string(jsonHomeV3)))
)

func compactJSONHome(source []byte) []byte {
	var compact bytes.Buffer
	if err := json.Compact(&compact, source); err != nil {
		panic(err)
	}
	return compact.Bytes()
}

var (
	acceptQualityPattern = regexp.MustCompile(`^-?\d+(\.\d+)?$`)
	acceptParamPattern   = regexp.MustCompile(`^([\w!#$%&'*+\-.^` + "`" + `|~]+)=("(?:[^"\\]|\\.)*"|[\w!#$%&'*+\-.^` + "`" + `|~]+)$`)
)

type acceptItem struct {
	mediaType   string
	params      []string
	quality     float64
	specificity []bool
}

func prefersJSONHome(header string) bool {
	items := parseAccept(header)
	best := ""
	bestQuality := -1.0
	var bestSpecificity []bool
	for _, candidate := range []string{jsonMediaType, jsonHomeMediaType} {
		index := slices.IndexFunc(items, func(item acceptItem) bool { return item.matches(candidate) })
		if index < 0 {
			continue
		}
		item := items[index]
		if item.quality <= 0 || item.quality < bestQuality {
			continue
		}
		if best == "" || item.quality > bestQuality || compareSpecificity(item.specificity, bestSpecificity) > 0 {
			best, bestQuality, bestSpecificity = candidate, item.quality, item.specificity
		}
	}
	return best == jsonHomeMediaType
}

func parseAccept(header string) []acceptItem {
	var items []acceptItem
	for _, raw := range splitAcceptList(header) {
		mediaType, rest, _ := strings.Cut(raw, ";")
		mediaType = strings.Trim(mediaType, " \t")
		if mediaType == "" {
			continue
		}
		item := acceptItem{mediaType: strings.ToLower(mediaType), quality: 1}
		valid := true
		for _, part := range strings.Split(rest, ";") {
			part = strings.Trim(part, " \t")
			match := acceptParamPattern.FindStringSubmatch(part)
			if match == nil {
				continue
			}
			key, value := strings.ToLower(match[1]), match[2]
			if unquoted, err := strconv.Unquote(value); err == nil && strings.HasPrefix(value, `"`) {
				value = unquoted
			}
			if key != "q" {
				item.params = append(item.params, key+"="+strings.ToLower(value))
				continue
			}
			quality, err := strconv.ParseFloat(value, 64)
			if !acceptQualityPattern.MatchString(value) || err != nil || quality < 0 || quality > 1 {
				valid = false
				break
			}
			item.quality = quality
		}
		if !valid {
			continue
		}
		slices.Sort(item.params)
		for _, part := range strings.SplitN(mediaType, "/", 2) {
			item.specificity = append(item.specificity, part != "*")
		}
		for range item.params {
			item.specificity = append(item.specificity, true)
		}
		items = append(items, item)
	}
	slices.SortStableFunc(items, func(a, b acceptItem) int {
		if order := compareSpecificity(b.specificity, a.specificity); order != 0 {
			return order
		}
		switch {
		case a.quality > b.quality:
			return -1
		case a.quality < b.quality:
			return 1
		}
		return 0
	})
	return items
}

func splitAcceptList(header string) []string {
	var items []string
	var item strings.Builder
	quoted, escaped := false, false
	for _, char := range header {
		switch {
		case escaped:
			escaped = false
		case quoted && char == '\\':
			escaped = true
		case char == '"':
			quoted = !quoted
		case !quoted && char == ',':
			if value := strings.Trim(item.String(), " \t"); value != "" {
				items = append(items, value)
			}
			item.Reset()
			continue
		}
		item.WriteRune(char)
	}
	if quoted {
		return nil
	}
	if value := strings.Trim(item.String(), " \t"); value != "" {
		items = append(items, value)
	}
	return items
}

func (item acceptItem) matches(value string) bool {
	itemType, itemSubtype, ok := strings.Cut(item.mediaType, "/")
	if !ok || (itemType == "*" && itemSubtype != "*") {
		return false
	}
	valueType, valueSubtype, _ := strings.Cut(value, "/")
	if itemType == "*" {
		return true
	}
	return itemType == valueType && (itemSubtype == "*" || (itemSubtype == valueSubtype && len(item.params) == 0))
}

func compareSpecificity(a, b []bool) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			if a[i] {
				return 1
			}
			return -1
		}
	}
	return len(a) - len(b)
}
