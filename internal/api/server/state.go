package server

import (
	"bytes"
	"io"
	"maps"
	"net/http"
	"strings"

	apiimage "github.com/JSYoo5B/sandstack/internal/api/image"
	"github.com/JSYoo5B/sandstack/internal/app/sandbox"
)

// guardSandboxState runs a request entirely before or after any reset. It
// receives the body first and sends the response afterwards, so that a slow
// client never holds up a reset.
func guardSandboxState(state *sandbox.State) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = bufferBody(w, r)
			response := newHeldResponse(w)
			state.Run(func() { next.ServeHTTP(response, r) })
			response.send()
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

// heldResponse keeps a response until send. It retains written strings without
// copying them, which keeps image downloads from being duplicated.
type heldResponse struct {
	target http.ResponseWriter
	header http.Header
	sent   http.Header
	status int
	body   []io.Reader
}

func newHeldResponse(target http.ResponseWriter) *heldResponse {
	return &heldResponse{target: target, header: target.Header().Clone()}
}

func (w *heldResponse) Header() http.Header { return w.header }

func (w *heldResponse) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.sent = w.header.Clone()
}

func (w *heldResponse) Write(data []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	w.body = append(w.body, bytes.NewReader(bytes.Clone(data)))
	return len(data), nil
}

func (w *heldResponse) WriteString(data string) (int, error) {
	w.WriteHeader(http.StatusOK)
	w.body = append(w.body, strings.NewReader(data))
	return len(data), nil
}

func (w *heldResponse) send() {
	header := w.sent
	if w.status == 0 {
		header = w.header
	}
	target := w.target.Header()
	clear(target)
	maps.Copy(target, header)
	if w.status == 0 {
		return
	}
	w.target.WriteHeader(w.status)
	for _, chunk := range w.body {
		if _, err := chunk.(io.WriterTo).WriteTo(w.target); err != nil {
			return
		}
	}
}
