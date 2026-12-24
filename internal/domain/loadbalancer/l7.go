package loadbalancer

const (
	ActionReject         = "REJECT"
	ActionRedirectToURL  = "REDIRECT_TO_URL"
	ActionRedirectToPool = "REDIRECT_TO_POOL"
	ActionRedirectPrefix = "REDIRECT_PREFIX"
)

const (
	RuleHostName        = "HOST_NAME"
	RulePath            = "PATH"
	RuleFileType        = "FILE_TYPE"
	RuleHeader          = "HEADER"
	RuleCookie          = "COOKIE"
	RuleSSLConnHasCert  = "SSL_CONN_HAS_CERT"
	RuleSSLVerifyResult = "SSL_VERIFY_RESULT"
	RuleSSLDNField      = "SSL_DN_FIELD"
)

const (
	CompareRegex      = "REGEX"
	CompareStartsWith = "STARTS_WITH"
	CompareEndsWith   = "ENDS_WITH"
	CompareContains   = "CONTAINS"
	CompareEqualTo    = "EQUAL_TO"
)

const (
	// MaxL7Rules is how many rules one policy may have.
	MaxL7Rules              = 50
	MaxL7PolicyPosition     = 1<<31 - 1
	DefaultRedirectHTTPCode = 302
)

var (
	L7PolicyActions = []string{
		ActionReject, ActionRedirectToURL, ActionRedirectToPool, ActionRedirectPrefix,
	}
	RedirectHTTPCodes = []int{301, 302, 303, 307, 308}
	L7RuleTypes       = []string{
		RuleHostName, RulePath, RuleFileType, RuleHeader, RuleCookie,
		RuleSSLConnHasCert, RuleSSLVerifyResult, RuleSSLDNField,
	}
	L7RuleCompareTypes = []string{
		CompareRegex, CompareStartsWith, CompareEndsWith, CompareContains, CompareEqualTo,
	}
)

// L7Policy says what a listener does with requests that match all its rules.
// Positions count from 1 within the listener without gaps.
type L7Policy struct {
	Resource
	ListenerID     string
	Action         string
	RedirectPoolID string
	RedirectURL    string
	RedirectPrefix string
	// RedirectHTTPCode is zero when the policy has none.
	RedirectHTTPCode int
	Position         int
}

type L7Rule struct {
	Resource
	PolicyID    string
	Type        string
	CompareType string
	Key         string
	Value       string
	Invert      bool
}
