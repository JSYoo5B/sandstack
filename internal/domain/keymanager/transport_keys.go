package keymanager

import "time"

// TransportKey is a public key that an administrator registers for a secret
// store plugin. Every project can read it.
type TransportKey struct {
	ID         string
	PluginName string
	Key        string
	CreatedAt  time.Time
}

func (k TransportKey) Clone() TransportKey { return k }
