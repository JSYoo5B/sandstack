package identity

import (
	"errors"
	"slices"
	"strconv"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/ec2sign"
	"github.com/JSYoo5B/sandstack/internal/platform/httpdate"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/isotime"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const ec2UnauthorizedMessage = "The request you have made requires authentication."

// AuthenticateEC2 is the direct signed exchange, not an ordinary token-endpoint
// proof. Its policy check precedes reading the body, and it bypasses MFA rules.
func (s *Service) AuthenticateEC2(caller string, read func() (ec2sign.Object, error)) (domain.Token, error) {
	return s.authenticateSignedExchange(caller, read, "identity:ec2tokens_validate", verifyEC2Signature, s.checkEC2Timestamp)
}

func verifyEC2Signature(secret any, credentials ec2sign.Object) (bool, error) {
	text, ok := secret.(string)
	if !ok {
		return false, &ec2sign.UnexpectedError{Message: "EC2 secret is not a string"}
	}
	return ec2sign.Verify(text, credentials)
}

func (s *Service) authenticateSignedExchange(
	caller string,
	read func() (ec2sign.Object, error),
	action string,
	verify func(any, ec2sign.Object) (bool, error),
	checkTimestamp func(ec2sign.Object) error,
) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.session(caller)
	if err != nil {
		return domain.Token{}, err
	}
	if err := s.enforce(current, PolicyRequest{Action: action}); err != nil {
		return domain.Token{}, err
	}
	credentials, err := read()
	if err != nil {
		return domain.Token{}, err
	}
	accessValue, supplied := ec2Field(credentials, "access")
	if !supplied {
		return domain.Token{}, ec2Unauthorized()
	}
	access, ok := accessValue.(string)
	if !ok {
		return domain.Token{}, ErrUnexpected
	}
	if s.credentialRecords == nil {
		return domain.Token{}, ErrEC2CredentialsUnavailable
	}
	record, found := s.credentialRecords.Get(domain.EC2CredentialID(access))
	if !found || record.Type != domain.EC2CredentialType {
		return domain.Token{}, ErrEC2AccessKeyNotFound
	}
	decoded, err := decodeBlob(record.Blob)
	if err != nil {
		return domain.Token{}, ValidationError{Message: err.Error()}
	}
	blob, ok := decoded.(blobObject)
	if !ok {
		return domain.Token{}, ErrUnexpected
	}
	secretValue, _ := blob.get("secret")
	valid, err := verify(secretValue, credentials)
	if err != nil {
		var invalid *ec2sign.TypeError
		if errors.As(err, &invalid) {
			return domain.Token{}, ValidationError{Message: invalid.Message}
		}
		return domain.Token{}, ErrUnexpected
	}
	if !valid {
		return domain.Token{}, ec2Unauthorized()
	}
	project, found := s.resources.GetProject(record.ProjectID)
	if !found {
		return domain.Token{}, NotFoundError{Kind: "project", ID: record.ProjectID}
	}
	user, found := s.resources.GetUser(record.UserID)
	if !found {
		return domain.Token{}, NotFoundError{Kind: "user", ID: record.UserID}
	}
	if !user.Enabled || !project.Enabled {
		return domain.Token{}, ec2Unauthorized()
	}
	userDomain, found := s.resources.GetDomain(user.DomainID)
	if !found {
		return domain.Token{}, NotFoundError{Kind: "domain", ID: user.DomainID}
	}
	projectDomain, found := s.resources.GetDomain(project.DomainID)
	if !found {
		return domain.Token{}, NotFoundError{Kind: "domain", ID: project.DomainID}
	}
	if !userDomain.Enabled || !projectDomain.Enabled {
		return domain.Token{}, ec2Unauthorized()
	}
	if err := checkTimestamp(credentials); err != nil {
		return domain.Token{}, err
	}
	request := issuance{
		userID: user.ID, methods: []string{"ec2credential"},
		scope: domain.TokenRecord{ProjectID: project.ID}, preserveProjectScope: true,
	}
	trustID, err := ec2Binding(blob, "trust_id")
	if err != nil {
		return domain.Token{}, err
	}
	appID, err := ec2Binding(blob, "app_cred_id")
	if err != nil {
		return domain.Token{}, err
	}
	oauthID, err := ec2Binding(blob, "access_token_id")
	if err != nil {
		return domain.Token{}, err
	}
	var roleIDs []string
	if trustID != "" {
		trust, err := s.usableTrust(trustID)
		if err != nil {
			return domain.Token{}, err
		}
		if user.ID != trust.TrustorUserID && user.ID != trust.TrusteeUserID {
			return domain.Token{}, ec2Unauthorized()
		}
		request.trust = &trust
		if trust.Impersonation {
			request.userID = trust.TrusteeUserID
		}
		roleIDs = trust.RoleIDs
	} else if appID != "" {
		credential, found := s.credentials.Get(appID)
		if !found {
			return domain.Token{}, ErrApplicationCredentialNotFound
		}
		if user.ID != credential.UserID || project.ID != credential.ProjectID {
			return domain.Token{}, ec2Unauthorized()
		}
		for _, role := range credential.Roles {
			roleIDs = append(roleIDs, role.ID)
		}
	} else if oauthID != "" {
		access, found := s.resources.GetOAuth1AccessToken(oauthID)
		if !found {
			return domain.Token{}, oauth1AccessMissing()
		}
		if user.ID != access.UserID || project.ID != access.ProjectID {
			return domain.Token{}, ec2Unauthorized()
		}
		roleIDs = access.RoleIDs
		request.scope.AccessTokenID = oauthID
	} else {
		roleIDs = s.assignmentGraph().ProjectRoleIDs(user.ID, project.ID)
	}
	if len(roleIDs) == 0 {
		return domain.Token{}, ec2Unauthorized()
	}
	for _, id := range roleIDs {
		if _, found := s.resources.GetRole(id); !found {
			return domain.Token{}, NotFoundError{Kind: "role", ID: id}
		}
	}
	// Trust and application-credential IDs are provider arguments regardless of
	// role-selection priority. OAuth context exists only in its selected branch.
	if appID != "" {
		credential, found := s.credentials.Get(appID)
		if !found {
			return domain.Token{}, ErrApplicationCredentialNotFound
		}
		request.credential = &credential
	}
	token, err := s.issue(request)
	if errors.Is(err, ErrNoProjectAccess) {
		return domain.Token{}, ec2Unauthorized()
	}
	if err != nil {
		return domain.Token{}, err
	}
	return token, nil
}

func ec2Unauthorized() error { return AuthenticationError{Message: ec2UnauthorizedMessage} }

func ec2Field(object ec2sign.Object, name string) (any, bool) {
	for i := len(object) - 1; i >= 0; i-- {
		if object[i].Name == name {
			return object[i].Value, true
		}
	}
	return nil, false
}

func ec2Binding(blob blobObject, name string) (string, error) {
	value, _ := blob.get(name)
	if !ec2ValueTruthy(value) {
		return "", nil
	}
	text, ok := value.(string)
	if !ok {
		return "", ErrUnexpected
	}
	return text, nil
}

func (s *Service) checkEC2Timestamp(credentials ec2sign.Object) error {
	timestamp, err := explicitEC2Timestamp(credentials)
	if err != nil {
		return err
	}
	return s.checkSignedTimestamp(timestamp)
}

func explicitEC2Timestamp(credentials ec2sign.Object) (any, error) {
	paramsValue, present := ec2Field(credentials, "params")
	params := ec2sign.Object{}
	if present {
		var ok bool
		params, ok = paramsValue.(ec2sign.Object)
		if !ok {
			return nil, ErrUnexpected
		}
	}
	timestamp, _ := ec2Field(params, "Timestamp")
	if !ec2ValueTruthy(timestamp) {
		if value, present := ec2Field(credentials, "headers"); present {
			headers, ok := value.(ec2sign.Object)
			if !ok {
				return nil, ErrUnexpected
			}
			timestamp, _ = ec2Field(headers, "X-Amz-Date")
		}
	}
	if !ec2ValueTruthy(timestamp) {
		timestamp, _ = ec2Field(params, "X-Amz-Date")
	}
	return timestamp, nil
}

func (s *Service) checkSignedTimestamp(timestamp any) error {
	if !ec2ValueTruthy(timestamp) {
		return ec2Unauthorized()
	}
	text, ok := timestamp.(string)
	if !ok {
		return ErrUnexpected
	}
	at, err := parseEC2Timestamp(pythontext.TrimSpace(text))
	if err != nil {
		return err
	}
	expires := at.Add(15 * time.Minute)
	if expires.Year() > 9999 {
		return ErrUnexpected
	}
	if s.now().After(expires) {
		return ec2Unauthorized()
	}
	return nil
}

func parseEC2Timestamp(text string) (time.Time, error) {
	parsed, err := isotime.Parse(text)
	if err == nil {
		return parsed, nil
	}
	if errors.Is(err, isotime.ErrUTCOverflow) {
		return time.Time{}, ErrUnexpected
	}
	parsed, err = httpdate.Parse(text)
	if err == nil {
		return parsed, nil
	}
	if errors.Is(err, httpdate.ErrOverflow) {
		return time.Time{}, ErrUnexpected
	}
	decimal, valid := integers.NormalizeDecimalDigits(text)
	if !valid {
		return time.Time{}, ec2Unauthorized()
	}
	seconds, err := strconv.ParseInt(decimal, 10, 64)
	if err != nil {
		return time.Time{}, ec2Unauthorized()
	}
	parsed = time.Unix(seconds, 0).UTC()
	if parsed.Year() < 1 || parsed.Year() > 9999 {
		return time.Time{}, ec2Unauthorized()
	}
	return parsed, nil
}

func ec2ValueTruthy(value any) bool {
	switch object := value.(type) {
	case ec2sign.Object:
		return len(object) != 0
	case blobObject:
		return len(object) != 0
	default:
		return mfaTruthy(value)
	}
}

func (s *Service) AuthorizeCaller(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, valid := s.store.Lookup(token, s.now(), 0)
	if !valid {
		return nil
	}
	current, err := s.resolve(record)
	var dependency SubjectTokenError
	switch {
	case errors.Is(err, ErrSubjectTokenNotFound), errors.As(err, &dependency) && dependency.TokenMissing:
		return nil
	case err != nil:
		return err
	}
	if slices.Contains(current.record.Methods, "ec2credential") {
		return RefusedError{Message: "You are not authorized to perform the requested action."}
	}
	return nil
}
