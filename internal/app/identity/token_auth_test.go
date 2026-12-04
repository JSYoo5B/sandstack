package identity_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func deriveToken(t *testing.T, service *app.Service, proof domain.Token) domain.Token {
	t.Helper()
	token, err := service.AuthenticateToken(domain.TokenAuth{
		ID: proof.ID, Scope: projectScope(domain.Selector{ID: tokenFixture(proof).Project.ID}),
	})
	require.NoError(t, err)
	return token
}

func TestTokenAuthenticationPreservesProofExpiryAndRootAuditChain(t *testing.T) {
	f := newCredentialFixture(t, nil)
	*f.now = f.now.Add(time.Minute)

	child := deriveToken(t, f.service, f.password)
	*f.now = f.now.Add(time.Minute)
	grandchild := deriveToken(t, f.service, child)
	read, err := getToken(f.service, f.password.ID, grandchild.ID, false)

	require.NoError(t, err)
	assert.Equal(t, tokenFixture(f.password), tokenFixture(child))
	assert.Equal(t, tokenFixture(f.password), tokenFixture(grandchild))
	assert.Equal(t, f.password.ExpiresAt, child.ExpiresAt)
	assert.Equal(t, f.password.ExpiresAt, grandchild.ExpiresAt)
	assert.Equal(t, f.password.IssuedAt.Add(time.Minute), child.IssuedAt)
	assert.Equal(t, f.password.IssuedAt.Add(2*time.Minute), grandchild.IssuedAt)
	assert.Empty(t, f.password.AuditChainID)
	assert.Equal(t, f.password.AuditID, child.AuditChainID)
	assert.Equal(t, f.password.AuditID, grandchild.AuditChainID)
	assert.NotEqual(t, f.password.AuditID, child.AuditID)
	assert.NotEqual(t, child.AuditID, grandchild.AuditID)
	assert.Nil(t, child.ApplicationCredential)
	assert.Nil(t, grandchild.ApplicationCredential)
	assert.Equal(t, grandchild, read)
	assert.NoError(t, f.service.Validate(child.ID))
	assert.NoError(t, f.service.Validate(grandchild.ID))
}

func TestTokenAuthenticationValidatesScopeBeforeProofAndProjectGrantAfterProof(t *testing.T) {
	service, primary, credentials, second := newMultiFixtureService(t)
	proof, err := service.Authenticate(credentials)
	require.NoError(t, err)
	for _, test := range []struct {
		name    string
		proofID string
		scope   domain.Selector
		want    error
	}{
		{
			name: "unknown scope and valid proof", proofID: proof.ID,
			scope: domain.Selector{ID: "missing-project"}, want: app.ErrNoProjectAccess,
		},
		{
			name: "unknown scope and unknown proof", proofID: "missing-token",
			scope: domain.Selector{ID: "missing-project"}, want: app.ErrNoProjectAccess,
		},
		{
			name:  "unknown scope and empty proof",
			scope: domain.Selector{ID: "missing-project"}, want: app.ErrNoProjectAccess,
		},
		{
			name: "foreign scope and unknown proof", proofID: "missing-token",
			scope: domain.Selector{ID: second.Project.ID}, want: app.ErrSubjectTokenNotFound,
		},
		{
			name:  "foreign scope and empty proof",
			scope: domain.Selector{ID: second.Project.ID}, want: app.ErrEmptySubjectToken,
		},
		{
			name: "foreign scope and valid proof", proofID: proof.ID,
			scope: domain.Selector{ID: second.Project.ID}, want: app.ErrNoProjectAccess,
		},
		{
			name: "own scope and unknown proof", proofID: "missing-token",
			scope: domain.Selector{ID: primary.Project.ID}, want: app.ErrSubjectTokenNotFound,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			token, authErr := service.AuthenticateToken(domain.TokenAuth{ID: test.proofID, Scope: projectScope(test.scope)})

			assert.ErrorIs(t, authErr, test.want)
			assert.Zero(t, token)
		})
	}
	for _, scope := range []domain.Selector{
		{ID: primary.Project.ID},
		{Name: primary.Project.Name, DomainID: primary.Project.Domain.ID},
		{Name: primary.Project.Name, DomainName: primary.Project.Domain.Name},
	} {
		token, authErr := service.AuthenticateToken(domain.TokenAuth{ID: proof.ID, Scope: projectScope(scope)})

		require.NoError(t, authErr)
		assert.Equal(t, primary, tokenFixture(token))
		assert.Equal(t, proof.ExpiresAt, token.ExpiresAt)
	}
}

func TestTokenAuthenticationRejectsExpiredAndRevokedProofs(t *testing.T) {
	f := newCredentialFixture(t, nil)
	_, credentials := testIdentity()
	revoked, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	f.service.InvalidateToken(revoked.ID)
	project := domain.Selector{ID: f.fixture.Project.ID}

	_, revokedErr := f.service.AuthenticateToken(domain.TokenAuth{ID: revoked.ID, Scope: projectScope(project)})
	assert.ErrorIs(t, revokedErr, app.ErrSubjectTokenNotFound)
	*f.now = f.password.ExpiresAt
	_, expiredErr := f.service.AuthenticateToken(domain.TokenAuth{ID: f.password.ID, Scope: projectScope(project)})
	assert.ErrorIs(t, expiredErr, app.ErrSubjectTokenNotFound)
	freshCaller, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	_, graceErr := getToken(f.service, freshCaller.ID, f.password.ID, true)
	assert.NoError(t, graceErr)
	_, stillExpiredErr := f.service.AuthenticateToken(domain.TokenAuth{ID: f.password.ID, Scope: projectScope(project)})
	assert.ErrorIs(t, stillExpiredErr, app.ErrSubjectTokenNotFound)
}

func TestTokenAuthenticationRejectsRestrictedAndUnrestrictedApplicationCredentialProofs(t *testing.T) {
	for _, unrestricted := range []bool{false, true} {
		name := "restricted"
		if unrestricted {
			name = "unrestricted"
		}
		t.Run(name, func(t *testing.T) {
			f := newCredentialFixture(t, sequentialBytes(96))
			credential, secret, err := f.service.CreateApplicationCredential(f.password.ID, f.fixture.User.ID,
				domain.ApplicationCredentialRequest{Name: "delegated", Unrestricted: &unrestricted})
			require.NoError(t, err)
			proof, err := f.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
				ID: credential.ID, Secret: secret,
			})
			require.NoError(t, err)

			token, delegatedErr := f.service.AuthenticateToken(domain.TokenAuth{
				ID: proof.ID, Scope: projectScope(domain.Selector{ID: f.fixture.Project.ID}),
			})
			_, unknownScopeErr := f.service.AuthenticateToken(domain.TokenAuth{
				ID: proof.ID, Scope: projectScope(domain.Selector{ID: "missing-project"}),
			})

			assert.ErrorIs(t, delegatedErr, app.ErrDelegatedToken)
			assert.Zero(t, token)
			assert.ErrorIs(t, unknownScopeErr, app.ErrNoProjectAccess)
			assert.NoError(t, f.service.Validate(proof.ID))
		})
	}
}

func TestRepeatedTokenGeneratorStillProducesDistinctAuditIDsAcrossReset(t *testing.T) {
	f := newCredentialFixture(t, nil)
	seen := map[string]bool{f.password.AuditID: true}
	for range 32 {
		child := deriveToken(t, f.service, f.password)
		assert.NotContains(t, seen, child.AuditID)
		seen[child.AuditID] = true
	}
	f.service.Reset()
	_, credentials := testIdentity()

	fresh, err := f.service.Authenticate(credentials)

	require.NoError(t, err)
	assert.NotContains(t, seen, fresh.AuditID)
	assert.Empty(t, fresh.AuditChainID)
}

func TestRevokingRootTokenCascadesToDerivedTokensOnly(t *testing.T) {
	service, _, credentials, second := newMultiFixtureService(t)
	root, err := service.Authenticate(credentials)
	require.NoError(t, err)
	caller, err := service.Authenticate(credentials)
	require.NoError(t, err)
	foreign, err := service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: second.User.ID}, Scope: projectScope(domain.Selector{ID: second.Project.ID}),
		Password: secondPassword,
	})
	require.NoError(t, err)
	child := deriveToken(t, service, root)
	grandchild := deriveToken(t, service, child)
	sibling := deriveToken(t, service, root)

	require.NoError(t, revokeToken(service, caller.ID, root.ID, false, true))

	for _, revoked := range []domain.Token{root, child, grandchild, sibling} {
		assert.ErrorIs(t, service.Validate(revoked.ID), app.ErrInvalidToken)
		_, lookupErr := getToken(service, caller.ID, revoked.ID, true)
		assert.ErrorIs(t, lookupErr, app.ErrSubjectTokenNotFound)
	}
	assert.NoError(t, service.Validate(caller.ID))
	assert.NoError(t, service.Validate(foreign.ID))
}

func TestNonCascadingRootRevocationAllowsSurvivingChildToMintWithoutRoot(t *testing.T) {
	f := newCredentialFixture(t, nil)
	_, credentials := testIdentity()
	caller, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	child := deriveToken(t, f.service, f.password)
	grandchild := deriveToken(t, f.service, child)

	require.NoError(t, revokeToken(f.service, caller.ID, f.password.ID, false, false))

	assert.ErrorIs(t, f.service.Validate(f.password.ID), app.ErrInvalidToken)
	assert.NoError(t, f.service.Validate(child.ID))
	assert.NoError(t, f.service.Validate(grandchild.ID))
	newDescendant := deriveToken(t, f.service, child)
	assert.Equal(t, f.password.AuditID, newDescendant.AuditChainID)
	assert.Equal(t, f.password.ExpiresAt, newDescendant.ExpiresAt)
}

func TestChildRevocationKeepsGrandchildrenWhoseAuditChainPointsAtRoot(t *testing.T) {
	f := newCredentialFixture(t, nil)
	child := deriveToken(t, f.service, f.password)
	grandchild := deriveToken(t, f.service, child)
	sibling := deriveToken(t, f.service, f.password)

	require.NoError(t, revokeToken(f.service, f.password.ID, child.ID, false, true))

	assert.ErrorIs(t, f.service.Validate(child.ID), app.ErrInvalidToken)
	assert.NoError(t, f.service.Validate(f.password.ID))
	assert.NoError(t, f.service.Validate(grandchild.ID))
	assert.NoError(t, f.service.Validate(sibling.ID))
	newDescendant := deriveToken(t, f.service, grandchild)
	assert.Equal(t, f.password.AuditID, newDescendant.AuditChainID)
}

func TestConcurrentTokenAuthenticationCannotOutliveRootCascadeRevocation(t *testing.T) {
	f := newCredentialFixture(t, nil)
	_, credentials := testIdentity()
	caller, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	const attempts = 16
	var tokens [attempts]domain.Token
	var results [attempts]error
	var revokeErr error
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := range attempts {
		workers.Go(func() {
			<-start
			tokens[i], results[i] = f.service.AuthenticateToken(domain.TokenAuth{
				ID: f.password.ID, Scope: projectScope(domain.Selector{ID: f.fixture.Project.ID}),
			})
		})
	}
	workers.Go(func() {
		<-start
		revokeErr = revokeToken(f.service, caller.ID, f.password.ID, false, true)
	})

	close(start)
	workers.Wait()

	require.NoError(t, revokeErr)
	for i, token := range tokens {
		if results[i] != nil {
			assert.ErrorIs(t, results[i], app.ErrSubjectTokenNotFound)
			continue
		}
		assert.ErrorIs(t, f.service.Validate(token.ID), app.ErrInvalidToken)
	}
	assert.ErrorIs(t, f.service.Validate(f.password.ID), app.ErrInvalidToken)
	assert.NoError(t, f.service.Validate(caller.ID))
}
