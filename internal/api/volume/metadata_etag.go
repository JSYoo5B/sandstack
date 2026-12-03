package volume

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"
)

const legacyContentType = "text/html; charset=UTF-8"

var entityTagPattern = regexp.MustCompile(`(?:^|\s)(W/)?"((?:\\"|.)*?)"`)

func metadataDocument(values map[string]string) []byte {
	var builder strings.Builder
	builder.WriteString(`{"metadata": {`)
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for i, key := range keys {
		if i > 0 {
			builder.WriteString(", ")
		}
		writePythonJSONString(&builder, key)
		builder.WriteString(": ")
		writePythonJSONString(&builder, values[key])
	}
	builder.WriteString("}}")
	return []byte(builder.String())
}

func writePythonJSONString(builder *strings.Builder, value string) {
	builder.WriteByte('"')
	for _, char := range value {
		switch {
		case char == '"':
			builder.WriteString(`\"`)
		case char == '\\':
			builder.WriteString(`\\`)
		case char == '\n':
			builder.WriteString(`\n`)
		case char == '\r':
			builder.WriteString(`\r`)
		case char == '\t':
			builder.WriteString(`\t`)
		case char == '\b':
			builder.WriteString(`\b`)
		case char == '\f':
			builder.WriteString(`\f`)
		case char >= ' ' && char <= '~':
			builder.WriteRune(char)
		case char > 0xFFFF:
			high, low := utf16.EncodeRune(char)
			fmt.Fprintf(builder, `\u%04x\u%04x`, high, low)
		default:
			fmt.Fprintf(builder, `\u%04x`, char)
		}
	}
	builder.WriteByte('"')
}

func metadataEntityTag(document []byte) string {
	sum := md5.Sum(document)
	return hex.EncodeToString(sum[:])
}

func writeMetadataDocument(w http.ResponseWriter, values map[string]string) {
	document := metadataDocument(values)
	w.Header().Set("Etag", metadataEntityTag(document))
	w.Header().Set("Content-Type", legacyContentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(document)
}

func writePreconditionFailed(w http.ResponseWriter) {
	w.Header().Set("Content-Type", legacyContentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusPreconditionFailed)
}

func metadataPreconditionHolds(r *http.Request, read func() (map[string]string, error)) (bool, error) {
	if !volumeVersion(r).AtLeast(3, 15) {
		return true, nil
	}
	header := strings.Join(r.Header.Values("If-Match"), ", ")
	if header == "" || header == "*" {
		return true, nil
	}
	values, err := read()
	if err != nil {
		return false, err
	}
	return slices.Contains(ifMatchTags(header), metadataEntityTag(metadataDocument(values))), nil
}

func ifMatchTags(header string) []string {
	matches := entityTagPattern.FindAllStringSubmatch(header, -1)
	if len(matches) == 0 {
		return []string{header}
	}
	tags := make([]string, 0, len(matches))
	for _, match := range matches {
		if match[1] == "" {
			tags = append(tags, match[2])
		}
	}
	return tags
}
