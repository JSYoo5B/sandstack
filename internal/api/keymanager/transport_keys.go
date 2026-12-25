package keymanager

import (
	"errors"
	"net/http"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/keymanager"
	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/validators.py#L826-L859
var transportKeySchema = object(
	field{"plugin_name", text(0)},
	field{"transport_key", text(0)},
)

// htmlOnly is what Barbican declares, by omission, for a single transport key.
// The answer is JSON all the same.
var htmlOnly = []string{"text/html"}

var listTransportKeys = action{
	operation: "Transport Key(s) retrieval", allowed: allow("transport_keys:get"),
	serve: func(c *call) error {
		var plugin *string
		if names, given := webob.Query(c.r.URL.RawQuery)["plugin_name"]; given {
			// Barbican unquotes the decoded name once more.
			name := pythontext.UnquotePlus(names[0])
			plugin = &name
		}
		return writePage(c, "transport_keys", "transport_keys", c.service.TransportKeys(plugin),
			func(key domain.TransportKey) string { return c.ref("transport_keys", key.ID) })
	},
}

var createTransportKey = action{
	operation: "Transport Key Creation", allowed: allow("transport_keys:post"), contentTypes: jsonOnly,
	serve: func(c *call) error {
		const name = "Transport Key"
		body, err := c.readBody(name, transportKeySchema)
		if err != nil {
			return err
		}
		for _, member := range []string{"plugin_name", "transport_key"} {
			if textValue(body, member) == "" {
				return invalidProperty(name, member+" must be provided", member)
			}
		}
		created := c.service.CreateTransportKey(textValue(body, "plugin_name"), textValue(body, "transport_key"))
		ref := c.ref("transport_keys", created.ID)
		c.w.Header().Set("Location", ref)
		return c.json(http.StatusCreated, map[string]string{"transport_key_ref": ref})
	},
}

func checkTransportKeyID(c *call) error {
	if !isUUID4(c.param("transportKeyID")) {
		return abort(http.StatusNotFound, "Not Found. Provided transport key id is invalid.")
	}
	return nil
}

// showTransportKey answers with the database row. Barbican does not handle
// the exception for an unknown key, which ends in a 500.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/transportkeys.py#L54-L65
var showTransportKey = action{
	operation: "Transport Key retrieval", offers: htmlOnly, allowed: allow("transport_key:get"),
	serve: func(c *call) error {
		key, err := c.service.TransportKey(c.param("transportKeyID"))
		if err != nil {
			return unexpected()
		}
		created := rowTime(key.CreatedAt)
		return c.json(http.StatusOK, map[string]any{
			"id": key.ID, "plugin_name": key.PluginName, "transport_key": key.Key,
			"status": domain.StatusActive, "created_at": created, "updated_at": created,
			"deleted": false, "deleted_at": nil,
		})
	},
}

var deleteTransportKey = action{
	operation: "Transport Key deletion", offers: htmlOnly, allowed: allow("transport_key:delete"),
	serve: func(c *call) error {
		if err := c.service.DeleteTransportKey(c.param("transportKeyID")); err != nil {
			return err
		}
		return c.noContent()
	},
}

// rowTime prints a time as Python's str() does.
func rowTime(value time.Time) string {
	if value.Nanosecond()/int(time.Microsecond) == 0 {
		return value.UTC().Format("2006-01-02 15:04:05")
	}
	return value.UTC().Format("2006-01-02 15:04:05.000000")
}

// checkStoreKey checks the transport key that a new payload names, if any.
func (c *call) checkStoreKey(id *string) error {
	if id == nil {
		return nil
	}
	err := c.service.CheckTransportKey(*id)
	if errors.Is(err, app.ErrTransportKeyNotFound) {
		return errUnknownStoreKey
	}
	return err
}

var errUnknownStoreKey = raise(http.StatusBadRequest, "Provided transport key was not found.")

// checkSessionKey checks the parameters that ask for a wrapped payload. The
// default secret store ignores them once they are complete.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/secrets.py#L154-L197
func (c *call) checkSessionKey() error {
	query := webob.Query(c.r.URL.RawQuery)
	if query.Get("trans_wrapped_session_key") == "" {
		return nil
	}
	if !query.Has("transport_key_id") {
		return abort(http.StatusBadRequest, "Transport key wrapped session key has been provided to wrap secrets "+
			"for retrieval, but the transport key id has not been provided.")
	}
	if _, err := c.service.TransportKey(query.Get("transport_key_id")); err != nil {
		return unexpected()
	}
	return nil
}
