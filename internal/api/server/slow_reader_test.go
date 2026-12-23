package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stalledWriter struct {
	*httptest.ResponseRecorder
	stalled chan struct{}
	resume  chan struct{}
}

func (w *stalledWriter) Write(data []byte) (int, error) {
	close(w.stalled)
	<-w.resume
	return w.ResponseRecorder.Write(data)
}

func (w *stalledWriter) WriteString(data string) (int, error) {
	return w.Write([]byte(data))
}

func TestStalledReaderDoesNotHoldSandboxState(t *testing.T) {
	instance := startServer(t, "")
	handler := instance.Config.Handler
	token := authenticate(t, instance).Token()
	writer := &stalledWriter{
		ResponseRecorder: httptest.NewRecorder(),
		stalled:          make(chan struct{}),
		resume:           make(chan struct{}),
	}
	download := httptest.NewRequest(http.MethodGet, "/image/v2/images", nil)
	download.Header.Set("X-Auth-Token", token)

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		handler.ServeHTTP(writer, download)
	}()
	<-writer.stalled
	others := make(chan []int, 1)
	go func() {
		reset := httptest.NewRequest(http.MethodPost, "/_sandstack/reset", strings.NewReader(""))
		reset.Header.Set("X-SandStack-Admin-Token", adminToken)
		resetResponse := httptest.NewRecorder()
		handler.ServeHTTP(resetResponse, reset)
		list := httptest.NewRequest(http.MethodGet, "/image/v2/images", nil)
		list.Header.Set("X-Auth-Token", token)
		listResponse := httptest.NewRecorder()
		handler.ServeHTTP(listResponse, list)
		others <- []int{resetResponse.Code, listResponse.Code}
	}()

	select {
	case codes := <-others:
		assert.Equal(t, []int{http.StatusNoContent, http.StatusUnauthorized}, codes)
	case <-time.After(10 * time.Second):
		assert.Fail(t, "a stalled reader blocked a reset")
	}
	close(writer.resume)
	<-finished
	require.Equal(t, http.StatusOK, writer.Code)
	assert.Contains(t, writer.Body.String(), `"images"`)
}
