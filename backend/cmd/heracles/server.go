package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	"heracles/backend/api"
	"heracles/backend/config"
	"heracles/backend/logging"
	"heracles/backend/orchestration/githubauth"
)

// listening is the bound servers, ready to serve: the API first, then the
// model proxy when it runs.
type listening struct {
	servers   []*http.Server
	listeners []net.Listener
}

// listen builds the API server (and the model proxy's when modelProxy is
// non-nil) and binds every address, so an address in use fails startup.
func listen(ctx context.Context, cfg *config.AppConfig, handler, modelProxy http.Handler) (*listening, error) {
	servers := []*http.Server{newAPIServer(cfg, handler)}
	if modelProxy != nil {
		servers = append(servers, newModelProxyServer(cfg, modelProxy))
	}
	listeners, err := listenAll(ctx, servers)
	if err != nil {
		return nil, err
	}
	return &listening{servers: servers, listeners: listeners}, nil
}

// address is the API's bound address.
func (l *listening) address() string {
	return l.listeners[0].Addr().String()
}

// Close releases the listeners of servers that never served.
func (l *listening) Close() {
	for _, ln := range l.listeners {
		_ = ln.Close()
	}
}

// serve runs the bound servers until ctx ends or one fails. Shutdown ends
// every stream of streams at once, ends the GitHub sessions, then lets
// unary requests drain within api.shutdown_timeout. It logs on ctx's
// logger.
func serve(ctx context.Context, cfg *config.AppConfig, l *listening, streams *streamScope, githubAuth *githubauth.Service) error {
	logger := logging.FromContext(ctx, nil)
	logListeners(logger, cfg, l.listeners)

	// Run every server; the first failure, or the signal, ends them all
	serveErr := make(chan error, len(l.servers))
	for i, srv := range l.servers {
		go func() {
			if err := srv.Serve(l.listeners[i]); err != nil && !errors.Is(err, http.ErrServerClosed) {
				serveErr <- fmt.Errorf("serve on %s: %w", l.listeners[i].Addr(), err)
			}
		}()
	}
	var failure error
	select {
	case failure = <-serveErr:
	case <-ctx.Done():
	}

	// End open streams first, so only unary requests are left to drain
	streams.End()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.API.ShutdownTimeout)
	defer cancel()
	errs := []error{failure, githubAuth.Shutdown(shutdownCtx)}
	for _, srv := range l.servers {
		errs = append(errs, srv.Shutdown(shutdownCtx))
	}
	logger.Info("control plane stopped", "cause", context.Cause(ctx))
	return errors.Join(errs...)
}

// logListeners logs the bound addresses: the API first, then the model
// proxy when it runs, and the frontend directory when one is served.
func logListeners(logger *slog.Logger, cfg *config.AppConfig, listeners []net.Listener) {
	logger.Info("control plane listening", "address", listeners[0].Addr().String())
	if cfg.Paths.FrontendDistDir != "" {
		logger.Info("serving frontend site", "dir", cfg.Paths.FrontendDistDir)
	}
	if len(listeners) > 1 {
		logger.Info("model proxy listening", "address", listeners[1].Addr().String())
	}
}

// listenAll binds every server's address, closing those already bound when
// one fails.
func listenAll(ctx context.Context, servers []*http.Server) ([]net.Listener, error) {
	var lc net.ListenConfig
	listeners := make([]net.Listener, 0, len(servers))
	for _, srv := range servers {
		ln, err := lc.Listen(ctx, "tcp", srv.Addr)
		if err != nil {
			for _, l := range listeners {
				_ = l.Close()
			}
			return nil, fmt.Errorf("listen on %s: %w", srv.Addr, err)
		}
		listeners = append(listeners, ln)
	}
	return listeners, nil
}

// newAPIServer builds the control-plane server, speaking HTTP/1.1 for
// browsers and HTTP/2 without TLS for gRPC clients such as the Python SDK.
func newAPIServer(cfg *config.AppConfig, handler http.Handler) *http.Server {
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	return &http.Server{
		Addr:              cfg.API.Address,
		Handler:           handler,
		ReadHeaderTimeout: cfg.API.ReadHeaderTimeout,
		IdleTimeout:       cfg.API.IdleTimeout,
		Protocols:         &protocols,
	}
}

// newModelProxyServer builds the model proxy's server; its clients are
// guest actor nodes, so every read is bounded and no CORS applies.
func newModelProxyServer(cfg *config.AppConfig, modelProxy http.Handler) *http.Server {
	mp := cfg.Observer.ModelProxy
	return &http.Server{
		Addr:              mp.Listen,
		Handler:           modelProxy,
		ReadHeaderTimeout: mp.ReadHeaderTimeout,
		ReadTimeout:       mp.ReadTimeout,
		IdleTimeout:       mp.IdleTimeout,
	}
}

// serverHandler is the handler chain: CORS around the mux and, while the
// GitHub integration is active, the exposure policy outermost, so it judges
// every request, preflights included.
func serverHandler(cfg *config.AppConfig, mux http.Handler, policy *api.OriginPolicy) http.Handler {
	h := withCORS(cfg.API.CORSOrigin, mux)
	if policy != nil {
		h = policy.Wrap(h)
	}
	return h
}

// withCORS lets the configured browser origin call the API cross-origin;
// an empty origin disables it.
func withCORS(origin string, next http.Handler) http.Handler {
	if origin == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Connect-Protocol-Version, Connect-Timeout-Ms")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
