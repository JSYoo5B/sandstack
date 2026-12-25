package keymanager

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const metaTimeFormat = "2006-01-02T15:04:05.000000"

var orderSchema = schema{
	types: []string{"object"}, concealed: true, required: []string{"meta", "type"}, draft3: true,
	fields: []field{
		{"meta", schema{types: []string{"object"}, concealed: true}},
		{"type", choice(domain.OrderKey, domain.OrderAsymmetric)},
	},
}

func findOrder(c *call) error {
	order, err := c.service.Order(c.caller.ProjectID, c.param("orderID"))
	c.order = order
	return err
}

func (c *call) orderView(order domain.Order) map[string]any {
	view := map[string]any{
		"created":   isoformat(order.CreatedAt),
		"updated":   isoformat(order.UpdatedAt),
		"status":    order.Status,
		"type":      order.Type,
		"meta":      order.Meta,
		"order_ref": c.ref("orders", order.ID),
	}
	if order.SecretID != "" {
		view["secret_ref"] = c.ref("secrets", order.SecretID)
	}
	if order.ContainerID != "" {
		view["container_ref"] = c.ref("containers", order.ContainerID)
	}
	for name, value := range map[string]string{
		"creator_id":         order.CreatorID,
		"error_status_code":  order.ErrorStatusCode,
		"error_reason":       order.ErrorReason,
		"sub_status":         order.SubStatus,
		"sub_status_message": order.SubStatusMessage,
	} {
		if value != "" {
			view[name] = value
		}
	}
	return view
}

var listOrders = action{
	operation: "Order(s) retrieval", allowed: allow("orders:get"),
	serve: func(c *call) error {
		orders := c.service.Orders(c.caller.ProjectID)
		if text := webob.Query(c.r.URL.RawQuery).Get("meta"); text != "" {
			orders = slices.DeleteFunc(orders, func(order domain.Order) bool {
				meta, err := json.Marshal(order.Meta)
				return err != nil || !strings.Contains(string(meta), text)
			})
		}
		return writePage(c, "orders", "orders", orders, c.orderView)
	},
}

var createOrder = action{
	operation: "Order creation", allowed: allow("orders:post"), contentTypes: jsonOnly,
	serve: func(c *call) error {
		body, err := c.readBody("Order", orderSchema)
		if err != nil {
			return err
		}
		order, err := c.parseOrder(textValue(body, "type"), body["meta"].(map[string]any))
		if err != nil {
			return err
		}
		if err := c.service.CheckQuota(c.caller.ProjectID, domain.QuotaOrders); err != nil {
			return err
		}
		ref := c.ref("orders", c.service.CreateOrder(order).ID)
		c.w.Header().Set("Location", ref)
		return c.json(http.StatusAccepted, map[string]any{"order_ref": ref})
	},
}

// parseOrder validates the metadata as a secret within an order, then the key
// that it describes.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/validators.py#L441-L590
func (c *call) parseOrder(kind string, meta map[string]any) (domain.Order, error) {
	const secretName = "Secret' within 'Order"
	order := domain.Order{ProjectID: c.caller.ProjectID, CreatorID: c.caller.UserID, Type: kind, Meta: meta}
	if err := secretSchema.check(secretName, meta); err != nil {
		return order, err
	}
	secret, err := c.parseSecret(meta, secretName, true)
	if err != nil {
		return order, err
	}
	described := kind
	if kind == domain.OrderAsymmetric {
		described = "asymmetric key"
	}
	invalid := func(reason string) error { return invalidProperty("Order", reason, "meta") }
	switch {
	case secret.HasPayload():
		return order, invalid("'payload' not allowed for " + kind + " type order")
	case secret.Algorithm == nil || *secret.Algorithm == "":
		return order, invalid("'algorithm' is required field for " + described + " type order")
	case secret.BitLength == nil:
		return order, invalid("'bit_length' is required field for " + described + " type order")
	case !validBitLength(*secret.Algorithm, *secret.BitLength):
		return order, unsupportedField()
	}

	meta["name"], meta["expiration"] = secret.Name, nil
	if secret.Expiration != nil {
		meta["expiration"] = secret.Expiration.UTC().Format(metaTimeFormat)
	}
	order.Spec = domain.KeySpec{
		Name: secret.Name, Algorithm: *secret.Algorithm, BitLength: *secret.BitLength, Mode: secret.Mode,
		Expiration: secret.Expiration, ContentType: normalizeContentType(textValue(meta, "payload_content_type")),
	}
	if creator, named := meta["creator_id"]; named {
		order.Spec.CreatorID, order.Spec.UnusableCreator = orderedCreator(creator)
	}
	switch passphrase := meta["passphrase"].(type) {
	case string:
		order.Spec.Passphrase = domain.Payload(passphrase)
	default:
		order.Spec.UnusablePassphrase = !isEmptyValue(passphrase)
	}
	return order, nil
}

// orderedCreator lets the metadata name the owner of what the order creates, as
// Barbican does. A database column of 255 characters stores the value as text.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/tasks/resources.py#L262-L266
func orderedCreator(value any) (creator *string, unusable bool) {
	var text string
	switch value := value.(type) {
	case nil:
	case string:
		text = value
	case json.Number:
		text = value.String()
	case bool:
		text = "0"
		if value {
			text = "1"
		}
	default:
		return nil, true
	}
	return &text, utf8.RuneCountInString(text) > 255
}

// isEmptyValue reports whether Python treats a JSON value other than text as false.
func isEmptyValue(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case bool:
		return !value
	case json.Number:
		number, err := value.Float64()
		return err == nil && number == 0
	case []any:
		return len(value) == 0
	case map[string]any:
		return len(value) == 0
	}
	return false
}

func validBitLength(algorithm string, bits int) bool {
	switch strings.ToLower(algorithm) {
	case "ec":
		return slices.Contains([]int{256, 384, 521}, bits)
	case "mldsa":
		return slices.Contains([]int{44, 65, 87}, bits)
	case "mlkem":
		return slices.Contains([]int{768, 1024}, bits)
	}
	return bits%8 == 0
}

var updateOrders = action{
	operation: "Order update", allowed: allow("orders:put"),
	serve: func(*call) error { return abort(http.StatusMethodNotAllowed, "Order update is not supported.") },
}

var showOrder = action{
	operation: "Order retrieval", allowed: allowOrder("order:get"),
	serve: func(c *call) error { return c.json(http.StatusOK, c.orderView(c.order)) },
}

var deleteOrder = action{
	offers:    anyMedia,
	operation: "Order deletion", allowed: allowOrder("order:delete"),
	serve: func(c *call) error {
		if err := c.service.DeleteOrder(c.caller.ProjectID, c.order.ID); err != nil {
			return err
		}
		return c.noContent()
	},
}
