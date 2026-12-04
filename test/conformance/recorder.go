package conformance

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"sync"
)

type Raw struct {
	Identity        string
	Method          string
	URL             string
	RequestHeader   http.Header
	RequestBody     []byte
	Status          int
	ResponseHeader  http.Header
	ResponseBody    []byte
	PollGroup       int
	TransportFailed bool
}

type Recorder struct {
	base http.RoundTripper

	mu        sync.Mutex
	active    bool
	paused    int
	pollGroup int
	nextPoll  int
	exchanges []Raw
}

func NewRecorder(base http.RoundTripper) *Recorder {
	if base == nil {
		base = http.DefaultTransport
	}
	return &Recorder{base: base}
}

func (r *Recorder) Start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active = true
}

func (r *Recorder) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active = false
}

func (r *Recorder) Pause() (resume func()) {
	r.mu.Lock()
	r.paused++
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			r.paused--
			r.mu.Unlock()
		})
	}
}

func (r *Recorder) Poll() (end func()) {
	r.mu.Lock()
	r.nextPoll++
	previous := r.pollGroup
	r.pollGroup = r.nextPoll
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			r.pollGroup = previous
			r.mu.Unlock()
		})
	}
}

func (r *Recorder) Exchanges() []Raw {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Raw(nil), r.exchanges...)
}

func (r *Recorder) recording() (bool, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active && r.paused == 0, r.pollGroup
}

func (r *Recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	record, pollGroup := r.recording()
	if !record {
		return r.base.RoundTrip(req)
	}

	identity, _ := req.Context().Value(identityKey{}).(string)
	raw := Raw{
		Identity:      identity,
		Method:        req.Method,
		URL:           req.URL.String(),
		RequestHeader: req.Header.Clone(),
		PollGroup:     pollGroup,
	}
	if req.Body != nil && req.Body != http.NoBody {
		body, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		raw.RequestBody = body
		req = req.Clone(req.Context())
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(body)), nil
		}
		req.ContentLength = int64(len(body))
	}

	resp, err := r.base.RoundTrip(req)
	if err != nil {
		raw.TransportFailed = true
		r.append(raw)
		return nil, err
	}

	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	raw.Status = resp.StatusCode
	raw.ResponseHeader = resp.Header.Clone()
	raw.ResponseBody = body
	r.append(raw)
	if readErr != nil {
		return nil, readErr
	}
	return resp, nil
}

func (r *Recorder) append(raw Raw) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.exchanges = append(r.exchanges, raw)
}

type identityKey struct{}

type IdentityTransport struct {
	Identity string
	Base     http.RoundTripper
}

func (t IdentityTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.Base.RoundTrip(req.WithContext(context.WithValue(req.Context(), identityKey{}, t.Identity)))
}
