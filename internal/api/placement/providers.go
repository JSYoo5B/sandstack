package placement

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/placement"
	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

type link struct {
	Rel  string `json:"rel"`
	Href string `json:"href"`
}

// providerView is the JSON form of a provider. Links do not name the host.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/handlers/resource_provider.py#L32-L66
func (c *call) providerView(provider domain.ResourceProvider) map[string]any {
	base := Path + "/resource_providers/" + provider.UUID
	links := []link{{"self", base}}
	for _, related := range []struct {
		rel   string
		since version
	}{{"inventories", 0}, {"usages", 0}, {"aggregates", 1}, {"traits", 6}, {"allocations", 11}} {
		if c.version >= related.since {
			links = append(links, link{related.rel, base + "/" + related.rel})
		}
	}
	view := map[string]any{
		"uuid": provider.UUID, "name": provider.Name, "generation": provider.Generation, "links": links,
	}
	if c.version >= 14 {
		view["parent_provider_uuid"] = nil
		if provider.ParentUUID != "" {
			view["parent_provider_uuid"] = provider.ParentUUID
		}
		view["root_provider_uuid"] = provider.RootUUID
	}
	return view
}

func listProviders(c *call) error {
	if err := c.query.check(providersQuery(c.version)); err != nil {
		return err
	}
	var filter app.ProviderFilter
	var err error
	if filter.MemberOf, filter.ForbiddenAggregates, err = c.query.memberOf("", c.version); err != nil {
		return err
	}
	if filter.Required, filter.ForbiddenTraits, err = c.query.required("", c.version); err != nil {
		return err
	}
	for name, field := range map[string]*string{
		"uuid": &filter.UUID, "name": &filter.Name, "in_tree": &filter.InTree,
	} {
		*field, _ = c.query.last(name)
	}
	if value, ok := c.query.last("resources"); ok {
		if filter.Resources, err = parseResources(value); err != nil {
			return err
		}
	}
	providers, err := c.service.Providers(filter)
	switch {
	case errors.Is(err, app.ErrResourceClassNotFound):
		return badRequest("Invalid resource class in resources parameter: %s", err)
	case errors.Is(err, app.ErrTraitNotFound):
		return badRequest(`Invalid trait(s) in "required" parameter: %s`, err)
	case err != nil:
		return err
	}
	views, times := make([]map[string]any, len(providers)), make([]time.Time, len(providers))
	for i, provider := range providers {
		views[i], times[i] = c.providerView(provider), provider.ModifiedAt()
	}
	c.modified(c.latest(times))
	return c.write(http.StatusOK, map[string]any{"resource_providers": views})
}

// latest is the last of the times, or now if there are none.
func (c *call) latest(times []time.Time) time.Time {
	if len(times) == 0 {
		return c.now()
	}
	return slices.MaxFunc(times, time.Time.Compare)
}

func createProvider(c *call) error {
	document, err := c.objectBody(providerSchema(c.version, true))
	if err != nil {
		return err
	}
	name := document.text("name")
	provider, err := c.service.CreateProvider(app.NewProvider{
		UUID: canonicalUUID(document.text("uuid")), Name: name,
		ParentUUID: document.optionalText("parent_provider_uuid"),
	})
	switch {
	case errors.Is(err, app.ErrProviderExists):
		return conflict("Conflicting resource provider %s already exists.", err).coded(codeDuplicateName)
	case errors.Is(err, app.ErrProviderAction):
		return badRequest(`Unable to create resource provider "%s", %s: %s`, name, provider.UUID, err)
	case err != nil:
		return err
	}
	c.located("/resource_providers/" + provider.UUID)
	if c.version < 20 {
		return c.empty(http.StatusCreated)
	}
	c.modified(provider.ModifiedAt())
	return c.write(http.StatusOK, c.providerView(provider))
}

// canonicalUUID writes a UUID that oslo.utils accepts as str(uuid.UUID(value))
// does.
func canonicalUUID(value string) string {
	digits := strings.ReplaceAll(strings.ReplaceAll(value, "urn:", ""), "uuid:", "")
	digits = strings.ToLower(strings.ReplaceAll(strings.Trim(digits, "{}"), "-", ""))
	if len(digits) != 32 {
		return value
	}
	return strings.Join([]string{digits[:8], digits[8:12], digits[12:16], digits[16:20], digits[20:]}, "-")
}

func showProvider(c *call) error {
	provider, err := c.service.Provider(c.path("uuid"))
	if err != nil {
		return err
	}
	c.modified(provider.ModifiedAt())
	return c.write(http.StatusOK, c.providerView(provider))
}

func updateProvider(c *call) error {
	uuid := c.path("uuid")
	previous, err := c.service.Provider(uuid)
	if err != nil {
		return err
	}
	document, err := c.objectBody(providerSchema(c.version, false))
	if err != nil {
		return err
	}
	name := document.text("name")
	provider, err := c.service.UpdateProvider(uuid, app.ProviderUpdate{
		Name: name, SetParent: document.has("parent_provider_uuid"),
		ParentUUID: document.optionalText("parent_provider_uuid"), AllowReparent: c.version >= 37,
	})
	switch {
	case errors.Is(err, app.ErrProviderExists):
		return conflict("Conflicting resource provider %s already exists.", name).coded(codeDuplicateName)
	case errors.Is(err, app.ErrProviderAction):
		return badRequest("Unable to save resource provider %s: %s", uuid, err)
	case err != nil:
		return err
	}
	// Placement answers with the time that it read before the change.
	c.modified(previous.UpdatedAt)
	return c.write(http.StatusOK, c.providerView(provider))
}

func deleteProvider(c *call) error {
	uuid := c.path("uuid")
	err := c.service.DeleteProvider(uuid)
	switch {
	case errors.Is(err, app.ErrProviderInUse):
		return conflict("Unable to delete resource provider %s: %s", uuid, err).coded(codeProviderInUse)
	case errors.Is(err, app.ErrNotFound):
		return notFound("No resource provider with uuid %s found for delete", uuid)
	case errors.Is(err, app.ErrProviderHasChildren):
		return conflict("Unable to delete parent resource provider %s: It has child resource providers.", uuid).
			coded(codeCannotDeleteParent)
	case err != nil:
		return err
	}
	return c.empty(http.StatusNoContent)
}

func listAggregates(c *call) error {
	provider, aggregates, err := c.service.Aggregates(c.path("uuid"))
	if err != nil {
		return err
	}
	return c.writeAggregates(provider, aggregates)
}

func setAggregates(c *call) error {
	uuid := c.path("uuid")
	if _, err := c.service.Provider(uuid); err != nil {
		return err
	}
	var aggregates []string
	var generation *int
	if c.version >= 19 {
		document, err := c.objectBody(setAggregatesSchema)
		if err != nil {
			return err
		}
		aggregates, generation = document.texts("aggregates"), document.optionalInteger("resource_provider_generation")
	} else {
		document, err := c.body(aggregateList)
		if err != nil {
			return err
		}
		aggregates = texts(document)
	}
	provider, err := c.service.SetAggregates(uuid, aggregates, generation)
	if errors.Is(err, app.ErrProviderGeneration) {
		return conflict("%s", generationAlreadyChanged).coded(codeConcurrentUpdate)
	}
	if err != nil {
		return err
	}
	return c.writeAggregates(provider, aggregates)
}

func (c *call) writeAggregates(provider domain.ResourceProvider, aggregates []string) error {
	if aggregates == nil {
		aggregates = []string{}
	}
	view := map[string]any{"aggregates": aggregates}
	if c.version >= 19 {
		view["resource_provider_generation"] = provider.Generation
	}
	c.modified(c.now())
	return c.write(http.StatusOK, view)
}
