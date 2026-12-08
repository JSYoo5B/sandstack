package identity

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const (
	multiFactorAuthRulesOption   = "multi_factor_auth_rules"
	multiFactorAuthEnabledOption = "multi_factor_auth_enabled"
	AuthReceiptDuration          = 5 * time.Minute
)

var defaultAuthMethods = []string{
	"external", "password", "token", "oauth1", "mapped", "application_credential", "ec2credential",
}

var ErrAuthReceiptGeneration = errors.New("identity auth receipt generation failed")

func DefaultAuthMethods() []string { return slices.Clone(defaultAuthMethods) }

type InsufficientAuthMethodsError struct {
	UserID  string
	Methods []string
}

func (e InsufficientAuthMethodsError) Error() string {
	return fmt.Sprintf("Insufficient auth methods received for %s. Auth Methods Provided: [%s].",
		e.UserID, strings.Join(e.Methods, ","))
}

type AuthReceiptChallenge struct {
	Receipt             domain.AuthReceiptRecord
	User                domain.UserRecord
	Domain              domain.DomainRecord
	RequiredAuthMethods [][]string
}

// checkUserMFA evaluates rules only; its caller holds the service mutex. Receipt
// issuance belongs to the ordinary token API's insufficient-method handler.
func (s *Service) checkUserMFA(userID string, methods []string) error {
	user, found := s.resources.GetUser(userID)
	if !found {
		return NotFoundError{Kind: "user", ID: userID}
	}
	if enabled, present := user.Options[multiFactorAuthEnabledOption]; present && !mfaTruthy(enabled) {
		return nil
	}
	rules := activeMFARules(user.Options[multiFactorAuthRulesOption])
	if len(rules) == 0 {
		return nil
	}
	for _, rule := range rules {
		if slices.ContainsFunc(rule, func(method string) bool { return !slices.Contains(methods, method) }) {
			continue
		}
		return nil
	}
	return InsufficientAuthMethodsError{UserID: userID, Methods: slices.Clone(methods)}
}

func (s *Service) IssueAuthReceipt(userID string, methods []string) (AuthReceiptChallenge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, found := s.resources.GetUser(userID)
	if !found {
		return AuthReceiptChallenge{}, NotFoundError{Kind: "user", ID: userID}
	}
	namespace, found := s.resources.GetDomain(user.DomainID)
	if !found {
		return AuthReceiptChallenge{}, NotFoundError{Kind: "domain", ID: user.DomainID}
	}
	if s.sequence == math.MaxUint64 {
		return AuthReceiptChallenge{}, ErrAuthReceiptGeneration
	}
	seed := s.generate()
	if seed == "" {
		return AuthReceiptChallenge{}, ErrAuthReceiptGeneration
	}
	s.sequence++
	now := s.now().UTC()
	record := domain.AuthReceiptRecord{
		ID: seed + ".receipt." + strconv.FormatUint(s.sequence, 10), UserID: userID,
		Methods: slices.Clone(methods), IssuedAt: now.Truncate(time.Second),
		ExpiresAt: now.Add(AuthReceiptDuration).Truncate(time.Second),
	}
	if !s.resources.CreateAuthReceipt(record) {
		return AuthReceiptChallenge{}, ErrAuthReceiptGeneration
	}
	required := [][]string{}
	for _, rule := range activeMFARules(user.Options[multiFactorAuthRulesOption]) {
		if slices.ContainsFunc(rule, func(method string) bool { return slices.Contains(methods, method) }) {
			required = append(required, slices.Clone(rule))
		}
	}
	return AuthReceiptChallenge{
		Receipt: record.Clone(), User: user, Domain: namespace, RequiredAuthMethods: required,
	}, nil
}

// validateAuthReceipt requires the service mutex. Receipts are reusable proofs;
// user/token revocation and enabled flags are intentionally not consulted.
func (s *Service) validateAuthReceipt(id, userID string) (domain.AuthReceiptRecord, error) {
	if id == "" {
		return domain.AuthReceiptRecord{}, AuthenticationError{Message: "No receipt in the request"}
	}
	record, found := s.resources.GetAuthReceipt(id)
	if !found || !s.now().Before(record.ExpiresAt) {
		return domain.AuthReceiptRecord{}, AuthenticationError{Message: "Could not find auth receipt: " + id + "."}
	}
	if record.UserID != userID {
		return domain.AuthReceiptRecord{}, AuthenticationError{Message: "AuthContext user_id: " + userID +
			" does not match user_id for supplied auth receipt: " + record.UserID}
	}
	return record.Clone(), nil
}

// Invalid rule structures are ignored; a rule becomes inactive when none of
// its methods belong to the complete default plugin set, including plugins
// whose external proof protocol is not implemented by SandStack.
func activeMFARules(value any) [][]string {
	var rawRules []any
	switch rules := value.(type) {
	case []any:
		rawRules = rules
	case [][]string:
		for _, rule := range rules {
			rawRules = append(rawRules, rule)
		}
	default:
		return nil
	}
	var active [][]string
	for _, raw := range rawRules {
		var methods []string
		valid := true
		switch rule := raw.(type) {
		case []string:
			methods = rule
		case []any:
			for _, value := range rule {
				method, ok := value.(string)
				if !ok {
					valid = false
					break
				}
				methods = append(methods, method)
			}
		default:
			valid = false
		}
		if !valid || len(methods) == 0 {
			continue
		}
		filtered := []string{}
		for _, method := range methods {
			if slices.Contains(defaultAuthMethods, method) && !slices.Contains(filtered, method) {
				filtered = append(filtered, method)
			}
		}
		if len(filtered) != 0 {
			active = append(active, filtered)
		}
	}
	return active
}

func mfaTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case json.Number:
		number, _ := typed.Float64()
		return number != 0
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case float64:
		return typed != 0
	case []any:
		return len(typed) != 0
	case []string:
		return len(typed) != 0
	case [][]string:
		return len(typed) != 0
	case map[string]any:
		return len(typed) != 0
	case domain.Attributes:
		return len(typed) != 0
	default:
		return true
	}
}
