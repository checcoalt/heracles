package modelproxy

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"

	"heracles/backend/schema"
)

// upstream is one provider of a caller's chain, with its base URL parsed.
type upstream struct {
	schema.ModelProvider
	base *url.URL
}

// route is one caller's ordered provider chain and the failover state over
// it: the provider now serving the caller and its consecutive failures. It
// only moves forward; issuing the token again starts a new route.
type route struct {
	caller    Caller
	upstreams []upstream

	mu       sync.Mutex
	active   int
	failures int
	// inFlight counts the caller's calls being served.
	inFlight int
}

// newRoute returns c's route over providers. It fails on an empty chain or
// on a base URL that ModelProvider.CheckBaseURL refuses.
func newRoute(c Caller, providers []schema.ModelProvider) (*route, error) {
	if len(providers) == 0 {
		return nil, errors.New("modelproxy: an actor needs at least one model provider")
	}
	ups := make([]upstream, len(providers))
	for i, p := range providers {
		if err := p.CheckBaseURL(); err != nil {
			return nil, fmt.Errorf("modelproxy: %w", err)
		}
		// CheckBaseURL has parsed it already
		base, _ := url.Parse(p.BaseURL)
		ups[i] = upstream{ModelProvider: p, base: base}
	}
	return &route{caller: c, upstreams: ups}, nil
}

// outcome is how one upstream attempt counts toward failover.
type outcome int

const (
	// neutral leaves the failure count alone: the attempt says nothing of the
	// provider, or has counted already.
	neutral outcome = iota
	// succeeded resets the failure count.
	succeeded
	// failed counts toward moving to the next provider.
	failed
)

// outcomeOf classifies an upstream status: auth refusals, exhausted
// credit, rate limits and server errors are the provider's failure, any other 4xx the request's.
// A 101 says nothing yet: the reverse proxy refuses the switch and reports it.
func outcomeOf(status int) outcome {
	switch {
	case status == http.StatusUnauthorized, status == http.StatusPaymentRequired,
		status == http.StatusForbidden, status == http.StatusTooManyRequests, status >= http.StatusInternalServerError:
		return failed
	case status >= http.StatusBadRequest, status == http.StatusSwitchingProtocols:
		return neutral
	default:
		return succeeded
	}
}

// current returns the index and the provider now serving the caller.
func (rt *route) current() (int, upstream) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.active, rt.upstreams[rt.active]
}

// report counts the outcome of an attempt served by provider index. After
// threshold consecutive failures of the active provider the route moves to
// the next one, if any, and report returns true. An attempt by a provider
// already left behind no longer counts.
func (rt *route) report(index int, o outcome, threshold int) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if index != rt.active {
		return false
	}
	switch o {
	case succeeded:
		rt.failures = 0
	case failed:
		rt.failures++
		if rt.failures >= threshold && rt.active+1 < len(rt.upstreams) {
			rt.active++
			rt.failures = 0
			return true
		}
	case neutral:
	}
	return false
}

// acquire counts one more call in flight, unless limit are already; it
// reports whether it did.
func (rt *route) acquire(limit int) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.inFlight >= limit {
		return false
	}
	rt.inFlight++
	return true
}

// release counts one call in flight less.
func (rt *route) release() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.inFlight--
}
