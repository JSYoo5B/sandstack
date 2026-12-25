package keymanager

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/keymanager"
	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

var (
	secretRefSchema = schema{types: []string{"string"}, minLength: 1}
	containerSchema = schema{
		types: []string{"object"}, concealed: true, required: []string{"type"},
		fields: []field{
			{"name", nullableText(255)},
			{"type", choice(domain.ContainerGeneric, domain.ContainerRSA, domain.ContainerCertificate)},
			{"secret_refs", schema{types: []string{"array"}, items: &schema{
				types: []string{"object"}, required: []string{"secret_ref"},
				fields: []field{{"name", nullableText(255)}, {"secret_ref", secretRefSchema}},
			}}},
		},
	}
	containerSecretSchema = schema{
		types: []string{"object"}, concealed: true, required: []string{"secret_ref"},
		fields: []field{{"name", text(255)}, {"secret_ref", secretRefSchema}},
	}
)

func findContainer(c *call) error {
	id := c.param("containerID")
	if !isUUID4(id) {
		return abort(http.StatusNotFound, "Not Found. Provided container id is invalid.")
	}
	container, err := c.service.Container(id)
	c.container = container
	return err
}

func (c *call) containerView(container domain.Container) map[string]any {
	secrets := make([]map[string]any, len(container.Secrets))
	for i, reference := range container.Secrets {
		secrets[i] = map[string]any{"name": reference.Name, "secret_ref": c.ref("secrets", reference.SecretID)}
	}
	consumers := make([]map[string]string, len(container.Consumers))
	for i, consumer := range container.Consumers {
		consumers[i] = map[string]string{"name": consumer.Name, "URL": consumer.URL}
	}
	return map[string]any{
		"created":       isoformat(container.CreatedAt),
		"updated":       isoformat(container.UpdatedAt),
		"status":        domain.StatusActive,
		"container_ref": c.ref("containers", container.ID),
		"name":          container.Name,
		"type":          container.Type,
		"creator_id":    creatorView(container.CreatorID),
		"secret_refs":   secrets,
		"consumers":     consumers,
	}
}

var listContainers = action{
	operation: "Containers(s) retrieval", allowed: allow("containers:get"),
	serve: func(c *call) error {
		query := webob.Query(c.r.URL.RawQuery)
		name, kind := query.Get("name"), query.Get("type")
		pattern := []rune(name)
		containers := slices.DeleteFunc(c.service.Containers(c.caller.ProjectID), func(container domain.Container) bool {
			return (name != "" && !matchesLike(pattern, container.Name)) || (kind != "" && container.Type != kind)
		})
		return writePage(c, "containers", "containers", containers, c.containerView)
	},
}

var createContainer = action{
	operation: "Container creation", allowed: allow("containers:post"), contentTypes: jsonOnly,
	serve: func(c *call) error {
		body, err := c.readBody("Container", containerSchema)
		if err != nil {
			return err
		}
		references, err := c.parseReferences(body)
		if err != nil {
			return err
		}
		if err := c.service.CheckQuota(c.caller.ProjectID, domain.QuotaContainers); err != nil {
			return err
		}
		container, err := c.service.CreateContainer(domain.Container{
			ProjectID: c.caller.ProjectID, CreatorID: c.caller.UserID,
			Name: optionalText(body, "name"), Type: textValue(body, "type"), Secrets: references,
		})
		var missing *app.ReferencedSecretError
		if errors.As(err, &missing) {
			return abort(http.StatusNotFound,
				fmt.Sprintf("Secret provided for '%s' doesn't exist.", textOrNone(missing.Name)))
		}
		if err != nil {
			return err
		}
		ref := c.ref("containers", container.ID)
		c.w.Header().Set("Location", ref)
		return c.json(http.StatusCreated, map[string]any{"container_ref": ref})
	},
}

// containerNames lists the reference names of the typed containers.
var containerNames = map[string]struct {
	allowed, required    []string
	unsupported, missing string
}{
	domain.ContainerRSA: {
		allowed:  []string{"public_key", "private_key", "private_key_passphrase"},
		required: []string{"public_key", "private_key"},
		unsupported: "only 'private_key', 'public_key' and 'private_key_passphrase' reference names are " +
			"allowed for RSA type",
		missing: "The minimum required reference names are 'public_key' and'private_key' for RSA type",
	},
	domain.ContainerCertificate: {
		allowed:  []string{"certificate", "private_key", "private_key_passphrase", "intermediates"},
		required: []string{"certificate"},
		unsupported: "only 'private_key', 'certificate' , 'private_key_passphrase',  or 'intermediates' " +
			"reference names are allowed for Certificate type",
		missing: "The minimum required reference name is 'certificate' for Certificate type",
	},
}

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/validators.py#L712-L826
func (c *call) parseReferences(body map[string]any) ([]domain.SecretReference, error) {
	listed, _ := body["secret_refs"].([]any)
	if len(listed) == 0 {
		return nil, nil
	}
	invalid := func(reason string) error { return invalidProperty("Container", reason, "secret_refs") }
	references := make([]domain.SecretReference, len(listed))
	names, ids := map[string]bool{}, map[string]bool{}
	for i, item := range listed {
		member := item.(map[string]any)
		references[i] = domain.SecretReference{
			Name: optionalText(member, "name"), SecretID: referencedID(textValue(member, "secret_ref")),
		}
		// A null name differs from an absent one, which counts as empty.
		key := "name:" + textValue(member, "name")
		if value, given := member["name"]; given && value == nil {
			key = "null"
		}
		names[key], ids[references[i].SecretID] = true, true
	}
	if len(names) != len(listed) {
		return nil, invalid("Duplicate reference names are not allowed")
	}
	if len(ids) != len(listed) {
		return nil, invalid("Duplicate secret ids are not allowed")
	}
	base := c.endpointURL(c.r, Path)
	for _, item := range listed {
		if !strings.HasPrefix(textValue(item.(map[string]any), "secret_ref"), base) {
			return nil, unsupportedField()
		}
	}
	rules, typed := containerNames[textValue(body, "type")]
	if !typed {
		return references, nil
	}
	for name := range names {
		if plain, ok := strings.CutPrefix(name, "name:"); !ok || !slices.Contains(rules.allowed, plain) {
			return nil, invalid(rules.unsupported)
		}
	}
	for _, name := range rules.required {
		if !names["name:"+name] {
			return nil, invalid(rules.missing)
		}
	}
	return references, nil
}

func unsupportedField() error {
	return abort(http.StatusBadRequest, "Provided field value is not supported")
}

// referencedID is the last path segment, before one trailing slash.
func referencedID(ref string) string {
	ref = strings.TrimSuffix(ref, "/")
	return ref[strings.LastIndexByte(ref, '/')+1:]
}

var showContainer = action{
	operation: "Container retrieval", allowed: allowContainer("container:get"),
	serve: func(c *call) error { return c.json(http.StatusOK, c.containerView(c.container)) },
}

var deleteContainer = action{
	offers:    anyMedia,
	operation: "Container deletion", allowed: allowContainer("container:delete"),
	serve: func(c *call) error {
		if err := c.service.DeleteContainer(c.caller.ProjectID, c.container.ID); err != nil {
			return err
		}
		return c.noContent()
	},
}

func (c *call) readContainerSecret() (domain.SecretReference, string, error) {
	body, err := c.readBody("ContainerSecret", containerSecretSchema)
	if err != nil {
		return domain.SecretReference{}, "", err
	}
	ref := textValue(body, "secret_ref")
	separator := strings.LastIndexByte(ref, '/')
	if separator < 0 {
		return domain.SecretReference{}, "", unexpected()
	}
	return domain.SecretReference{Name: optionalText(body, "name"), SecretID: ref[separator+1:]}, ref, nil
}

var addContainerSecret = action{
	operation: "Container Secret creation", allowed: allowContainer("container_secret:post"), contentTypes: jsonOnly,
	serve: func(c *call) error {
		if c.container.Type != domain.ContainerGeneric {
			return abort(http.StatusBadRequest, "Only 'generic' containers can be modified.")
		}
		reference, _, err := c.readContainerSecret()
		if err != nil {
			return err
		}
		err = c.service.AddContainerSecret(c.caller.ProjectID, c.container.ID, reference)
		if errors.Is(err, app.ErrSecretNotFound) {
			return abort(http.StatusNotFound, "Secret provided doesn't exist.")
		}
		if err != nil {
			return err
		}
		ref := c.ref("containers", c.container.ID)
		c.w.Header().Set("Location", ref)
		return c.json(http.StatusCreated, map[string]any{"container_ref": ref})
	},
}

var removeContainerSecret = action{
	offers:    anyMedia,
	operation: "Container Secret deletion", allowed: allowContainer("container_secret:delete"),
	serve: func(c *call) error {
		reference, ref, err := c.readContainerSecret()
		if err != nil {
			return err
		}
		err = c.service.RemoveContainerSecret(c.caller.ProjectID, c.container.ID, reference)
		if errors.Is(err, app.ErrSecretNotFound) {
			return abort(http.StatusNotFound,
				fmt.Sprintf("Secret '%s' with reference '%s' doesn't exist.", textOrNone(reference.Name), ref))
		}
		if err != nil {
			return err
		}
		return c.noContent()
	},
}
