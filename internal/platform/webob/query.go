package webob

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxQueryParameters is the limit that net/url sets for the same map.
const maxQueryParameters = 10_000

var errTooManyParameters = errors.New("too many query parameters")

type QueryParameter struct{ Name, Value string }

// QueryParameters reads a query string in its original order. Nothing is
// malformed to WebOb: it separates parameters at both '&' and ';', and keeps
// an escape that it cannot decode as text.
//
// https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/compat.py#L96-L122
func QueryParameters(raw string) []QueryParameter {
	var parameters []QueryParameter
	for part := range strings.FieldsFuncSeq(raw, isSeparator) {
		name, value, _ := strings.Cut(part, "=")
		parameters = append(parameters, QueryParameter{Name: unquote(name), Value: unquote(value)})
	}
	return parameters
}

// ParseQuery fails only for more parameters than net/url takes.
func ParseQuery(raw string) (url.Values, error) {
	if strings.Count(raw, "&")+strings.Count(raw, ";") >= maxQueryParameters {
		return url.Values{}, errTooManyParameters
	}
	return Query(raw), nil
}

// Query reads any number of parameters, as WebOb does, so that a caller without
// a refusal of its own never acts on a query that lost its parameters.
func Query(raw string) url.Values {
	values := url.Values{}
	for _, parameter := range QueryParameters(raw) {
		values.Add(parameter.Name, parameter.Value)
	}
	return values
}

// QueryNames lists each parameter name once, where it first appears.
func QueryNames(raw string) []string {
	var names []string
	seen := map[string]bool{}
	for _, parameter := range QueryParameters(raw) {
		if !seen[parameter.Name] {
			seen[parameter.Name] = true
			names = append(names, parameter.Name)
		}
	}
	return names
}

// IsUTF8Query reports whether WebOb can decode the query. It raises a
// UnicodeDecodeError otherwise, which each service answers in its own way.
func IsUTF8Query(raw string) bool {
	return UndecodableText(raw) == ""
}

// UndecodableText is the first name or value that is not UTF-8.
func UndecodableText(raw string) string {
	for _, parameter := range QueryParameters(raw) {
		for _, text := range []string{parameter.Name, parameter.Value} {
			if !utf8.ValidString(text) {
				return text
			}
		}
	}
	return ""
}

func isSeparator(char rune) bool { return char == '&' || char == ';' }

func unquote(text string) string {
	text = strings.ReplaceAll(text, "+", " ")
	plain, rest, found := strings.Cut(text, "%")
	if !found {
		return text
	}
	var decoded strings.Builder
	decoded.WriteString(plain)
	for item := range strings.SplitSeq(rest, "%") {
		digits := item[:min(2, len(item))]
		if octet, ok := parseOctet(digits); ok {
			decoded.WriteByte(octet)
			decoded.WriteString(item[len(digits):])
		} else {
			decoded.WriteString("%" + item)
		}
	}
	return decoded.String()
}

// parseOctet reads up to two characters as Python's int does, which takes a
// single digit and ignores a space around it.
func parseOctet(digits string) (byte, bool) {
	digits = strings.Trim(digits, " ")
	if digits == "-0" {
		return 0, true
	}
	octet, err := strconv.ParseUint(digits, 16, 8)
	return byte(octet), err == nil
}
