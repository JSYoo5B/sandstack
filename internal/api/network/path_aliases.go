package network

import (
	"context"
	"net/http"
	"slices"
	"strings"
)

const qosSegment = "qos"

var (
	collectionSpellings = spellings(
		"address-groups", "address-scopes", "agents", "auto-allocated-topology", "availability_zones",
		"default-security-group-rules", "floatingip_pools", "floatingips", "flavors", "network-ip-availabilities",
		"networks", "ports", "quotas", "rbac-policies", "routers", "security-group-rules", "security-groups",
		"segments", "service-providers", "service_profiles", "subnetpools", "subnets", "trunks",
	)
	qosCollectionSpellings = spellings(append([]string{"policies", "rule-types"}, qosAliasCollections()...)...)
	subCollectionSpellings = spellings(append([]string{
		"dhcp-agents", "dhcp-networks", "l3-agents", "l3-routers", "next_providers", "port_forwardings",
		"service_profiles",
	}, qosRuleCollections()...)...)
)

func qosRuleCollections() []string {
	var names []string
	for _, kind := range qosRuleKinds {
		names = append(names, kind.collection())
	}
	return names
}

func qosAliasCollections() []string {
	var names []string
	for _, kind := range qosRuleKinds {
		if kind.aliased {
			names = append(names, "alias-"+strings.ReplaceAll(kind.collection(), "_", "-"))
		}
	}
	return names
}

func spellings(names ...string) map[string]string {
	served := make(map[string]string, len(names))
	for _, name := range names {
		served[strings.ReplaceAll(name, "_", "-")] = name
	}
	return served
}

type requestedPathKey struct{}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/root.py#L121-L148
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/manager.py#L275-L283
func AcceptPathAliases(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, networking := strings.CutPrefix(r.URL.Path, Path+"/")
		served := servedPath(rest)
		if !networking || served == rest {
			next.ServeHTTP(w, r)
			return
		}
		aliased := r.WithContext(context.WithValue(r.Context(), requestedPathKey{}, r.URL.Path))
		target := *r.URL
		target.Path = Path + "/" + served
		if raw, ok := strings.CutPrefix(target.RawPath, Path+"/"); ok {
			target.RawPath = Path + "/" + servedPath(raw)
		}
		aliased.URL = &target
		next.ServeHTTP(w, aliased)
	})
}

func servedPath(path string) string {
	segments := strings.Split(path, "/")
	if len(segments) > 1 && segments[0] == qosSegment {
		if _, known := servedCollection(segments[1]); known {
			segments = segments[1:]
		}
	}
	name, known := servedCollection(segments[0])
	if !known {
		return path
	}
	segments[0] = name
	if len(segments) > 2 {
		if sub, ok := subCollectionSpellings[strings.ReplaceAll(segments[2], "_", "-")]; ok {
			segments[2] = sub
		}
	}
	if _, qos := qosCollectionSpellings[strings.ReplaceAll(name, "_", "-")]; qos {
		segments = slices.Insert(segments, 0, qosSegment)
	}
	return strings.Join(segments, "/")
}

func servedCollection(segment string) (string, bool) {
	normalized := strings.ReplaceAll(segment, "_", "-")
	if name, ok := collectionSpellings[normalized]; ok {
		return name, true
	}
	name, ok := qosCollectionSpellings[normalized]
	return name, ok
}

func requestedPath(r *http.Request, served string) string {
	if path, ok := r.Context().Value(requestedPathKey{}).(string); ok {
		return path
	}
	return served
}
