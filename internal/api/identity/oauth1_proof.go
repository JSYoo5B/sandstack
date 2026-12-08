package identity

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	platformoauth1 "github.com/JSYoo5B/sandstack/internal/platform/oauth1"
)

func (h handler) oauth1Proof(r *http.Request, mode platformoauth1.Mode) appidentity.OAuth1Proof {
	fields, err := platformoauth1.ParseAuthorization(r.Header.Get("Authorization"))
	proof := appidentity.OAuth1Proof{
		ConsumerID: fields["oauth_consumer_key"], TokenID: fields["oauth_token"], Verifier: fields["oauth_verifier"],
	}
	if err != nil {
		proof.ReadError = appidentity.ErrUnexpected
	}
	request := platformoauth1.Request{
		Method: r.Method, URL: h.oauth1ProofURL(r, mode), Authorization: r.Header.Get("Authorization"),
		ContentType: r.Header.Get("Content-Type"), BodyParameters: r.URL.Query(),
	}
	proof.Verify = func(consumerSecret, tokenSecret string, now time.Time) error {
		valid, err := request.Verify(mode, consumerSecret, tokenSecret, now)
		var protocol *platformoauth1.ProtocolError
		if errors.As(err, &protocol) {
			if mode == platformoauth1.ProtectedResource {
				return errors.Join(appidentity.ErrOAuth1MalformedProof,
					appidentity.AuthenticationError{Message: "Could not validate the access token"})
			}
			return appidentity.ValidationError{Message: fmt.Sprintf(
				"Validation failed with errors: %s, detail message is: %s.", protocol.Code, protocol.Description)}
		}
		if err != nil {
			return appidentity.ErrUnexpected
		}
		if !valid {
			message := "Invalid signature"
			if mode == platformoauth1.ProtectedResource {
				message = "Could not validate the access token"
			}
			return appidentity.AuthenticationError{Message: message}
		}
		return nil
	}
	return proof
}

func (h handler) oauth1ProofURL(r *http.Request, mode platformoauth1.Mode) string {
	if mode == platformoauth1.ProtectedResource {
		// The auth plugin uses base_url(path=request.path), excluding the query.
		return h.endpointURL(r, r.URL.Path)
	}
	// Token endpoints replace the request URL's scheme with base_url's scheme.
	// Its original host, path, and query remain part of the signed request.
	base, _ := url.Parse(h.endpointURL(r, identityPath))
	actual := *r.URL
	actual.Scheme, actual.Host = base.Scheme, r.Host
	return actual.String()
}
