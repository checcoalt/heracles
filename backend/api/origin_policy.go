package api

import (
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"heracles/backend/logging"
)

// OriginPolicy is the request-provenance policy in force on the whole server.
// It is not authentication: it keeps web pages the operator opens from
// reaching an API that has none.
//
//   - The Host header must name the address the request arrived at, or be one
//     an allowed origin implies.
//   - An Origin header must be exactly that address's origin or an allowed one.
//   - A request without Origin passes unless Sec-Fetch-Site says it is
//     cross-origin; a link from another site to a page still opens.
//
// X-Forwarded-* headers are never read. Refusals of each reason are logged
// at the 1st, 2nd, 4th, 8th... occurrence, with the running count.
type OriginPolicy struct {
	origins map[string]bool
	hosts   map[string]bool
	logger  *slog.Logger
	// refused counts the refusals of each reason since the policy was built.
	refused [refusalReasons]atomic.Uint64
}

// refusalReason is why a request breaks the policy.
type refusalReason int

// The reasons a request is refused; refusalReasons is their count.
const (
	refusalNone refusalReason = iota
	refusalUnexpectedHost
	refusalRepeatedOrigin
	refusalOriginNotAllowed
	refusalCrossOriginWithoutOrigin
	refusalReasons
)

// refusalText is each reason as the refusal body and the log name it.
var refusalText = [refusalReasons]string{
	refusalUnexpectedHost:           "unexpected Host",
	refusalRepeatedOrigin:           "more than one Origin header",
	refusalOriginNotAllowed:         "origin not allowed",
	refusalCrossOriginWithoutOrigin: "cross-origin request without an Origin header",
}

// NewOriginPolicy builds the policy from the canonical origins allowed besides
// the server's own address and the Host headers they imply
// (config.API.AllowedOriginSet).
func NewOriginPolicy(origins, hosts []string, logger *slog.Logger) *OriginPolicy {
	p := &OriginPolicy{origins: map[string]bool{}, hosts: map[string]bool{}, logger: logging.WithComponent(logger, "api")}
	for _, o := range origins {
		p.origins[o] = true
	}
	for _, h := range hosts {
		p.hosts[h] = true
	}
	return p
}

// Wrap applies the policy in front of next.
func (p *OriginPolicy) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reason := p.refusal(r); reason != refusalNone {
			p.logRefusal(reason, r)
			refuse(w, r, refusalText[reason])
			return
		}
		next.ServeHTTP(w, r)
	})
}

// logRefusal counts a refusal and logs it when the count of its reason is a
// power of two, so the log grows logarithmically with a flood of refusals.
func (p *OriginPolicy) logRefusal(reason refusalReason, r *http.Request) {
	n := p.refused[reason].Add(1)
	if n&(n-1) != 0 {
		return
	}
	p.logger.Warn("request refused by the origin policy; logged at the 1st, 2nd, 4th, 8th... refusal of each reason", "reason", refusalText[reason], "refusals", n, "method", r.Method, "path", r.URL.Path, "host", r.Host, "origin", r.Header.Get("Origin"))
}

// refusal names why r breaks the policy, or returns refusalNone.
func (p *OriginPolicy) refusal(r *http.Request) refusalReason {
	own := ownHosts(r)
	if host := strings.ToLower(r.Host); !p.hosts[host] && !slices.Contains(own, host) {
		return refusalUnexpectedHost
	}
	origins := r.Header.Values("Origin")
	switch {
	case len(origins) > 1:
		return refusalRepeatedOrigin
	case len(origins) == 1:
		origin := strings.ToLower(origins[0])
		if host, http := strings.CutPrefix(origin, "http://"); !p.origins[origin] && (!http || !slices.Contains(own, host)) {
			return refusalOriginNotAllowed
		}
	default:
		site := r.Header.Get("Sec-Fetch-Site")
		if (site == "cross-site" || site == "same-site") && !opensPage(r) {
			return refusalCrossOriginWithoutOrigin
		}
	}
	return refusalNone
}

// opensPage reports whether r loads a page of the site as the browser's own
// document, as a followed link does: the page it comes from cannot read it.
func opensPage(r *http.Request) bool {
	return r.Method == http.MethodGet &&
		r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document" &&
		!strings.HasPrefix(r.URL.Path, "/heracles.") && !strings.HasPrefix(r.URL.Path, "/ws/")
}

// ownHosts returns the Host headers that name the address r arrived at: its IP
// literal and, for a loopback one, localhost. A page another name resolves to
// this address has none of them.
func ownHosts(r *http.Request) []string {
	addr, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok {
		return nil
	}
	names := []string{addr.IP.String()}
	if addr.IP.IsLoopback() {
		names = append(names, "localhost")
	}
	var hosts []string
	for _, name := range names {
		host := net.JoinHostPort(name, strconv.Itoa(addr.Port))
		hosts = append(hosts, host)
		// A browser leaves out the default port
		if bare, ok := strings.CutSuffix(host, ":80"); ok {
			hosts = append(hosts, bare)
		}
	}
	return hosts
}

// refuse answers 403. A Connect RPC gets a Connect error body, so its client
// reports permission_denied with the policy's reason; anything else gets
// plain text.
func refuse(w http.ResponseWriter, r *http.Request, reason string) {
	message := "request refused by the origin policy: " + reason
	if strings.HasPrefix(r.URL.Path, "/heracles.v1.") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": "permission_denied", "message": message})
		return
	}
	http.Error(w, message, http.StatusForbidden)
}

// NoStore marks every response of handler as not storable by any cache:
// GitHubService answers carry session state and CSRF tokens.
func NoStore(path string, handler http.Handler) (string, http.Handler) {
	return path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		handler.ServeHTTP(w, r)
	})
}
