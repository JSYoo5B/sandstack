package dns

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	defaultLimit = 20
	maximumLimit = 1000
	maxBody      = 114688
)

// call is one authenticated request.
type call struct {
	handler
	http.ResponseWriter
	request *http.Request
	caller  app.Caller
	query   parameters
}

type operation func(call) error

var pathParameter = regexp.MustCompile(`\{([a-z_]+)\}`)

func pathParameters(pattern string) []string {
	var names []string
	for _, match := range pathParameter.FindAllStringSubmatch(pattern, -1) {
		names = append(names, match[1])
	}
	return names
}

// serve builds the request context before the operation runs, as Designate's
// middleware does ahead of its controllers.
func (h handler) serve(operate operation, identifiers []string, mediaType string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := h.newRequestID()
		w.Header().Set(requestIDHeader, requestID)
		token, err := h.tokenContext(r.Header.Get("X-Auth-Token"))
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// Designate's middleware does not hand the token's domain on, so the
		// policies take a domain token for a project token without a project.
		// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/api/middleware.py
		credentials := policy.Credentials{
			UserID: token.UserID, UserDomainID: token.UserDomainID,
			ProjectID: token.ProjectID, ProjectDomainID: token.ProjectDomainID,
		}
		if token.System {
			credentials.SystemScope = "all"
		}
		for _, role := range token.Roles {
			credentials.Roles = append(credentials.Roles, role.Name)
		}
		query := parseParameters(r.URL.RawQuery)
		caller, err := h.service.Caller(credentials, readOptions(r.Header, &query))
		if err != nil {
			// The middleware answers a refused option without a body.
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if accept := strings.Join(r.Header.Values("Accept"), ","); !webob.Accepts(accept, mediaType) {
			notAcceptable(accept).write(w, r)
			return
		}
		for _, name := range identifiers {
			if value := pathValue(r, name); !uuids.IsLike(value) {
				writeError(w, requestID, &app.Error{Kind: "invalid_uuid", Message: "Invalid UUID " + name + ": " + value})
				return
			}
		}
		if err := operate(call{handler: h, ResponseWriter: w, request: r, caller: caller, query: query}); err != nil {
			var raised exception
			if errors.As(err, &raised) {
				raised.write(w, r)
				return
			}
			writeError(w, requestID, err)
		}
	})
}

func (c call) path(name string) string { return pathValue(c.request, name) }

func pathValue(r *http.Request, name string) string {
	value := chi.URLParam(r, name)
	if decoded, err := url.PathUnescape(value); err == nil && r.URL.RawPath != "" {
		return decoded
	}
	return value
}

// readOptions reads the context headers and takes the context parameters out
// of the query. A parameter overrides its header.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/api/middleware.py
func readOptions(header http.Header, query *parameters) app.Options {
	options := app.Options{
		SudoProjectID:      header.Get("X-Auth-Sudo-Project-ID"),
		AllProjects:        isTrue(header.Get("X-Auth-All-Projects")),
		EditManagedRecords: isTrue(header.Get("X-Designate-Edit-Managed-Records")),
		HardDelete:         isTrue(header.Get("X-Designate-Hard-Delete")),
		DeleteShares:       isTrue(header.Get("X-Designate-Delete-Shares")),
	}
	if options.SudoProjectID == "" {
		options.SudoProjectID = header.Get("X-Auth-Sudo-Tenant-ID")
	}
	for _, name := range []string{"all_projects", "all_tenants"} {
		if value, ok := query.pop(name); ok {
			options.AllProjects = isTrue(value)
		}
	}
	if value, ok := query.pop("edit_managed_records"); ok {
		options.EditManagedRecords = isTrue(value)
	}
	return options
}

// isTrue is oslo.utils bool_from_string.
func isTrue(value string) bool {
	switch strings.ToLower(strings.TrimFunc(value, pythontext.IsSpace)) {
	case "1", "t", "true", "on", "y", "yes":
		return true
	default:
		return false
	}
}

type parameter struct{ name, value string }

// parameters is a query string in its original order, which links repeat.
type parameters []parameter

func parseParameters(raw string) parameters {
	var query parameters
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		name, value, _ := strings.Cut(part, "=")
		query = append(query, parameter{name: decodeParameter(name), value: decodeParameter(value)})
	}
	return query
}

func decodeParameter(text string) string {
	if decoded, err := url.QueryUnescape(text); err == nil {
		return decoded
	}
	return text
}

func (p *parameters) take(name string) (string, bool) {
	value, found := "", false
	*p = slices.DeleteFunc(*p, func(item parameter) bool {
		if item.name == name {
			value, found = item.value, true
		}
		return item.name == name
	})
	return value, found
}

// pop removes the first parameter of that name, as WebOb does, and leaves the
// repeated ones to be refused as filters.
func (p *parameters) pop(name string) (string, bool) {
	i := slices.IndexFunc(*p, func(item parameter) bool { return item.name == name })
	if i < 0 {
		return "", false
	}
	value := (*p)[i].value
	*p = slices.Delete(*p, i, i+1)
	return value, true
}

func (p parameters) encode() string {
	parts := make([]string, len(p))
	for i, item := range p {
		parts[i] = url.QueryEscape(item.name) + "=" + url.QueryEscape(item.value)
	}
	return strings.Join(parts, "&")
}

// listQuery reads the paging parameters and takes every other one as a
// filter.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/utils.py
func (c call) listQuery(sortKeys []string, filters ...string) (app.ListQuery, error) {
	rest := slices.Clone(c.query)
	query := app.ListQuery{Limit: defaultLimit, Filters: make(map[string]string)}
	if marker, ok := rest.take("marker"); ok {
		query.Marker = &marker
	}
	if limit, ok := rest.take("limit"); ok && limit != "" {
		value, err := readLimit(limit)
		if err != nil {
			return app.ListQuery{}, err
		}
		query.Limit = value
	}
	query.SortKey, _ = rest.take("sort_key")
	query.SortDir, _ = rest.take("sort_dir")
	if query.SortDir != "" && query.SortDir != "asc" && query.SortDir != "desc" {
		return app.ListQuery{}, &app.Error{
			Kind: "invalid_sort_dir", Message: "Unknown sort direction, must be 'desc' or 'asc'",
		}
	}
	if query.SortKey != "" && !slices.Contains(sortKeys, query.SortKey) {
		return app.ListQuery{}, &app.Error{
			Kind: app.KindInvalidSortKey, Message: "sort key must be one of ['" + strings.Join(sortKeys, "', '") + "']",
		}
	}
	if query.SortKey == "tenant_id" && !c.caller.AllProjects {
		query.SortKey = ""
	}
	return query, readFilters(rest, filters, query.Filters)
}

func readLimit(text string) (int64, error) {
	if strings.EqualFold(text, "max") {
		return maximumLimit, nil
	}
	if digits, ok := integers.Parse(text); ok {
		if value, err := strconv.ParseInt(digits, 10, 64); err == nil && value > 0 {
			return value, nil
		}
	}
	return 0, &app.Error{Kind: "invalid_limit", Message: "limit should be an integer between 1 and 1000"}
}

func readFilters(query parameters, accepted []string, filters map[string]string) error {
	seen := make(map[string]int)
	var names, duplicate, invalid []string
	for _, item := range query {
		if seen[item.name]++; seen[item.name] == 1 {
			names = append(names, item.name)
		}
		value := strings.ReplaceAll(item.value, "*", "%")
		for strings.Contains(value, "%%") {
			value = strings.ReplaceAll(value, "%%", "%")
		}
		filters[item.name] = value
	}
	for _, name := range names {
		switch {
		case seen[name] > 1:
			duplicate = append(duplicate, name)
		case !slices.Contains(accepted, name):
			invalid = append(invalid, name)
		}
	}
	switch {
	case len(duplicate) > 0:
		return &app.Error{Kind: app.KindBadRequest, Message: "Duplicate filters " + strings.Join(duplicate, ", ")}
	case len(invalid) > 0:
		return &app.Error{Kind: app.KindBadRequest, Message: "Invalid filters " + strings.Join(invalid, ", ")}
	default:
		return nil
	}
}

var errEmptyBody = &app.Error{Kind: "empty_request_body", Message: "Request Body is empty"}

// body decodes the request body. An empty or null body is an error of its
// own.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/api/v2/patches.py
func (c call) body() (any, error) {
	mediaType, _, _ := strings.Cut(c.request.Header.Get("Content-Type"), ";")
	switch mediaType {
	case "application/json":
	case "application/json-patch+json":
		// Designate raises NotImplementedError for a JSON patch.
		return nil, &app.Error{Kind: app.KindUnknown}
	default:
		return nil, &app.Error{
			Kind: "unsupported_content_type", Message: "Content-type must be application/json",
		}
	}
	data, err := c.readBody()
	if err != nil {
		return nil, err
	}
	return decodeBody(data)
}

func (c call) readBody() ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(c.request.Body, maxBody+1))
	if err != nil {
		return nil, &app.Error{Kind: app.KindUnknown}
	}
	if len(data) > maxBody {
		return nil, bodyTooLarge()
	}
	return data, nil
}

func decodeBody(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := decodeValue(decoder)
	if len(data) == 0 || err == nil && value == nil {
		return nil, errEmptyBody
	}
	if err == nil {
		if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
			return nil, &app.Error{Kind: "invalid_json", Message: "Extra data"}
		}
	}
	if err != nil {
		return nil, &app.Error{Kind: "invalid_json", Message: err.Error()}
	}
	return value, nil
}

// decodeValue keeps the member order of objects, which encoding/json loses.
func decodeValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('['):
		items := []any{}
		for decoder.More() {
			item, err := decodeValue(decoder)
			if err != nil {
				return nil, unfinished(err)
			}
			items = append(items, item)
		}
		_, err := decoder.Token()
		return items, unfinished(err)
	case json.Delim('{'):
		object := &app.Object{}
		for decoder.More() {
			name, err := decoder.Token()
			if err != nil {
				return nil, unfinished(err)
			}
			value, err := decodeValue(decoder)
			if err != nil {
				return nil, unfinished(err)
			}
			object.Set(name.(string), value)
		}
		_, err := decoder.Token()
		return object, unfinished(err)
	default:
		return token, nil
	}
}

func unfinished(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}
