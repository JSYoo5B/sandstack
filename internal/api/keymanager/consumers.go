package keymanager

import (
	"net/http"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

var (
	containerConsumerSchema = schema{
		types: []string{"object"}, concealed: true, required: []string{"name", "URL"},
		fields: []field{{"URL", requiredText(255)}, {"name", requiredText(36)}},
	}
	secretConsumerSchema = schema{
		types: []string{"object"}, concealed: true, required: []string{"service", "resource_type", "resource_id"},
		fields: []field{
			{"service", requiredText(255)}, {"resource_type", requiredText(255)}, {"resource_id", requiredText(0)},
		},
	}
)

func requiredText(maxLength int) schema {
	return schema{types: []string{"string"}, minLength: 1, maxLength: maxLength}
}

// findConsumer checks only the ID's form. Barbican looks the consumer up
// after the policy check.
func findConsumer(c *call, lookup func(*call) error) error {
	if err := lookup(c); err != nil {
		return err
	}
	if !isUUID4(c.param("consumerID")) {
		return abort(http.StatusNotFound, "Not Found. Provided consumer id is invalid.")
	}
	return nil
}

func findSecretConsumer(c *call) error { return findConsumer(c, findSecret) }

func findContainerConsumer(c *call) error { return findConsumer(c, findContainer) }

func consumerNotFound() error { return abort(http.StatusNotFound, "Consumer not found.") }

func containerConsumerView(consumer domain.ContainerConsumer) map[string]any {
	return map[string]any{
		"created": isoformat(consumer.CreatedAt), "updated": isoformat(consumer.UpdatedAt),
		"status": domain.StatusActive, "name": consumer.Name, "URL": consumer.URL,
	}
}

func secretConsumerView(consumer domain.SecretConsumer) map[string]any {
	return map[string]any{
		"created": isoformat(consumer.CreatedAt), "updated": isoformat(consumer.UpdatedAt),
		"status": domain.StatusActive, "service": consumer.Service,
		"resource_type": consumer.ResourceType, "resource_id": consumer.ResourceID,
	}
}

func (c *call) readContainerConsumer() (domain.ContainerConsumer, error) {
	body, err := c.readBody("Consumer", containerConsumerSchema)
	return domain.ContainerConsumer{
		ProjectID: c.caller.ProjectID, Name: textValue(body, "name"), URL: textValue(body, "URL"),
	}, err
}

func (c *call) readSecretConsumer() (domain.SecretConsumer, error) {
	body, err := c.readBody("Secret Consumer", secretConsumerSchema)
	return domain.SecretConsumer{
		ProjectID: c.caller.ProjectID, Service: textValue(body, "service"),
		ResourceType: textValue(body, "resource_type"), ResourceID: textValue(body, "resource_id"),
	}, err
}

var listContainerConsumers = action{
	operation: "ContainerConsumers(s) retrieval", allowed: allowContainer("container_consumers:get"),
	serve: func(c *call) error {
		return writePage(c, "consumers", "containers/"+c.container.ID+"/consumers",
			c.container.Consumers, containerConsumerView)
	},
}

var createContainerConsumer = action{
	operation: "ContainerConsumer creation", allowed: allowContainer("container_consumers:post"),
	contentTypes: jsonOnly,
	serve: func(c *call) error {
		consumer, err := c.readContainerConsumer()
		if err != nil {
			return err
		}
		if err := c.service.CheckContainerConsumerQuota(c.caller.ProjectID); err != nil {
			return err
		}
		container, err := c.service.AddContainerConsumer(c.container.ID, consumer)
		if err != nil {
			return err
		}
		c.w.Header().Set("Location", c.ref("consumers", c.container.ID, "consumers"))
		return c.json(http.StatusOK, c.containerView(container))
	},
}

var deleteContainerConsumer = action{
	operation: "ContainerConsumer deletion", allowed: allowContainer("container_consumers:delete"),
	contentTypes: jsonOnly,
	serve: func(c *call) error {
		consumer, err := c.readContainerConsumer()
		if err != nil {
			return err
		}
		container, err := c.service.RemoveContainerConsumer(c.container.ID, consumer)
		if err != nil {
			return err
		}
		return c.json(http.StatusOK, c.containerView(container))
	},
}

var showContainerConsumer = action{
	operation: "ContainerConsumer retrieval", allowed: allowContainer("consumer:get"),
	serve: func(c *call) error {
		for _, consumer := range c.container.Consumers {
			if consumer.ID == c.param("consumerID") {
				return c.json(http.StatusOK, containerConsumerView(consumer))
			}
		}
		return consumerNotFound()
	},
}

var listSecretConsumers = action{
	operation: "SecretConsumers(s) retrieval", allowed: allowSecret("secret_consumers:get"),
	serve: func(c *call) error {
		return writePage(c, "consumers", "secrets/"+c.secret.ID+"/consumers", c.secret.Consumers, secretConsumerView)
	},
}

var createSecretConsumer = action{
	operation: "SecretConsumer creation", allowed: allowSecret("secret_consumers:post"), contentTypes: jsonOnly,
	serve: func(c *call) error {
		consumer, err := c.readSecretConsumer()
		if err != nil {
			return err
		}
		if err := c.service.CheckSecretConsumerQuota(c.caller.ProjectID); err != nil {
			return err
		}
		secret, err := c.service.AddSecretConsumer(c.secret.ID, consumer)
		if err != nil {
			return err
		}
		c.w.Header().Set("Location", c.ref("consumers", c.secret.ID, "consumers"))
		return c.json(http.StatusOK, c.secretView(secret))
	},
}

var deleteSecretConsumer = action{
	operation: "SecretConsumer deletion", allowed: allowSecret("secret_consumers:delete"), contentTypes: jsonOnly,
	serve: func(c *call) error {
		consumer, err := c.readSecretConsumer()
		if err != nil {
			return err
		}
		secret, err := c.service.RemoveSecretConsumer(c.secret.ID, consumer)
		if err != nil {
			return err
		}
		return c.json(http.StatusOK, c.secretView(secret))
	},
}

var showSecretConsumer = action{
	operation: "SecretConsumer retrieval", allowed: allowSecret("consumer:get"),
	serve: func(c *call) error {
		for _, consumer := range c.secret.Consumers {
			if consumer.ID == c.param("consumerID") {
				return c.json(http.StatusOK, secretConsumerView(consumer))
			}
		}
		return consumerNotFound()
	},
}
