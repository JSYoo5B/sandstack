package healthcheck

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	textPlain       = "text/plain"
	textHTML        = "text/html"
	applicationJSON = "application/json"
)

const token = "[!#$%&'*+\\-.^_`|~0-9A-Za-z]+"

var (
	mediaRangePattern = regexp.MustCompile("^(" + token + ")/(" + token + ")$")
	qualityPattern    = regexp.MustCompile(`^(0(\.\d{0,3})?|1(\.0{0,3})?)$`)
)

type mediaRange struct {
	mainType, subtype string
	params            bool
	quality           string
}

// negotiate picks a response type as WebOb's acceptable_offers does. A missing
// or invalid header, or one that accepts no offer, selects plain text.
func negotiate(header string) string {
	ranges, ok := parseAccept(header)
	if !ok {
		return textPlain
	}
	selected, selectedQuality := textPlain, 0.0
	for _, offer := range []string{textPlain, textHTML, applicationJSON} {
		if quality := offerQuality(offer, ranges); quality > selectedQuality {
			selected, selectedQuality = offer, quality
		}
	}
	return selected
}

func offerQuality(offer string, ranges []mediaRange) float64 {
	mainType, subtype, _ := strings.Cut(offer, "/")
	best, quality := 0, 0.0
	for _, item := range ranges {
		specificity := 0
		switch {
		case item.params:
		case item.mainType == mainType && item.subtype == subtype:
			specificity = 3
		case item.mainType == mainType && item.subtype == "*":
			specificity = 2
		case item.mainType == "*" && item.subtype == "*":
			specificity = 1
		}
		if specificity > best {
			best, quality = specificity, qualityValue(item.quality)
		}
	}
	return quality
}

func qualityValue(text string) float64 {
	value, _ := strconv.ParseFloat(text, 64)
	return value
}

func parseAccept(header string) ([]mediaRange, bool) {
	var ranges []mediaRange
	for _, element := range strings.Split(header, ",") {
		if element = strings.Trim(element, " \t"); element == "" {
			continue
		}
		parts := strings.Split(element, ";")
		match := mediaRangePattern.FindStringSubmatch(strings.Trim(parts[0], " \t"))
		if match == nil || (match[1] == "*" && match[2] != "*") {
			return nil, false
		}
		item := mediaRange{mainType: strings.ToLower(match[1]), subtype: strings.ToLower(match[2]), quality: "1"}
		for _, part := range parts[1:] {
			name, value, found := strings.Cut(strings.Trim(part, " \t"), "=")
			if !found {
				return nil, false
			}
			if !strings.EqualFold(name, "q") {
				item.params = true
				continue
			}
			if !qualityPattern.MatchString(value) {
				return nil, false
			}
			item.quality = value
			break
		}
		ranges = append(ranges, item)
	}
	return ranges, len(ranges) > 0
}
