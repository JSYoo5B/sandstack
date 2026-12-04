package image

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	errorMediaHTML  = "text/html"
	errorMediaJSON  = "application/json"
	errorMediaPlain = "text/plain"
	noContentType   = "text/html; charset=UTF-8"

	unauthorizedExplanation = "This server could not verify that you are authorized to access the document " +
		"you requested. Either you supplied the wrong credentials (e.g., bad password), or your browser does " +
		"not understand how to supply the credentials required."
)

var (
	errorTitles = map[int]string{
		http.StatusRequestedRangeNotSatisfiable: "Request Range Not Satisfiable",
	}
	errorBreakTag   = regexp.MustCompile(`(?is)<br.*?>`)
	errorCommentTag = regexp.MustCompile(`<!--|-->`)
	errorTag        = regexp.MustCompile(`(?s)<.*?>`)
)

func writeError(w http.ResponseWriter, r *http.Request, explanation string, code int) {
	writeErrorDetail(w, r, explanation, "", code)
}

func writeErrorDetail(w http.ResponseWriter, r *http.Request, explanation, detail string, code int) {
	const separator = "<br /><br />\n"
	tail := "\n\n"
	writeErrorBody(w, r, code, explanation+separator+detail+tail,
		escapeErrorHTML(explanation)+separator+escapeErrorHTML(detail)+tail)
}

func writeUnsupportedMedia(w http.ResponseWriter, r *http.Request, mediaType, detail string) {
	const prefix, middle = "The request media type ", " is not supported by this server.\n<br /><br />\n"
	writeErrorBody(w, r, http.StatusUnsupportedMediaType, prefix+mediaType+middle+detail,
		prefix+escapeErrorHTML(mediaType)+middle+escapeErrorHTML(detail))
}

func writeErrorBody(w http.ResponseWriter, r *http.Request, code int, message, htmlMessage string) {
	title := errorTitles[code]
	if title == "" {
		title = http.StatusText(code)
	}
	status := strconv.Itoa(code) + " " + title

	var contentType, body string
	switch negotiateErrorMedia(r.Header.Values("Accept")) {
	case errorMediaHTML:
		contentType = "text/html; charset=UTF-8"
		body = "<html>\n <head>\n  <title>" + status + "</title>\n </head>\n <body>\n  <h1>" + status +
			"</h1>\n  " + htmlMessage + "\n </body>\n</html>"
	case errorMediaJSON:
		contentType = "application/json"
		body = "{\"message\": " + encodeErrorString(message) + ", \"code\": " + encodeErrorString(status) +
			", \"title\": " + encodeErrorString(title) + "}"
	default:
		contentType = "text/plain; charset=UTF-8"
		body = status + "\n\n" + stripErrorTags(message)
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(code)
	_, _ = io.WriteString(w, body)
}

func writeNoContent(w http.ResponseWriter) {
	w.Header().Set("Content-Type", noContentType)
	w.WriteHeader(http.StatusNoContent)
}

type acceptRange struct {
	mediaType string
	subtype   string
	quality   float64
}

func negotiateErrorMedia(values []string) string {
	ranges := parseAccept(strings.Join(values, ","))
	type offer struct {
		media   string
		quality float64
	}
	var offers []offer
	for _, media := range []string{errorMediaHTML, errorMediaJSON} {
		quality, matched := acceptQuality(ranges, media)
		if matched && quality > 0 {
			offers = append(offers, offer{media: media, quality: quality})
		}
	}
	if len(offers) == 0 {
		return errorMediaPlain
	}
	sort.SliceStable(offers, func(i, j int) bool { return offers[i].quality > offers[j].quality })
	return offers[0].media
}

func parseAccept(header string) []acceptRange {
	var ranges []acceptRange
	for _, item := range strings.Split(header, ",") {
		parts := strings.Split(item, ";")
		mediaType, subtype, found := strings.Cut(strings.ToLower(strings.TrimSpace(parts[0])), "/")
		if !found || mediaType == "" || subtype == "" {
			continue
		}
		quality := 1.0
		for _, parameter := range parts[1:] {
			name, value, _ := strings.Cut(strings.TrimSpace(parameter), "=")
			if strings.EqualFold(strings.TrimSpace(name), "q") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
					quality = parsed
				}
			}
		}
		ranges = append(ranges, acceptRange{mediaType: mediaType, subtype: subtype, quality: quality})
	}
	return ranges
}

func acceptQuality(ranges []acceptRange, media string) (float64, bool) {
	mediaType, subtype, _ := strings.Cut(media, "/")
	specificity, quality := -1, 0.0
	for _, accepted := range ranges {
		current := -1
		switch {
		case accepted.mediaType == mediaType && accepted.subtype == subtype:
			current = 2
		case accepted.mediaType == mediaType && accepted.subtype == "*":
			current = 1
		case accepted.mediaType == "*" && accepted.subtype == "*":
			current = 0
		}
		if current > specificity {
			specificity, quality = current, accepted.quality
		}
	}
	return quality, specificity >= 0
}

func encodeErrorString(value string) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	encoded := strings.TrimSuffix(buffer.String(), "\n")
	var ascii strings.Builder
	for _, char := range encoded {
		switch {
		case char < 0x80:
			ascii.WriteRune(char)
		case char > 0xFFFF:
			char -= 0x10000
			fmt.Fprintf(&ascii, `\u%04x\u%04x`, 0xD800+(char>>10), 0xDC00+(char&0x3FF))
		default:
			fmt.Fprintf(&ascii, `\u%04x`, char)
		}
	}
	return ascii.String()
}

func escapeErrorHTML(value string) string {
	var escaped strings.Builder
	for _, char := range value {
		switch {
		case char == '&':
			escaped.WriteString("&amp;")
		case char == '<':
			escaped.WriteString("&lt;")
		case char == '>':
			escaped.WriteString("&gt;")
		case char == '"':
			escaped.WriteString("&quot;")
		case char == '\'':
			escaped.WriteString("&#x27;")
		case char >= 0x80:
			fmt.Fprintf(&escaped, "&#%d;", char)
		default:
			escaped.WriteRune(char)
		}
	}
	return escaped.String()
}

func stripErrorTags(value string) string {
	value = strings.ReplaceAll(value, "\n", " ")
	value = strings.ReplaceAll(value, "\r", "")
	value = errorBreakTag.ReplaceAllString(value, "\n")
	value = errorCommentTag.ReplaceAllString(value, "")
	return errorTag.ReplaceAllString(value, "")
}
