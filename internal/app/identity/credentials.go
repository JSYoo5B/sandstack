package identity

import (
	"slices"
	"strings"
	"unicode/utf8"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const invalidBlobMessage = "Invalid blob in credential"

var credentialScopeKeys = []string{"trust_id", "app_cred_id", "access_token_id", "access_id"}

func (s *Service) ListCredentials(
	token string, filter domain.CredentialFilter, limit string, inexact ...ListFilter,
) ([]domain.CredentialRecord, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.credentialRecords == nil {
		return nil, ListPage{}, ErrEC2CredentialsUnavailable
	}
	current, err := s.session(token)
	if err != nil {
		return nil, ListPage{}, err
	}
	request := PolicyRequest{Action: "identity:list_credentials"}
	if !current.record.System {
		request.Target = map[string]any{"credential": map[string]any{"user_id": current.userID()}}
	}
	if err := s.enforce(current, request); err != nil {
		return nil, ListPage{}, err
	}
	stored := slices.DeleteFunc(s.credentialRecords.List(), func(record domain.CredentialRecord) bool {
		return !filter.Matches(record) ||
			!matchStoredFilters(inexact, credentialAttributes(record), credentialColumnLengths)
	})
	// The driver cuts the stored rows before the per-credential policy check,
	// unless a filter is left to the controller.
	size, err := parseDriverListLimit(limit, len(filter.UserIDs)+len(filter.Types)+len(inexact) > 0)
	if err != nil {
		return nil, ListPage{}, err
	}
	deferred := hasDeferredFilters(inexact)
	page := ListPage{Limit: size}
	if !deferred {
		if stored, page, err = sqlLimitPage(stored, limit, len(filter.UserIDs)+len(filter.Types)+len(inexact) > 0); err != nil {
			return nil, ListPage{}, err
		}
	}
	credentials := []domain.CredentialRecord{}
	for _, record := range stored {
		if current.delegated() || !matchDeferredFilters(inexact, credentialAttributes(record)) {
			continue
		}
		if s.enforce(current, PolicyRequest{
			Action: "identity:get_credential",
			Target: map[string]any{"credential": CredentialTarget(record)},
		}) == nil {
			credentials = append(credentials, record)
		}
	}
	if deferred {
		credentials, page = cutPage(credentials, size)
	}
	return credentials, page, nil
}

func credentialAttributes(record domain.CredentialRecord) map[string]any {
	return map[string]any{"user_id": record.UserID, "type": record.Type}
}

func (s *Service) GetCredential(token, credentialID string) (domain.CredentialRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, record, err := s.authorizeCredential(token, credentialID, "identity:get_credential")
	return record, err
}

func (s *Service) CreateCredential(token string, request map[string]any) (domain.CredentialRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.credentialRecords == nil {
		return domain.CredentialRecord{}, ErrEC2CredentialsUnavailable
	}
	current, err := s.session(token)
	if err != nil {
		return domain.CredentialRecord{}, err
	}
	body, _ := request["credential"].(map[string]any)
	if err := s.enforce(current, PolicyRequest{
		Action: "identity:create_credential",
		Target: map[string]any{"credential": body},
	}); err != nil {
		return domain.CredentialRecord{}, err
	}
	if current.delegated() {
		return domain.CredentialRecord{}, ErrDelegatedCredentialAccess
	}
	record := domain.CredentialRecord{Extra: domain.Attributes{}}
	for key, value := range body {
		key = strings.NewReplacer(":", "_", "-", "_").Replace(key)
		switch key {
		case "user_id":
			record.UserID, _ = value.(string)
		case "project_id":
			projectID, given := value.(string)
			record.ProjectID, record.EmptyProjectID = projectID, given && projectID == ""
		case "type":
			record.Type, _ = value.(string)
		case "blob":
			record.Blob, _ = value.(string)
		case "id", "links", "encrypted_blob", "key_hash":
		default:
			record.Extra[key] = value
		}
	}
	if strings.EqualFold(record.Type, domain.EC2CredentialType) {
		blob, err := ec2Blob(record.Blob)
		if err != nil {
			return domain.CredentialRecord{}, err
		}
		access, _ := blob.get("access")
		accessKey, ok := access.(string)
		if !ok {
			return domain.CredentialRecord{}, ErrUnexpected
		}
		record.ID = domain.EC2CredentialID(accessKey)
		record.Blob = encodeBlob(blob.without("trust_id", "app_cred_id", "access_token_id"))
	} else if record.ID, err = s.newResourceID(); err != nil {
		return domain.CredentialRecord{}, err
	}
	if !credentialFits(record) {
		return domain.CredentialRecord{}, ErrUnexpected
	}
	if !s.credentialRecords.Add(record) {
		return domain.CredentialRecord{}, ConflictError{
			Kind: "credential", Details: "Duplicate entry found with ID " + record.ID,
		}
	}
	return record, nil
}

func (s *Service) UpdateCredential(token, credentialID string, request map[string]any) (domain.CredentialRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, record, err := s.authorizeCredential(token, credentialID, "identity:update_credential")
	if err != nil {
		return domain.CredentialRecord{}, err
	}
	body, _ := request["credential"].(map[string]any)
	blob, _ := body["blob"].(string)
	if strings.EqualFold(record.Type, domain.EC2CredentialType) {
		updated, err := ec2Blob(blob)
		if err != nil {
			return domain.CredentialRecord{}, err
		}
		stored, _ := decodeBlob(record.Blob)
		previous, _ := stored.(blobObject)
		for _, key := range credentialScopeKeys {
			before, _ := previous.get(key)
			after, _ := updated.get(key)
			if encodeBlob(before) != encodeBlob(after) {
				return domain.CredentialRecord{}, ValidationError{Message: key + " can not be updated for credential"}
			}
		}
	}
	target := CredentialTarget(record)
	target["blob"] = blob
	if err := s.enforce(current, PolicyRequest{
		Action: "identity:update_credential",
		Target: map[string]any{"credential": target},
	}); err != nil {
		return domain.CredentialRecord{}, err
	}
	record.Blob = blob
	s.credentialRecords.Update(record)
	// Keystone stores an empty blob and then fails to build its answer.
	// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/credential/core.py#L146-L183
	if blob == "" {
		return domain.CredentialRecord{}, ErrUnexpected
	}
	return record, nil
}

func (s *Service) DeleteCredential(token, credentialID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, record, err := s.authorizeCredential(token, credentialID, "identity:delete_credential")
	if err != nil {
		return err
	}
	s.credentialRecords.Remove(record.ID)
	return nil
}

func (s *Service) authorizeCredential(
	token, credentialID, action string,
) (session, domain.CredentialRecord, error) {
	if s.credentialRecords == nil {
		return session{}, domain.CredentialRecord{}, ErrEC2CredentialsUnavailable
	}
	current, err := s.session(token)
	if err != nil {
		return session{}, domain.CredentialRecord{}, err
	}
	record, found := s.credentialRecords.Get(credentialID)
	request := PolicyRequest{Action: action, PathParams: map[string]string{"credential_id": credentialID}}
	if found {
		request.Target = map[string]any{"credential": CredentialTarget(record)}
	}
	if err := s.enforce(current, request); err != nil {
		return session{}, domain.CredentialRecord{}, err
	}
	if !found {
		return session{}, domain.CredentialRecord{}, NotFoundError{Kind: "credential", ID: credentialID}
	}
	if current.delegated() {
		return session{}, domain.CredentialRecord{}, ErrDelegatedCredentialAccess
	}
	return current, record, nil
}

func ec2Blob(text string) (blobObject, error) {
	decoded, err := decodeBlob(text)
	if err != nil {
		return nil, ValidationError{Message: invalidBlobMessage}
	}
	blob, ok := decoded.(blobObject)
	if !ok || len(blob) == 0 {
		return nil, ValidationError{Message: expectingMessage("blob", "credential")}
	}
	if access, _ := blob.get("access"); access == nil {
		return nil, ValidationError{Message: expectingMessage("access", "credential")}
	}
	return blob, nil
}

func expectingMessage(attribute, target string) string {
	return "Expecting to find " + attribute + " in " + target + "." + clientErrorSuffix
}

func CredentialTarget(record domain.CredentialRecord) map[string]any {
	target := attributes(record.Extra)
	target["id"] = record.ID
	target["user_id"] = record.UserID
	target["project_id"] = nilIfEmpty(record.ProjectID)
	if record.EmptyProjectID {
		target["project_id"] = ""
	}
	target["type"] = record.Type
	target["blob"] = record.Blob
	return target
}

// credentialFits reports whether the columns of Keystone's credential table
// hold what its schema leaves unlimited.
//
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/credential/backends/sql.py
func credentialFits(record domain.CredentialRecord) bool {
	return utf8.RuneCountInString(record.UserID) <= 64 && utf8.RuneCountInString(record.ProjectID) <= 64 &&
		utf8.RuneCountInString(record.Type) <= 255
}
