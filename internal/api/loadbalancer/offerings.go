package loadbalancer

import (
	"net/url"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// offeringKind is how the API spells flavors or availability zones.
type offeringKind struct {
	app.OfferingKind
	collection, name, listed string
	profiles, profile        string
	// listedProfiles and profileLinks are the names in a list of profiles.
	// Octavia forms the second one from the singular.
	listedProfiles, profileLinks string
	profileID, data              string
	capabilities                 string
	create, update               []attribute
	// named is set when the name takes the place of an ID.
	named bool
}

var offeringKinds = []offeringKind{
	{
		OfferingKind: app.Flavors, collection: "flavors", name: "flavor", listed: "flavors",
		profiles: "flavorprofiles", profile: "flavorprofile",
		listedProfiles: "flavorprofiles", profileLinks: "flavorprofile_links",
		profileID: "flavor_profile_id", data: "flavor_data", capabilities: "flavor_capabilities",
		create: flavorCreate, update: flavorUpdate,
	},
	{
		OfferingKind: app.AvailabilityZones, collection: "availabilityzones",
		name: "availability_zone", listed: "availability_zones",
		profiles: "availabilityzoneprofiles", profile: "availability_zone_profile",
		listedProfiles: "availability_zone_profiles", profileLinks: "availability_zone_profile_links",
		profileID: "availability_zone_profile_id", data: "availability_zone_data",
		capabilities: "availability_zone_capabilities",
		create:       zoneCreate, update: zoneUpdate, named: true,
	},
}

func (k offeringKind) body(offering domain.Offering) body {
	response := body{
		"id": offering.ID, "name": offering.Name, "description": offering.Description,
		"enabled": offering.Enabled, k.profileID: offering.ProfileID,
	}
	if k.named {
		delete(response, "id")
	}
	return response
}

func (k offeringKind) profileBody(profile domain.Profile) body {
	return body{
		"id": profile.ID, "name": profile.Name, "provider_name": profile.Provider, k.data: profile.Data,
	}
}

// argument and profileArgument are the controller parameters that WSME names.
func (k offeringKind) argument() string { return k.name + "_" }

func (k offeringKind) profileArgument() string { return k.name + "_profile_" }

// offeringID decodes the ID, because the name of a zone can hold any character.
func offeringID(c call) string {
	id := c.id("id")
	// Chi captures escaped parameters when it uses RawPath for routing.
	if c.URL.RawPath != "" {
		id, _ = url.PathUnescape(id)
	}
	return id
}

func (h handler) listOfferings(kind offeringKind) func(call) (any, error) {
	described := untagged(kind.body(domain.Offering{}))
	return func(c call) (any, error) {
		found, err := h.service.ListOfferings(c.caller, kind.OfferingKind)
		if err != nil {
			return nil, err
		}
		return h.list(c, described, kind.listed, bodies(found, kind.body))
	}
}

func (h handler) createOffering(kind offeringKind) func(call) (any, error) {
	return func(c call) (any, error) {
		given, err := readObject(c.Request, kind.argument(), kind.name, kind.create)
		if err != nil {
			return nil, err
		}
		request := app.OfferingCreate{
			Name: field[string](given, "name").Value, Description: or(given, "description", ""),
			Enabled: field[bool](given, "enabled").Value, ProfileID: field[string](given, kind.profileID).Value,
		}
		if !given.has("enabled") {
			enabled := true
			request.Enabled = &enabled
		}
		created, err := h.service.CreateOffering(c.caller, kind.OfferingKind, request)
		if err != nil {
			return nil, err
		}
		return body{kind.name: kind.body(created)}, nil
	}
}

func (h handler) getOffering(kind offeringKind) func(call) (any, error) {
	return func(c call) (any, error) {
		found, err := h.service.GetOffering(c.caller, kind.OfferingKind, offeringID(c))
		if err != nil {
			return nil, err
		}
		return show(c, kind.name, kind.body(found)), nil
	}
}

func (h handler) updateOffering(kind offeringKind) func(call) (any, error) {
	return func(c call) (any, error) {
		given, err := readObject(c.Request, kind.argument(), kind.name, kind.update)
		if err != nil {
			return nil, err
		}
		updated, err := h.service.UpdateOffering(c.caller, kind.OfferingKind, offeringID(c), app.OfferingUpdate{
			Name: field[string](given, "name"), Description: field[string](given, "description"),
			Enabled: field[bool](given, "enabled"),
		})
		if err != nil {
			return nil, err
		}
		return body{kind.name: kind.body(updated)}, nil
	}
}

func (h handler) deleteOffering(kind offeringKind) func(call) (any, error) {
	return func(c call) (any, error) {
		return nil, h.service.DeleteOffering(c.caller, kind.OfferingKind, offeringID(c))
	}
}

func (h handler) listProfiles(kind offeringKind) func(call) (any, error) {
	described := untagged(kind.profileBody(domain.Profile{}))
	return func(c call) (any, error) {
		found, err := h.service.ListProfiles(c.caller, kind.OfferingKind)
		if err != nil {
			return nil, err
		}
		entries, links, err := described.paginate(c.Request, c.page, bodies(found, kind.profileBody), h.endpointURL)
		if err != nil {
			return nil, err
		}
		return body{kind.listedProfiles: entries, kind.profileLinks: links}, nil
	}
}

func (h handler) createProfile(kind offeringKind) func(call) (any, error) {
	attributes := profileCreate(kind.data)
	return func(c call) (any, error) {
		given, err := readObject(c.Request, kind.profileArgument(), kind.profile, attributes)
		if err != nil {
			return nil, err
		}
		created, err := h.service.CreateProfile(c.caller, kind.OfferingKind, app.ProfileCreate{
			Name: field[string](given, "name").Value, Provider: field[string](given, "provider_name").Value,
			Data: field[string](given, kind.data).Value,
		})
		if err != nil {
			return nil, err
		}
		return body{kind.profile: kind.profileBody(created)}, nil
	}
}

func (h handler) getProfile(kind offeringKind) func(call) (any, error) {
	return func(c call) (any, error) {
		found, err := h.service.GetProfile(c.caller, kind.OfferingKind, c.id("id"))
		if err != nil {
			return nil, err
		}
		return show(c, kind.profile, kind.profileBody(found)), nil
	}
}

func (h handler) updateProfile(kind offeringKind) func(call) (any, error) {
	attributes := relaxed(profileCreate(kind.data))
	return func(c call) (any, error) {
		given, err := readObject(c.Request, kind.profileArgument(), kind.profile, attributes)
		if err != nil {
			return nil, err
		}
		updated, err := h.service.UpdateProfile(c.caller, kind.OfferingKind, c.id("id"), app.ProfileUpdate{
			Name: field[string](given, "name"), Provider: field[string](given, "provider_name"),
			Data: field[string](given, kind.data),
		})
		if err != nil {
			return nil, err
		}
		return body{kind.profile: kind.profileBody(updated)}, nil
	}
}

func (h handler) deleteProfile(kind offeringKind) func(call) (any, error) {
	return func(c call) (any, error) {
		return nil, h.service.DeleteProfile(c.caller, kind.OfferingKind, c.id("id"))
	}
}

func descriptionBody(described app.Description) body {
	return body{"name": described.Name, "description": described.Description}
}

func (h handler) listProviders(c call) (any, error) {
	found, err := h.service.ListProviders(c.caller)
	if err != nil {
		return nil, err
	}
	return body{"providers": selectFields(bodies(found, descriptionBody), c.page.fields)}, nil
}

// listCapabilities filters by name and description only and ignores any other
// parameter.
func (h handler) listCapabilities(kind offeringKind) func(call) (any, error) {
	return func(c call) (any, error) {
		found, err := h.service.ListCapabilities(c.caller, kind.OfferingKind, c.id("provider"))
		if err != nil {
			return nil, err
		}
		name, description := c.page.filters.Get("name"), c.page.filters.Get("description")
		kept := []body{}
		for _, capability := range found {
			if (name == "" || capability.Name == name) &&
				(description == "" || capability.Description == description) {
				kept = append(kept, descriptionBody(capability))
			}
		}
		return body{kind.capabilities: selectFields(kept, c.page.fields)}, nil
	}
}
