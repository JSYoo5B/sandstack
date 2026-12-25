package conformance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
)

type Transcript struct {
	Scenario  string     `json:"scenario"`
	Target    string     `json:"target"`
	Exchanges []Exchange `json:"exchanges"`
}

type Exchange struct {
	Sequence        int               `json:"sequence"`
	Identity        string            `json:"identity,omitempty"`
	Method          string            `json:"method"`
	Service         string            `json:"service"`
	Path            string            `json:"path"`
	Query           string            `json:"query,omitempty"`
	RequestHeaders  map[string]string `json:"request_headers,omitempty"`
	RequestBody     any               `json:"request_body,omitempty"`
	Status          int               `json:"status"`
	ResponseHeaders map[string]string `json:"response_headers,omitempty"`
	ResponseBody    any               `json:"response_body,omitempty"`
	Polled          bool              `json:"polled,omitempty"`
}

func (e Exchange) Key() string {
	key := e.Method + " " + e.Service + " " + e.Path
	if e.Query != "" {
		key += "?" + e.Query
	}
	return key
}

var (
	recordedRequestHeaders = []string{
		"Content-Type",
		"Openstack-Auth-Receipt",
		"OpenStack-API-Version",
		"X-OpenStack-Nova-API-Version",
	}
	recordedResponseHeaders = []string{
		"Content-Type",
		"Openstack-Auth-Receipt",
		"Location",
		"OpenStack-API-Version",
		"Vary",
		"X-Compute-Request-Id",
		"X-OpenStack-Nova-API-Version",
		"X-Openstack-Request-Id",
		"X-Subject-Token",
	}
	secretKeys = map[string]bool{
		"adminPass":         true,
		"admin_pass":        true,
		"original_password": true,
		"password":          true,
		"secret":            true,
	}
	hostKeys = map[string]bool{
		"OS-EXT-SRV-ATTR:host":                true,
		"OS-EXT-SRV-ATTR:hypervisor_hostname": true,
		"binding:host_id":                     true,
		"host":                                true,
		"hypervisor_hostname":                 true,
		"os-vol-host-attr:host":               true,
	}
	opaqueListKeys = map[string]string{
		"audit_ids": "{audit-id}",
	}
	unorderedKeys = map[string]bool{
		"catalog":         true,
		"credentials":     true,
		"endpoints":       true,
		"projects":        true,
		"role_inferences": true,
		"roles":           true,
		// Neutron reads the rules of a group without an order.
		// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/models/securitygroup.py#L96-L99
		"security_group_rules": true,
		"tags":                 true,
	}
	catalogServices = map[string]string{
		"block-storage": "volume",
		"volume":        "volume",
		"volumev2":      "volume",
		"volumev3":      "volume",
	}

	uuidPattern      = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	hexPattern       = regexp.MustCompile(`\b[0-9a-f]{32,}\b`)
	requestIDPattern = regexp.MustCompile(`^req-[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	timePattern      = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?$`)
	macPattern       = regexp.MustCompile(`^[0-9a-fA-F]{2}(:[0-9a-fA-F]{2}){5}$`)
	digitPattern     = regexp.MustCompile(`\d`)
	fractionPattern  = regexp.MustCompile(`\.\d+`)
	versionSegment   = regexp.MustCompile(`^v\d+(\.\d+)?$`)
	projectSegment   = regexp.MustCompile(`^([0-9a-f]{32}|[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})$`)
)

type Normalizer struct {
	endpoints  []replacement
	layouts    []layout
	aliases    map[string]string
	substrings []replacement
	ids        map[string]string
	counters   map[string]int
	opaque     int
}

type replacement struct {
	value       string
	placeholder string
}

type layout struct {
	service string
	root    string
	version string
	tail    string
	scoped  bool
}

func NewNormalizer() *Normalizer {
	return &Normalizer{
		aliases:  map[string]string{},
		ids:      map[string]string{},
		counters: map[string]int{},
	}
}

func (n *Normalizer) Endpoint(service, prefix string) {
	if prefix == "" {
		return
	}
	prefix = strings.TrimRight(prefix, "/")
	for _, existing := range n.endpoints {
		if existing.value == prefix {
			return
		}
	}
	n.endpoints = append(n.endpoints, replacement{value: prefix, placeholder: service})
	sort.SliceStable(n.endpoints, func(i, j int) bool {
		return len(n.endpoints[i].value) > len(n.endpoints[j].value)
	})
	n.layout(service, prefix)
}

func (n *Normalizer) layout(service, prefix string) {
	parsed, err := url.Parse(prefix)
	if err != nil || parsed.Host == "" {
		return
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for index, segment := range segments {
		if !versionSegment.MatchString(segment) {
			continue
		}
		tail := segments[index+1:]
		found := layout{
			service: service,
			root:    parsed.Scheme + "://" + parsed.Host + joinSegments(segments[:index]),
			version: segment,
			tail:    joinSegments(tail),
			scoped:  len(tail) == 1 && projectSegment.MatchString(tail[0]),
		}
		for _, existing := range n.layouts {
			if existing.root == found.root && existing.tail == found.tail {
				return
			}
		}
		n.layouts = append(n.layouts, found)
		sort.SliceStable(n.layouts, func(i, j int) bool {
			return len(n.layouts[i].root+n.layouts[i].tail) > len(n.layouts[j].root+n.layouts[j].tail)
		})
		return
	}
}

func joinSegments(segments []string) string {
	if len(segments) == 0 {
		return ""
	}
	return "/" + strings.Join(segments, "/")
}

func (n *Normalizer) Catalog(entries []tokens.CatalogEntry, availability, region string) {
	if availability == "" {
		availability = "public"
	}
	for _, entry := range entries {
		if entry.Type == "identity" {
			continue
		}
		service := entry.Type
		if mapped, ok := catalogServices[service]; ok {
			service = mapped
		}
		for _, endpoint := range entry.Endpoints {
			if endpoint.Interface != availability {
				continue
			}
			if region != "" && endpoint.Region != region && endpoint.RegionID != region {
				continue
			}
			n.Endpoint(service, endpoint.URL)
		}
	}
}

func (n *Normalizer) Alias(value, label string) {
	if value == "" {
		return
	}
	n.aliases[value] = "{" + label + "}"
}

func (n *Normalizer) Scrub(value, label string) {
	if value == "" {
		return
	}
	n.substrings = append(n.substrings, replacement{value: value, placeholder: "{" + label + "}"})
	sort.SliceStable(n.substrings, func(i, j int) bool {
		return len(n.substrings[i].value) > len(n.substrings[j].value)
	})
}

func (n *Normalizer) Transcript(scenario, target string, raws []Raw) Transcript {
	transcript := Transcript{Scenario: scenario, Target: target, Exchanges: []Exchange{}}
	for index, raw := range raws {
		if raw.PollGroup != 0 && index+1 < len(raws) && raws[index+1].PollGroup == raw.PollGroup {
			if n.peekKey(raws[index+1]) == n.peekKey(raw) {
				continue
			}
		}
		exchange := n.exchange(raw)
		exchange.Polled = raw.PollGroup != 0
		exchange.Sequence = len(transcript.Exchanges) + 1
		transcript.Exchanges = append(transcript.Exchanges, exchange)
	}
	return transcript
}

func (n *Normalizer) peekKey(raw Raw) string {
	snapshot := n.snapshot()
	key := n.exchange(raw).Key()
	n.restore(snapshot)
	return key
}

type normalizerState struct {
	ids      map[string]string
	counters map[string]int
}

func (n *Normalizer) snapshot() normalizerState {
	state := normalizerState{ids: map[string]string{}, counters: map[string]int{}}
	for key, value := range n.ids {
		state.ids[key] = value
	}
	for key, value := range n.counters {
		state.counters[key] = value
	}
	return state
}

func (n *Normalizer) restore(state normalizerState) {
	n.ids = state.ids
	n.counters = state.counters
}

func (n *Normalizer) exchange(raw Raw) Exchange {
	exchange := Exchange{Identity: raw.Identity, Method: raw.Method, Status: raw.Status}
	if parsed, err := url.Parse(raw.URL); err == nil {
		exchange.Service, exchange.Path = n.location(parsed)
		exchange.Query = n.query(parsed.Query())
	}
	exchange.RequestHeaders = n.headers(raw.RequestHeader, recordedRequestHeaders)
	exchange.RequestBody = n.body(raw.RequestHeader, raw.RequestBody)
	if raw.TransportFailed {
		exchange.ResponseBody = map[string]any{"$transport": "failed"}
		return exchange
	}
	exchange.ResponseHeaders = n.headers(raw.ResponseHeader, recordedResponseHeaders)
	exchange.ResponseBody = n.body(raw.ResponseHeader, raw.ResponseBody)
	if exchange.Service == "identity" {
		exchange.ResponseBody = normalizeAuthenticationResponse(exchange.ResponseBody)
	}
	return exchange
}

func (n *Normalizer) location(parsed *url.URL) (string, string) {
	full := parsed.Scheme + "://" + parsed.Host + parsed.Path
	if service, rest, ok := n.match(full); ok {
		return service, n.path(rest)
	}
	return "{origin}", n.path(parsed.Path)
}

func (n *Normalizer) match(full string) (string, string, bool) {
	if service, rest, ok := n.endpoint(full); ok {
		return service, rest, true
	}
	for _, layout := range n.layouts {
		if !layout.scoped {
			continue
		}
		prefix := layout.root + "/" + layout.version + "/"
		if !strings.HasPrefix(full, prefix) {
			continue
		}
		project, _, _ := strings.Cut(strings.TrimPrefix(full, prefix), "/")
		if projectSegment.MatchString(project) {
			return layout.service, strings.TrimPrefix(full, prefix+project), true
		}
	}
	return "", "", false
}

func (n *Normalizer) endpoint(full string) (string, string, bool) {
	for _, endpoint := range n.endpoints {
		if full == endpoint.value || strings.HasPrefix(full, endpoint.value+"/") {
			return endpoint.placeholder, strings.TrimPrefix(full, endpoint.value), true
		}
	}
	return "", "", false
}

func (n *Normalizer) unversioned(full string) (string, string, bool) {
	for _, layout := range n.layouts {
		if full != layout.root && !strings.HasPrefix(full, layout.root+"/") {
			continue
		}
		rest := strings.TrimPrefix(full, layout.root)
		first, _, _ := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
		switch {
		case first == "" || versionSegment.MatchString(first):
			return layout.service + "-root", rest, true
		case layout.tail == "":
			return layout.service + "-bookmark", rest, true
		case layout.scoped && projectSegment.MatchString(first):
			return layout.service + "-bookmark", strings.TrimPrefix(rest, "/"+first), true
		case rest == layout.tail || strings.HasPrefix(rest, layout.tail+"/"):
			return layout.service + "-bookmark", strings.TrimPrefix(rest, layout.tail), true
		}
	}
	return "", "", false
}

func (n *Normalizer) path(path string) string {
	segments := strings.Split(path, "/")
	for index, segment := range segments {
		if segment == "" {
			continue
		}
		if unescaped, err := url.PathUnescape(segment); err == nil {
			segment = unescaped
		}
		segments[index] = n.text(segment, "")
	}
	joined := strings.Join(segments, "/")
	if !strings.HasPrefix(joined, "/") {
		joined = "/" + joined
	}
	return joined
}

func (n *Normalizer) query(values url.Values) string {
	if len(values) == 0 {
		return ""
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var parts []string
	for _, key := range keys {
		for _, value := range values[key] {
			parts = append(parts, n.text(key, "")+"="+n.text(value, key))
		}
	}
	return strings.Join(parts, "&")
}

func (n *Normalizer) headers(header http.Header, names []string) map[string]string {
	recorded := map[string]string{}
	for _, name := range names {
		values := header.Values(name)
		if len(values) == 0 {
			continue
		}
		value := strings.Join(values, ", ")
		switch http.CanonicalHeaderKey(name) {
		case "X-Subject-Token":
			value = "{token}"
		case "Openstack-Auth-Receipt":
			if value != "" {
				value = "{receipt}"
			}
		case "Vary":
			value = listHeader(value)
		default:
			value = n.text(value, name)
		}
		recorded[name] = value
	}
	if len(recorded) == 0 {
		return nil
	}
	return recorded
}

func listHeader(value string) string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return strings.Join(items, ", ")
}

func (n *Normalizer) body(header http.Header, body []byte) any {
	if len(body) == 0 {
		return nil
	}
	mediaType, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	if isJSON(mediaType) || (mediaType == "" && json.Valid(body)) {
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err == nil {
			return n.value(value, "")
		}
	}
	if strings.HasPrefix(mediaType, "text/") {
		return n.text(string(body), "")
	}
	return map[string]any{"$content_type": mediaType, "$length": len(body)}
}

func isJSON(mediaType string) bool {
	return mediaType == "application/json" ||
		strings.HasSuffix(mediaType, "+json") ||
		strings.HasSuffix(mediaType, "-json")
}

func (n *Normalizer) value(value any, key string) any {
	switch typed := value.(type) {
	case json.Number:
		// Designate derives a zone serial from the clock.
		if key == "serial" {
			return json.Number("0")
		}
		return typed
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for child := range typed {
			keys = append(keys, child)
		}
		sort.Strings(keys)
		normalized := make(map[string]any, len(typed))
		for _, child := range keys {
			normalized[n.key(child)] = n.value(typed[child], child)
		}
		return normalized
	case []any:
		if placeholder, ok := opaqueListKeys[key]; ok {
			opaque := make([]any, len(typed))
			for index, element := range typed {
				if _, isString := element.(string); isString {
					opaque[index] = placeholder
				} else {
					opaque[index] = n.value(element, "")
				}
			}
			return opaque
		}
		elements := typed
		if unorderedKeys[key] {
			elements = append([]any(nil), typed...)
			sort.SliceStable(elements, func(i, j int) bool {
				return sortKey(elements[i]) < sortKey(elements[j])
			})
			n.opaque++
			defer func() { n.opaque-- }()
		}
		normalized := make([]any, len(elements))
		for index, element := range elements {
			normalized[index] = n.value(element, key)
		}
		return normalized
	case string:
		return n.text(typed, key)
	default:
		return typed
	}
}

func sortKey(value any) string {
	object, ok := value.(map[string]any)
	if !ok {
		encoded, _ := json.Marshal(value)
		return string(encoded)
	}
	if _, ok := object["ethertype"]; ok {
		return securityGroupRuleSortKey(object)
	}
	if prior, ok := object["prior_role"].(map[string]any); ok {
		if name, ok := prior["name"].(string); ok {
			return name
		}
	}
	for _, field := range []string{"type", "interface", "name"} {
		if text, ok := object[field].(string); ok {
			region, _ := object["region"].(string)
			return text + "\x00" + region
		}
	}
	encoded, _ := json.Marshal(object)
	return string(encoded)
}

// The key leaves out the identifiers and times that differ between targets.
func securityGroupRuleSortKey(rule map[string]any) string {
	var key strings.Builder
	for _, field := range []string{
		"direction", "ethertype", "protocol", "port_range_min", "port_range_max", "remote_ip_prefix", "description",
	} {
		fmt.Fprintf(&key, "%v\x00", rule[field])
	}
	return key.String()
}

func (n *Normalizer) key(key string) string {
	key = n.scrubbed(key)
	if alias, ok := n.aliases[key]; ok {
		return alias
	}
	return n.identifiers(key)
}

func (n *Normalizer) text(value, key string) string {
	if value == "" {
		return value
	}
	if secretKeys[key] {
		return "{secret}"
	}
	if hostKeys[key] {
		return "{host}"
	}
	if rewritten, ok := n.url(value); ok {
		return rewritten
	}
	value = n.scrubbed(value)
	if alias, ok := n.aliases[value]; ok {
		return alias
	}
	if requestIDPattern.MatchString(value) {
		return "req-{uuid}"
	}
	switch {
	case timePattern.MatchString(value):
		return "{time:" + digitPattern.ReplaceAllString(fractionPattern.ReplaceAllString(value, ".f"), "0") + "}"
	case macPattern.MatchString(value):
		return "{mac}"
	}
	if address, err := netip.ParseAddr(value); err == nil {
		if address.Is4() {
			return "{ipv4}"
		}
		return "{ipv6}"
	}
	for _, alias := range n.longAliases() {
		value = strings.ReplaceAll(value, alias.value, alias.placeholder)
	}
	return n.identifiers(value)
}

func (n *Normalizer) longAliases() []replacement {
	var long []replacement
	for value, placeholder := range n.aliases {
		if len(value) >= 16 {
			long = append(long, replacement{value: value, placeholder: placeholder})
		}
	}
	sort.Slice(long, func(i, j int) bool {
		if len(long[i].value) != len(long[j].value) {
			return len(long[i].value) > len(long[j].value)
		}
		return long[i].value < long[j].value
	})
	return long
}

func (n *Normalizer) scrubbed(value string) string {
	for _, scrub := range n.substrings {
		value = strings.ReplaceAll(value, scrub.value, scrub.placeholder)
	}
	return value
}

func (n *Normalizer) url(value string) (string, bool) {
	if !strings.HasPrefix(value, "http://") && !strings.HasPrefix(value, "https://") {
		return "", false
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return "", false
	}
	full := parsed.Scheme + "://" + parsed.Host + parsed.Path
	service, path := n.location(parsed)
	if _, _, ok := n.match(full); !ok {
		if unversioned, rest, ok := n.unversioned(full); ok {
			service, path = unversioned, n.path(rest)
		}
	}
	rewritten := "{" + strings.Trim(service, "{}") + "}" + path
	if query := n.query(parsed.Query()); query != "" {
		rewritten += "?" + query
	}
	return rewritten, true
}

func (n *Normalizer) identifiers(value string) string {
	value = uuidPattern.ReplaceAllStringFunc(value, func(id string) string {
		return n.identifier(strings.ToLower(id), "uuid")
	})
	return hexPattern.ReplaceAllStringFunc(value, func(id string) string {
		return n.identifier(id, fmt.Sprintf("hex%d", len(id)))
	})
}

func (n *Normalizer) identifier(id, class string) string {
	if alias, ok := n.aliases[id]; ok {
		return alias
	}
	if placeholder, ok := n.ids[id]; ok {
		return placeholder
	}
	if n.opaque > 0 {
		return "{" + class + "}"
	}
	n.counters[class]++
	placeholder := fmt.Sprintf("{%s#%d}", class, n.counters[class])
	n.ids[id] = placeholder
	return placeholder
}
