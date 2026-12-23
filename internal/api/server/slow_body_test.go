package server_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStalledRequestBodyDoesNotBlockResetWire(t *testing.T) {
	const body = `{"network":{"name":"slow"}}`
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", instance.Listener.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))
	_, err = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: sandstack\r\nX-Auth-Token: %s\r\n"+
		"Content-Length: %d\r\nExpect: 100-continue\r\n\r\n", networksPath, token, len(body))
	require.NoError(t, err)
	responses := bufio.NewReader(conn)
	// The server asks for the body only once a handler starts reading it.
	interim, err := responses.ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "HTTP/1.1 100 Continue\r\n", interim)
	_, err = responses.ReadString('\n')
	require.NoError(t, err)
	_, err = io.WriteString(conn, body[:5])
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	reset, err := http.NewRequestWithContext(ctx, http.MethodPost, instance.URL+"/_sandstack/reset", nil)
	require.NoError(t, err)
	reset.Header.Set("X-SandStack-Admin-Token", adminToken)
	response, err := instance.Client().Do(reset)

	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.Equal(t, http.StatusNoContent, response.StatusCode)
	status, _, other := request(t, instance, http.MethodGet, identityPath, "", nil)
	assert.Equal(t, http.StatusOK, status, "%s", other)

	_, err = io.WriteString(conn, body[5:])
	require.NoError(t, err)
	stalled, err := http.ReadResponse(responses, nil)
	require.NoError(t, err)
	defer stalled.Body.Close()
	// The whole request follows the reset, which revoked its token.
	assert.Equal(t, http.StatusUnauthorized, stalled.StatusCode)
}

func TestTruncatedRequestBodyIsStillRefusedWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", instance.Listener.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))

	_, err = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: sandstack\r\nX-Auth-Token: %s\r\n"+
		"Content-Length: 64\r\n\r\n{\"network\":{}}", networksPath, token)
	require.NoError(t, err)
	require.NoError(t, conn.(*net.TCPConn).CloseWrite())
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)

	require.NoError(t, err)
	defer response.Body.Close()
	assert.Equal(t, http.StatusBadRequest, response.StatusCode)
}

func TestOversizedRequestBodyIsRefusedWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}

	status, _, body := request(t, instance, http.MethodPost, networksPath,
		strings.Repeat(" ", 1<<20), auth)

	assert.Equal(t, http.StatusRequestEntityTooLarge, status, "%s", body)
}
