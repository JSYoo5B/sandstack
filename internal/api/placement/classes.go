package placement

import (
	"errors"
	"net/http"
	"strings"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/placement"
	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

func resourceClassView(name string) map[string]any {
	return map[string]any{"name": name, "links": []link{{"self", Path + "/resource_classes/" + name}}}
}

func (c *call) latestNamed(records []app.Named) time.Time {
	times := make([]time.Time, len(records))
	for i, record := range records {
		times[i] = record.ModifiedAt
	}
	return c.latest(times)
}

func listResourceClasses(c *call) error {
	classes := c.service.ResourceClasses()
	views := make([]map[string]any, len(classes))
	for i, class := range classes {
		views[i] = resourceClassView(class.Name)
	}
	c.modified(c.latestNamed(classes))
	return c.write(http.StatusOK, map[string]any{"resource_classes": views})
}

func createResourceClass(c *call) error {
	document, err := c.objectBody(resourceClassSchema)
	if err != nil {
		return err
	}
	name := document.text("name")
	if err := c.service.CreateResourceClass(name); err != nil {
		return conflict("Conflicting resource class already exists: %s", name)
	}
	c.located("/resource_classes/" + name)
	return c.empty(http.StatusCreated)
}

func showResourceClass(c *call) error {
	class, err := c.service.ResourceClass(c.path("name"))
	if err != nil {
		return err
	}
	c.modified(class.ModifiedAt)
	return c.write(http.StatusOK, resourceClassView(class.Name))
}

// updateResourceClass renames a class before microversion 1.7 and makes sure
// that it exists from then on.
func updateResourceClass(c *call) error {
	name := c.path("name")
	if c.version >= 7 {
		document := newObject()
		document.set("name", name)
		if message := resourceClassSchema.check(document); message != "" {
			return badRequest("JSON does not validate: %s", message)
		}
		status := http.StatusCreated
		if err := c.service.CreateResourceClass(name); errors.Is(err, app.ErrResourceClassExists) {
			status = http.StatusNoContent
		} else if err != nil {
			return err
		}
		c.located("/resource_classes/" + name)
		return c.empty(status)
	}
	document, err := c.objectBody(resourceClassSchema)
	if err != nil {
		return err
	}
	renamed := document.text("name")
	err = c.service.RenameResourceClass(name, renamed)
	switch {
	case errors.Is(err, app.ErrResourceClassExists):
		return conflict("Resource class already exists: %s", renamed)
	case errors.Is(err, app.ErrResourceClassStandard):
		return badRequest("Cannot update standard resource class %s", name)
	case err != nil:
		return err
	}
	return c.write(http.StatusOK, resourceClassView(renamed))
}

func deleteResourceClass(c *call) error {
	err := c.service.DeleteResourceClass(c.path("name"))
	switch {
	case errors.Is(err, app.ErrResourceClassStandard):
		return badRequest("Error in delete resource class: %s", err)
	case errors.Is(err, app.ErrResourceClassInUse):
		return conflict("Error in delete resource class: %s", err)
	case err != nil:
		return err
	}
	return c.empty(http.StatusNoContent)
}

func traitNames(traits []app.Named) []string {
	names := make([]string, len(traits))
	for i, trait := range traits {
		names[i] = trait.Name
	}
	return names
}

func listTraits(c *call) error {
	if err := c.query.check(traitsQuery); err != nil {
		return err
	}
	var filter app.TraitFilter
	if value, ok := c.query.last("name"); ok {
		operator, names, separated := strings.Cut(value, ":")
		if !separated {
			return badRequest("Badly formatted name parameter. Expected name query string parameter in form: "+
				"?name=[in|startswith]:[name1,name2|prefix]. Got: \"%s\"", value)
		}
		// Placement ignores any other operator.
		switch operator {
		case "in":
			filter.Names = strings.Split(names, ",")
		case "startswith":
			filter.Prefix = &names
		}
	}
	if value, ok := c.query.last("associated"); ok {
		associated := strings.ToLower(value) == "true"
		if !associated && strings.ToLower(value) != "false" {
			return badRequest(`The query parameter "associated" only accepts "true" or "false"`)
		}
		filter.Associated = &associated
	}
	traits := c.service.Traits(filter)
	c.modified(c.latestNamed(traits))
	return c.write(http.StatusOK, map[string]any{"traits": traitNames(traits)})
}

func showTrait(c *call) error {
	trait, err := c.service.Trait(c.path("name"))
	if err != nil {
		return notFound("%s", err)
	}
	c.modified(trait.ModifiedAt)
	return c.empty(http.StatusNoContent)
}

func ensureTrait(c *call) error {
	name := c.path("name")
	if customTrait.check(name) != "" {
		return badRequest("The trait is invalid. A valid trait must be no longer than 255 characters, " +
			"start with the prefix \"CUSTOM_\" and use following characters: \"A\"-\"Z\", \"0\"-\"9\" and \"_\"")
	}
	trait, created := c.service.EnsureTrait(name)
	c.located("/traits/" + name)
	c.modified(trait.ModifiedAt)
	if created {
		return c.empty(http.StatusCreated)
	}
	return c.empty(http.StatusNoContent)
}

func deleteTrait(c *call) error {
	err := c.service.DeleteTrait(c.path("name"))
	switch {
	case errors.Is(err, app.ErrNotFound):
		return notFound("%s", err)
	case errors.Is(err, app.ErrTraitStandard):
		return badRequest("%s", err)
	case errors.Is(err, app.ErrTraitInUse):
		return conflict("%s", err)
	case err != nil:
		return err
	}
	return c.empty(http.StatusNoContent)
}

func (c *call) writeProviderTraits(provider domain.ResourceProvider, traits []app.Named) error {
	c.modified(c.latestNamed(traits))
	return c.write(http.StatusOK, map[string]any{
		"traits": traitNames(traits), "resource_provider_generation": provider.Generation,
	})
}

func listProviderTraits(c *call) error {
	provider, traits, err := c.service.ProviderTraits(c.path("uuid"))
	if err != nil {
		return notFound("%s: %s", err, err)
	}
	return c.writeProviderTraits(provider, traits)
}

func setProviderTraits(c *call) error {
	document, err := c.objectBody(setTraitsSchema)
	if err != nil {
		return err
	}
	provider, traits, err := c.service.SetProviderTraits(c.path("uuid"),
		document.texts("traits"), document.optionalInteger("resource_provider_generation"))
	switch {
	case errors.Is(err, app.ErrProviderGeneration):
		return conflict("%s", generationAlreadyChanged).coded(codeConcurrentUpdate)
	case errors.Is(err, app.ErrTraitNotFound):
		return badRequest("%s", err)
	case err != nil:
		return err
	}
	return c.writeProviderTraits(provider, traits)
}

func deleteProviderTraits(c *call) error {
	if _, _, err := c.service.SetProviderTraits(c.path("uuid"), nil, nil); err != nil {
		return err
	}
	return c.empty(http.StatusNoContent)
}
