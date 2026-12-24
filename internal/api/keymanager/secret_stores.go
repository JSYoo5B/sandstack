package keymanager

import "net/http"

// Barbican's default configuration has a single secret store and answers every
// request about stores with this error.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/secretstores.py
func refuseSecretStores(*call) error {
	return abort(http.StatusNotFound, "Not Found. Multiple backends support is not enabled in service configuration.")
}

var listSecretStores = action{
	operation: "List available secret stores", allowed: allow("secretstores:get"), serve: refuseSecretStores,
}

var showDefaultSecretStore = action{
	operation: "Retrieve global default secret store",
	allowed:   allow("secretstores:get_global_default"), serve: refuseSecretStores,
}

var showPreferredSecretStore = action{
	operation: "Retrieve project preferred store",
	allowed:   allow("secretstores:get_preferred"), serve: refuseSecretStores,
}

// findMigratedSecret hides the migration of a secret below microversion 1.3.
func findMigratedSecret(c *call) error {
	if err := findSecret(c); err != nil {
		return err
	}
	if c.version < 3 {
		return abort(http.StatusNotFound, "")
	}
	return nil
}

var migrateSecret = action{
	operation: "Secret store migration", offers: anyMedia, allowed: allow("secret:migrate_secretstore"),
	serve: func(*call) error {
		return raise(http.StatusBadRequest, "Multiple secret store backends are not enabled.")
	},
}
