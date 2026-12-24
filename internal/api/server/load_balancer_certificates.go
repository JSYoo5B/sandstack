package server

import (
	appkeymanager "github.com/JSYoo5B/sandstack/internal/app/keymanager"
	apploadbalancer "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

// keyManagerCertificates reads the Key Manager for the Load Balancer service.
type keyManagerCertificates struct {
	service *appkeymanager.Service
	policy  *appkeymanager.Policy
}

// certificates returns nil while the Key Manager is disabled.
func (k keyManager) certificates() (apploadbalancer.Certificates, error) {
	if !k.enabled {
		return nil, nil
	}
	enforcer, err := appkeymanager.NewPolicy()
	if err != nil {
		return nil, err
	}
	return keyManagerCertificates{service: k.service, policy: enforcer}, nil
}

func (k keyManagerCertificates) Secret(caller apploadbalancer.Credentials, id string) ([]byte, bool) {
	secret, err := k.service.Secret(id)
	if err != nil || !k.policy.AllowsSecret("secret_acls:put_patch", keyManagerCaller(caller), secret) {
		return nil, false
	}
	return secret.Payload, true
}

func (k keyManagerCertificates) CertificateContainer(
	caller apploadbalancer.Credentials, id string,
) (apploadbalancer.CertificateContainer, bool) {
	container, err := k.service.Container(id)
	if err != nil || container.Type != keymanager.ContainerCertificate ||
		!k.policy.AllowsContainer("container_acls:put_patch", keyManagerCaller(caller), container) {
		return apploadbalancer.CertificateContainer{}, false
	}
	found := apploadbalancer.CertificateContainer{}
	for _, reference := range container.Secrets {
		if reference.Name == nil {
			continue
		}
		switch *reference.Name {
		case "certificate":
			found.Certificate = reference.SecretID
		case "private_key":
			found.PrivateKey = reference.SecretID
		case "private_key_passphrase":
			found.Passphrase = reference.SecretID
		case "intermediates":
			found.Intermediates = reference.SecretID
		}
	}
	return found, true
}

func keyManagerCaller(caller apploadbalancer.Credentials) policy.Credentials {
	return policy.Credentials{
		UserID: caller.UserID, UserDomainID: caller.UserDomainID,
		ProjectID: caller.ProjectID, ProjectDomainID: caller.ProjectDomainID, Roles: caller.Roles,
	}
}
