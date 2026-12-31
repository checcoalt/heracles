// Package modelproxy is the observer's recording reverse proxy for the model
// calls of actor nodes. An actor calls it with an identity token instead of a
// provider key; the proxy records in the open observer run of the actor's
// scenario the request body it sends and the response bytes it relays, and
// forwards the call to the active provider of the actor's chain with that
// provider's key and model, moving to the next provider after repeated provider
// failures.
package modelproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"slices"
	"strings"
	"time"

	"heracles/backend/logging"
	"heracles/backend/orchestration/observer"
)

// Config carries the proxy's configured values, from config.toml's
// [observer.model_proxy].
type Config struct {
	// AllowedPaths are the request paths a caller may reach; any other is
	// refused before it is recorded or forwarded.
	AllowedPaths []string
	// FailoverErrors is how many consecutive provider failures move a caller
	// to the next provider of its chain.
	FailoverErrors int
	// MaxRequestBytes caps a request body, which the proxy reads whole.
	MaxRequestBytes int64
}

// Bounds on calls in flight, so the request bodies held in memory stay
// within maxCalls times max_request_bytes.
const (
	// maxCalls bounds the calls in flight across every caller.
	maxCalls = 32
	// maxCallsPerCaller bounds one caller's calls in flight, so one actor
	// cannot take every slot from the others.
	maxCallsPerCaller = 8
	// retryAfterSeconds is the Retry-After of a call refused at a bound.
	retryAfterSeconds = "1"
)

// callKey carries an in-flight call through the forwarded request's context,
// from ServeHTTP to the reverse proxy's hooks.
type callKey struct{}

// call is one forwarded request: its record, the caller's route and the
// provider serving it.
type call struct {
	ex       *exchange
	route    *route
	index    int
	upstream upstream
}

// callOf returns the call ctx carries.
func callOf(ctx context.Context) *call {
	return ctx.Value(callKey{}).(*call)
}

// Proxy is the recording reverse proxy, an http.Handler the composition root
// serves on its own listener.
type Proxy struct {
	cfg        Config
	identities *Registry
	rec        *recorder
	forward    *httputil.ReverseProxy
	logger     *slog.Logger
	// slots holds one token per call in flight, up to maxCalls.
	slots chan struct{}
}

// New builds a Proxy that authenticates callers against identities, records
// into the run runOf returns for the caller's scenario and forwards each call
// to its route's active provider.
func New(cfg Config, identities *Registry, runOf func(scenario string) *observer.Run, logger *slog.Logger) *Proxy {
	logger = logging.WithComponent(logger, "observer/modelproxy")
	p := &Proxy{
		cfg:        cfg,
		identities: identities,
		rec:        &recorder{runOf: runOf, now: time.Now},
		logger:     logger,
		slots:      make(chan struct{}, maxCalls),
	}
	p.forward = &httputil.ReverseProxy{
		Rewrite: retarget,
		// Flush every write at once, so a stream reaches the actor chunk by chunk
		FlushInterval:  -1,
		ModifyResponse: p.recordResponse,
		ErrorHandler:   p.upstreamFailed,
		ErrorLog:       slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	return p
}

// ServeHTTP authenticates the caller, checks the path and the bounds on calls
// in flight, sets the request's model to the active provider's, opens the
// exchange's record and forwards the call. The record is closed whatever
// happens, an aborted relay included.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rt, ok := p.authenticate(w, r)
	if !ok {
		return
	}
	ctx := logging.IntoContext(r.Context(), p.logger.With("scenario", rt.caller.Scenario, "node", rt.caller.Node))
	if !p.allowed(ctx, w, r.URL.Path) || !p.admit(ctx, w, rt) {
		return
	}
	defer p.release(rt)
	body, ok := p.readBody(ctx, w, r)
	if !ok {
		return
	}
	// Chosen once the body has arrived: the caller may have moved on meanwhile
	index, up := rt.current()
	body = withModel(body, up.Model)

	// Recorded before it is forwarded, so no byte goes upstream unrecorded
	ex, err := p.rec.open(ctx, rt.caller, up.Name, r.Method, r.URL.RequestURI(), body)
	if err != nil {
		logging.FromContext(ctx, nil).Error("cannot record model call", "error", err)
		http.Error(w, "observer cannot record this call", http.StatusInternalServerError)
		return
	}
	c := &call{ex: ex, route: rt, index: index, upstream: up}
	defer p.finish(ctx, c)

	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	p.forward.ServeHTTP(w, r.WithContext(context.WithValue(ctx, callKey{}, c)))
}

// authenticate returns the route of the identity token r carries, answering
// 401 when the registry issued no such token.
func (p *Proxy) authenticate(w http.ResponseWriter, r *http.Request) (*route, bool) {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	rt, ok := p.identities.routeOf(token)
	if !ok {
		logging.FromContext(r.Context(), p.logger).Warn("rejected model call with an unknown identity token", "remote", r.RemoteAddr, "path", r.URL.Path)
		http.Error(w, "unknown identity token", http.StatusUnauthorized)
	}
	return rt, ok
}

// allowed reports whether path is in the allowlist, answering 404 when not.
func (p *Proxy) allowed(ctx context.Context, w http.ResponseWriter, path string) bool {
	if slices.Contains(p.cfg.AllowedPaths, path) {
		return true
	}
	logging.FromContext(ctx, nil).Warn("refused a model call to a path outside the allowlist", "path", path)
	http.Error(w, "path not allowed", http.StatusNotFound)
	return false
}

// admit takes a slot for one call of rt. A call past maxCallsPerCaller for
// its caller or maxCalls in total is refused with 503 and a Retry-After,
// not queued: a held slot can last a whole stream, and clients retry 503.
func (p *Proxy) admit(ctx context.Context, w http.ResponseWriter, rt *route) bool {
	if rt.acquire(maxCallsPerCaller) {
		select {
		case p.slots <- struct{}{}:
			return true
		default:
			rt.release()
		}
	}
	logging.FromContext(ctx, nil).Warn("refused a model call past the bound on calls in flight", "caller_limit", maxCallsPerCaller, "total_limit", maxCalls)
	w.Header().Set("Retry-After", retryAfterSeconds)
	http.Error(w, "too many model calls in flight", http.StatusServiceUnavailable)
	return false
}

// release frees the slot admit took for rt.
func (p *Proxy) release(rt *route) {
	<-p.slots
	rt.release()
}

// readBody reads r's body whole, up to MaxRequestBytes, answering 413 when
// it is larger or unreadable.
func (p *Proxy) readBody(ctx context.Context, w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, p.cfg.MaxRequestBytes))
	if err != nil {
		logging.FromContext(ctx, nil).Warn("refused a model call whose body cannot be read", "error", err)
		http.Error(w, "request body unreadable or too large", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	return body, true
}

// finish counts how c's relay ended toward failover and closes its record. An
// aborted relay panics with http.ErrAbortHandler: finish records the abort,
// unless its actor left a success, then re-panics so the server handles it as
// usual.
func (p *Proxy) finish(ctx context.Context, c *call) {
	aborted := recover()
	if aborted != nil {
		c.ex.fail(fmt.Errorf("relay aborted: %v", aborted))
	}
	p.report(ctx, c, c.ex.endRelay(ctx.Err() != nil))
	if err := c.ex.close(ctx); err != nil {
		logging.FromContext(ctx, p.logger).Error("cannot finalize model call record", "id", c.ex.meta.ID, "error", err)
	}
	if aborted != nil {
		panic(aborted)
	}
}

// withModel returns body with its top-level "model" set to model. A body
// that is not a JSON object naming a model is returned unchanged.
func withModel(body []byte, model string) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields["model"] == nil {
		return body
	}
	// Marshalling a string or a map of raw messages cannot fail
	fields["model"], _ = json.Marshal(model)
	out, _ := json.Marshal(fields)
	return out
}

// retarget is the reverse proxy's Rewrite hook: it aims the call at its
// provider's base URL and swaps the identity token for the provider's key,
// or drops it for a provider without one. The answer is asked for uncompressed, since
// it is recorded as it comes.
func retarget(pr *httputil.ProxyRequest) {
	c := callOf(pr.In.Context())
	pr.SetURL(c.upstream.base)
	pr.Out.Header.Set("Accept-Encoding", "identity")
	pr.Out.Header.Del("Authorization")
	if c.upstream.APIKey != "" {
		pr.Out.Header.Set("Authorization", "Bearer "+c.upstream.APIKey)
	}
}

// recordResponse is the reverse proxy's ModifyResponse hook: it counts an
// upstream error status toward failover, before the actor can call again, and
// tees the response body into the exchange's record. Any other status counts
// once its body ended.
func (p *Proxy) recordResponse(resp *http.Response) error {
	ctx := resp.Request.Context()
	c := callOf(ctx)
	if o := outcomeOf(resp.StatusCode); o != succeeded {
		p.report(ctx, c, o)
	}
	body, err := c.ex.teeResponse(ctx, resp.StatusCode, resp.Header.Get("Content-Type"), resp.Body)
	if err != nil {
		return err
	}
	resp.Body = body
	return nil
}

// upstreamFailed is the reverse proxy's ErrorHandler: it records why no
// response could be relayed. A broken record is the proxy's failure, answered
// 500; a call its actor gave up says nothing of the provider; any other error
// counts against the provider and is answered 502.
func (p *Proxy) upstreamFailed(w http.ResponseWriter, r *http.Request, err error) {
	ctx := r.Context()
	c := callOf(ctx)
	c.ex.fail(err)
	log := logging.FromContext(ctx, nil)
	if c.ex.recordBroken() {
		log.Error("cannot record model call", "id", c.ex.meta.ID, "error", err)
		http.Error(w, "observer cannot record this call", http.StatusInternalServerError)
		return
	}
	if ctx.Err() != nil {
		log.Debug("model call cancelled by its actor", "provider", c.upstream.Name, "id", c.ex.meta.ID)
		return
	}
	p.report(ctx, c, failed)
	log.Warn("model call failed upstream", "provider", c.upstream.Name, "id", c.ex.meta.ID, "error", err)
	w.WriteHeader(http.StatusBadGateway)
}

// report counts an attempt's outcome on the caller's route, logging a move
// to the next provider.
func (p *Proxy) report(ctx context.Context, c *call, o outcome) {
	if !c.route.report(c.index, o, p.cfg.FailoverErrors) {
		return
	}
	_, next := c.route.current()
	logging.FromContext(ctx, nil).Warn("model provider failed over", "from", c.upstream.Name, "to", next.Name)
}
