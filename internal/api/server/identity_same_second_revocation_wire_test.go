package server_test

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/revoke/backends/sql.py#L112-L139
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/models/revoke_model.py#L95-L102
func TestTokenIssuedInTheSecondOfARevocationIsRefused(t *testing.T) {
	enabled := func(w liveTokenWorld, value bool) {
		w.do(t, http.MethodPatch, "/users/"+w.user, fmt.Sprintf(`{"user":{"enabled":%t}}`, value))
	}
	changes := map[string]func(liveTokenWorld){
		"password set": func(w liveTokenWorld) {
			w.do(t, http.MethodPatch, "/users/"+w.user, fmt.Sprintf(`{"user":{"password":%q}}`, grantUserPassword))
		},
		"user disabled and enabled": func(w liveTokenWorld) {
			enabled(w, false)
			enabled(w, true)
		},
		"user tokens revoked": func(w liveTokenWorld) {
			w.do(t, http.MethodDelete, "/users/"+w.user+"/tokens", "")
		},
		"group membership removed": func(w liveTokenWorld) {
			w.do(t, http.MethodPut, "/groups/"+w.group+"/users/"+w.user, "")
			w.do(t, http.MethodDelete, "/groups/"+w.group+"/users/"+w.user, "")
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			var elapsed atomic.Int64
			start := time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC)
			instance := startServerWithClock(t, func() time.Time {
				return start.Add(time.Duration(elapsed.Load()))
			})
			w := newLiveTokenWorldOn(t, instance)
			w.grant(t, "users", w.user)
			other := w
			other.user = createGrantUser(t, instance, w.admin, "live-bystander", w.domain)
			other.grant(t, "users", other.user)
			bystander := other.token(t)

			elapsed.Store(int64(300 * time.Millisecond))
			change(w)
			elapsed.Store(int64(999 * time.Millisecond))
			sameSecond := w.token(t)
			refused := w.serviceStatuses(t, sameSecond)
			elapsed.Store(int64(time.Second))
			nextSecond := w.token(t)

			require.NotEmpty(t, sameSecond)
			assert.Equal(t, []int{401, 401, 401, 401, 401}, refused)
			assert.Equal(t, []int{401, 401, 401, 401, 401}, w.serviceStatuses(t, sameSecond))
			assert.Equal(t, []int{200, 200, 200, 200, 200}, w.serviceStatuses(t, nextSecond))
			assert.Equal(t, []int{200, 200, 200, 200, 200}, w.serviceStatuses(t, bystander))
		})
	}
}
