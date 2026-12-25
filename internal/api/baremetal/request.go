package baremetal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/big"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	maximumBody          = 1 << 20
	maximumProvisionBody = 64 << 20
	maximumDepth         = 25
)

// readBody applies the limits of Ironic's middleware to a request body.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/middleware/json_depth.py
func readBody(r *http.Request) ([]byte, error) {
	limit := int64(maximumBody)
	if strings.HasSuffix(strings.TrimRight(r.URL.Path, "/"), "/states/provision") {
		limit = maximumProvisionBody
	}
	tooLarge := fault{
		status: http.StatusRequestEntityTooLarge,
		detail: "Request body is too large. Please contact the service administrator.",
		bare:   true,
	}
	if r.ContentLength > limit {
		return nil, tooLarge
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	switch {
	case err != nil:
		return nil, invalid("The request body could not be read.")
	case int64(len(body)) > limit:
		return nil, tooLarge
	case strings.Contains(r.Header.Get("Content-Type"), "json") && !isShallow(body):
		return nil, fault{
			status: http.StatusBadRequest,
			detail: "Request body JSON is nested too deeply. Please contact the service administrator.",
			bare:   true,
		}
	}
	return body, nil
}

func isShallow(body []byte) bool {
	depth, quoted, escaped := 0, false, false
	for _, character := range body {
		switch {
		case escaped:
			escaped = false
		case quoted:
			escaped, quoted = character == '\\', character != '"'
		case character == '"':
			quoted = true
		case character == '{' || character == '[':
			depth++
			if depth > maximumDepth {
				return false
			}
		case character == '}' || character == ']':
			depth--
		}
	}
	return true
}

func decode(body []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("extra data after the JSON document")
	}
	return value, nil
}

// document is the body argument of a controller. An empty body is {}. Ironic
// lets the error of its JSON decoder escape as a server error.
func (c call) document() (any, error) {
	if len(c.body) == 0 {
		return map[string]any{}, nil
	}
	value, err := decode(c.body)
	if err != nil {
		return nil, fault{status: http.StatusInternalServerError, detail: "Expecting value: line 1 column 1 (char 0)"}
	}
	return value, nil
}

func (c call) object(name string) (map[string]any, error) {
	value, err := c.document()
	if err != nil {
		return nil, err
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, invalid("Schema error for %s: %s is not of type 'object'", name, app.Repr(value))
	}
	return object, nil
}

func (c call) unnamedObject() (map[string]any, error) {
	value, err := c.document()
	if err != nil {
		return nil, err
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, invalid("Schema error: %s is not of type 'object'", app.Repr(value))
	}
	return object, nil
}

// arguments are the named arguments of a controller, which Pecan takes from
// the query and from the members of a JSON body. The readers keep the first
// refusal, in the order in which Ironic validates the arguments.
type arguments struct {
	values map[string]any
	err    error
}

func (c call) givenArguments() *arguments {
	values := map[string]any{}
	query := webob.Query(c.request.URL.RawQuery)
	for name, given := range query {
		if len(given) == 1 {
			values[name] = given[0]
			continue
		}
		list := make([]any, len(given))
		for i, value := range given {
			list[i] = value
		}
		values[name] = list
	}
	media, _, _ := mime.ParseMediaType(c.request.Header.Get("Content-Type"))
	if !slices.Contains([]string{http.MethodGet, http.MethodPatch}, c.request.Method) && media == "application/json" {
		body, _ := decode(c.body)
		members, _ := body.(map[string]any)
		for name, value := range members {
			values[name] = value
		}
	}
	return &arguments{values: values}
}

var pageArguments = []string{"marker", "limit", "sort_key", "sort_dir"}

// arguments are the given ones. Ironic refuses a name that the controller does
// not declare ahead of any mistake in a value.
func (c call) arguments(declared ...string) *arguments {
	given := c.givenArguments()
	var unexpected []string
	for _, name := range slices.Sorted(maps.Keys(given.values)) {
		if !slices.Contains(declared, name) {
			unexpected = append(unexpected, name)
		}
	}
	if len(unexpected) > 0 {
		given.refuse(invalid("Unexpected arguments: %s", strings.Join(unexpected, ", ")))
	}
	return given
}

func (a *arguments) refuse(err error) {
	if a.err == nil {
		a.err = err
	}
}

func (a *arguments) require(name string) {
	if _, ok := a.values[name]; !ok {
		a.refuse(invalid("Missing mandatory parameter: %s", name))
	}
}

func (a *arguments) text(name string) *string {
	switch value := a.values[name].(type) {
	case nil:
	case string:
		return &value
	default:
		a.refuse(invalid("Expected string for %s: %s", name, app.Repr(value)))
	}
	return nil
}

func (a *arguments) boolean(name string) *bool {
	value := a.values[name]
	if value == nil {
		return nil
	}
	parsed, err := app.ParseBoolean(name, value)
	if err != nil {
		a.refuse(err)
		return nil
	}
	return &parsed
}

func (a *arguments) uuid(name string) *string {
	value := a.values[name]
	if value == nil {
		return nil
	}
	given, ok := value.(string)
	if !ok || !uuids.IsLike(given) {
		a.refuse(invalid("Expected UUID for %s: %s", name, plain(value)))
		return nil
	}
	return &given
}

func (a *arguments) uuidOrName(name string) *string {
	value := a.values[name]
	if value == nil {
		return nil
	}
	given, ok := value.(string)
	if !ok || !uuids.IsLike(given) && !app.IsLogicalName(given) {
		a.refuse(invalid("Expected UUID or name for %s: %s", name, plain(value)))
		return nil
	}
	return &given
}

func (a *arguments) integer(name string) *big.Int {
	value := a.values[name]
	if value == nil {
		return nil
	}
	given := plain(value)
	if app.ExceedsIntegerDigits(given) {
		a.refuse(invalid("Expected an integer for %s: %s", name, given))
		return nil
	}
	if digits, ok := integers.Parse(given); ok {
		if number, ok := new(big.Int).SetString(digits, 10); ok {
			return number
		}
	}
	a.refuse(invalid("Expected an integer for %s: %s", name, given))
	return nil
}

var macAddress = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

func (a *arguments) address(name string) *string {
	value := a.values[name]
	if value == nil {
		return nil
	}
	given, _ := value.(string)
	lowered := strings.ToLower(given)
	if !macAddress.MatchString(lowered) {
		a.refuse(invalid("Expected valid MAC address for %s: %s", name, plain(value)))
		return nil
	}
	return &lowered
}

// list is a comma-separated value in lower case without repetitions. The items
// of a repeated argument stay as they are.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/args.py#L122-L142
func (a *arguments) list(name string) []string {
	if repeated, ok := a.values[name].([]any); ok {
		items := make([]string, len(repeated))
		for i, item := range repeated {
			text, ok := item.(string)
			if !ok {
				a.refuse(invalid("Expected string for %s: %s", name, app.Repr(item)))
				return nil
			}
			items[i] = text
		}
		return items
	}
	given := a.text(name)
	if given == nil {
		return nil
	}
	items := []string{}
	seen := map[string]bool{}
	for _, item := range strings.Split(*given, ",") {
		if item = strings.ToLower(strings.TrimSpace(item)); item != "" && !seen[item] {
			seen[item] = true
			items = append(items, item)
		}
	}
	return items
}

func (a *arguments) steps(name string) []any {
	switch value := a.values[name].(type) {
	case nil:
	case []any:
		return value
	default:
		a.refuse(invalid("Expected types <class 'NoneType'>, <class 'list'> for %s: %s", name, plain(value)))
	}
	return nil
}

func (a *arguments) page() app.Page {
	page := app.Page{SortKey: "id", SortDir: "asc"}
	if marker := a.uuid("marker"); marker != nil {
		page.Marker = *marker
	}
	page.Limit = a.integer("limit")
	if key := a.text("sort_key"); key != nil {
		page.SortKey = *key
	}
	if direction := a.text("sort_dir"); direction != nil {
		page.SortDir = *direction
	}
	return page
}

func plain(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return app.Repr(value)
}

// checkFields are the refusals that every "fields" argument shares.
func (c call) checkFields(fields []string, hidden func(int, string) bool) error {
	if fields == nil {
		return nil
	}
	if c.caller.Minor < 8 {
		return notAcceptable()
	}
	for _, field := range fields {
		if hidden(c.caller.Minor, field) {
			return notAcceptable()
		}
	}
	return nil
}

// returnFields chooses the members of a listed resource; nil means all.
func (c call) returnFields(fields []string, detail *bool, defaults []string) ([]string, error) {
	full := detail != nil && *detail
	switch {
	case detail != nil && c.caller.Minor < 43:
		return nil, invalid("Invalid query parameter ?detail=%s received.", app.Repr(*detail))
	case fields != nil && full:
		return nil, invalid("Can not specify ?detail=True and fields in the same request.")
	case fields == nil && !full:
		return defaults, nil
	default:
		return fields, nil
	}
}

type pair struct{ name, value string }

// collection renders a page and its next link.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/collection.py
func (c call) collection(
	name, resource string, items []map[string]any, markers []string, page app.Page, fields []string, extra ...pair,
) error {
	limit := app.MaximumLimit
	if page.Limit != nil && page.Limit.IsInt64() && page.Limit.Int64() < app.MaximumLimit {
		limit = int(page.Limit.Int64())
	}
	document := map[string]any{name: items}
	if len(items) > 0 && len(items) == limit {
		parameters := append([]pair{{"sort_key", page.SortKey}, {"sort_dir", page.SortDir}}, extra...)
		if len(fields) > 0 {
			parameters = append(parameters, pair{"fields", strings.Join(fields, ",")})
		}
		parameters = append(parameters, pair{"limit", fmt.Sprint(limit)}, pair{"marker", markers[len(markers)-1]})
		query := make([]string, len(parameters))
		for i, parameter := range parameters {
			query[i] = parameter.name + "=" + url.QueryEscape(parameter.value)
			if parameter.name == "fields" {
				query[i] = parameter.name + "=" + parameter.value
			}
		}
		document["next"] = c.url() + "/v1/" + resource + "?" + strings.Join(query, "&")
	}
	return c.reply(http.StatusOK, document)
}

// pick keeps the requested members and the links.
func pick(view map[string]any, fields []string) map[string]any {
	if fields == nil {
		return view
	}
	for name := range view {
		if name != "links" && !slices.Contains(fields, name) {
			delete(view, name)
		}
	}
	return view
}

func checkKnown(view map[string]any, fields []string) error {
	var unknown []string
	for _, field := range fields {
		if _, ok := view[field]; !ok {
			unknown = append(unknown, field)
		}
	}
	if len(unknown) > 0 {
		return invalid(`Field(s) "%s" are not valid`, strings.Join(unknown, ", "))
	}
	return nil
}
