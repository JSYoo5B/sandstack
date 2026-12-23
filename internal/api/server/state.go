package server

import (
	"bytes"
	"io"
	"net/http"

	apiimage "github.com/JSYoo5B/sandstack/internal/api/image"
	"github.com/JSYoo5B/sandstack/internal/app/sandbox"
)

// guardSandboxState runs a request entirely before or after any reset. It
// receives the body first, so that a slow client never holds up a reset.
func guardSandboxState(state *sandbox.State) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = bufferBody(w, r)
			state.Run(func() { next.ServeHTTP(w, r) })
		})
	}
}

// maxBufferedBody is the largest body any handler accepts.
const maxBufferedBody = apiimage.MaxUploadBytes

// bufferBody returns a request whose body replays what the client sent,
// including a read failure. The original request keeps its own body, which
// the server needs to finish the exchange.
func bufferBody(w http.ResponseWriter, r *http.Request) *http.Request {
	if r.Body == nil || r.Body == http.NoBody {
		return r
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxBufferedBody+1))
	if len(data) > maxBufferedBody {
		// Leave the rest unread instead of draining it during the response.
		w.Header().Set("Connection", "close")
		err = &http.MaxBytesError{Limit: maxBufferedBody}
	}
	buffered := r.WithContext(r.Context())
	buffered.Body = io.NopCloser(&replayReader{data: bytes.NewReader(data), err: err})
	return buffered
}

type replayReader struct {
	data *bytes.Reader
	err  error
}

func (r *replayReader) Read(p []byte) (int, error) {
	n, err := r.data.Read(p)
	if err == io.EOF && r.err != nil {
		err = r.err
	}
	return n, err
}
