package webob

// Accepts reports whether an Accept header admits a media type. A header
// without any valid media range admits everything.
func Accepts(accept, media string) bool {
	ranges := parseAccept(accept)
	quality, matched := acceptQuality(ranges, media)
	return len(ranges) == 0 || matched && quality > 0
}
