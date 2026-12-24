package webob

import "strings"

// Accepts reports whether an Accept header admits a media type. A header
// without any valid media range admits everything.
func Accepts(accept, media string) bool {
	ranges := parseAccept(accept)
	quality, matched := acceptQuality(ranges, media)
	return len(ranges) == 0 || matched && quality > 0
}

// BestMatch returns the offer that WebOb's older Accept.best_match selects, or
// an empty string. Equal qualities go to the more specific media range, then to
// the earlier offer.
// https://github.com/Pylons/webob/blob/c0d70f985ff6f04dcc59822ca5216cfd0ada666c/src/webob/acceptparse.py#L1015-L1117
func BestMatch(accept string, offers ...string) string {
	best, bestQuality, bestWildcards := "", 0.0, 2
	for _, offer := range offers {
		mediaType, subtype, _ := strings.Cut(offer, "/")
		for _, accepted := range parseAccept(accept) {
			wildcards := 0
			if accepted.mediaType == "*" {
				wildcards++
			}
			if accepted.subtype == "*" {
				wildcards++
			}
			if accepted.quality <= 0 || accepted.quality < bestQuality ||
				accepted.quality == bestQuality && wildcards >= bestWildcards ||
				accepted.mediaType != "*" && accepted.mediaType != mediaType ||
				accepted.subtype != "*" && accepted.subtype != subtype {
				continue
			}
			best, bestQuality, bestWildcards = offer, accepted.quality, wildcards
		}
	}
	return best
}
