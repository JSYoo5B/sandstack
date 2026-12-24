package keymanager

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

// storePlugin is the one secret store of Barbican's default configuration. It
// has no transport key of its own.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/store_crypto.py
const storePlugin = "barbican.plugin.store_crypto.StoreCryptoAdapterPlugin"

func (s *Service) CreateTransportKey(pluginName, key string) domain.TransportKey {
	s.mu.Lock()
	defer s.mu.Unlock()

	created := domain.TransportKey{
		ID: s.newID(), PluginName: pluginName, Key: key, CreatedAt: s.timestamp(),
	}
	s.transportKeys = append(s.transportKeys, &created)
	return created
}

// TransportKeys lists the keys of every plugin in creation order, or those of
// the named one.
func (s *Service) TransportKeys(pluginName *string) []domain.TransportKey {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.DeleteFunc(cloneAll(s.transportKeys), func(key domain.TransportKey) bool {
		return pluginName != nil && key.PluginName != *pluginName
	})
}

func (s *Service) TransportKey(id string) (domain.TransportKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, key := range s.transportKeys {
		if key.ID == id {
			return key.Clone(), nil
		}
	}
	return domain.TransportKey{}, ErrTransportKeyNotFound
}

func (s *Service) DeleteTransportKey(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	kept := slices.DeleteFunc(slices.Clone(s.transportKeys), func(key *domain.TransportKey) bool { return key.ID == id })
	if len(kept) == len(s.transportKeys) {
		return ErrTransportKeyNotFound
	}
	s.transportKeys = kept
	return nil
}

// CheckTransportKey reports whether a payload that names the key can be
// stored, which only the plugin of the key may do.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/resources.py#L59-L126
func (s *Service) CheckTransportKey(id string) error {
	key, err := s.TransportKey(id)
	if err != nil {
		return err
	}
	if key.PluginName != storePlugin {
		return ErrStorePluginNotFound
	}
	return nil
}
