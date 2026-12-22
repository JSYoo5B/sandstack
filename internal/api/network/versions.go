package network

import "net/http"

type version struct {
	ID     string        `json:"id"`
	Status string        `json:"status"`
	Links  []versionLink `json:"links"`
}

type versionLink struct {
	Href string `json:"href"`
	Rel  string `json:"rel"`
}

func (h handler) listVersions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		Versions []version `json:"versions"`
	}{Versions: []version{{
		ID:     "v2.0",
		Status: "CURRENT",
		Links:  []versionLink{{Href: h.endpointURL(r, Path) + "/", Rel: "self"}},
	}}})
}

type apiResource struct {
	Name       string        `json:"name"`
	Collection string        `json:"collection"`
	Links      []versionLink `json:"links"`
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/root.py#L39-L110
func (h handler) listResources(w http.ResponseWriter, r *http.Request, _ string) {
	core := []struct{ name, collection string }{
		{"network", "networks"}, {"subnet", "subnets"}, {"subnetpool", "subnetpools"}, {"port", "ports"},
	}
	resources := make([]apiResource, len(core))
	for i, item := range core {
		resources[i] = apiResource{
			Name: item.name, Collection: item.collection,
			Links: []versionLink{{Href: h.endpointURL(r, Path+"/"+item.collection), Rel: "self"}},
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Resources []apiResource `json:"resources"`
	}{Resources: resources})
}
