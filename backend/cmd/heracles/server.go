package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"heracles/backend/config"
	"heracles/backend/logging"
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

// url is where a browser on this host reaches the API: its bound address, or
// the loopback one of a server bound to every interface.
func (l *listening) url() string {
	addr := l.listeners[0].Addr().(*net.TCPAddr)
	ip := addr.IP
	if ip.IsUnspecified() {
		ip = net.IPv4(127, 0, 0, 1)
	}
	return "http://" + net.JoinHostPort(ip.String(), strconv.Itoa(addr.Port))
}

// Close stops every server at once, one that never served included. Nothing is
// left to drain when it runs: the API server has shut down, and the model
// proxy's callers are gone with their scenarios.
func (l *listening) Close() {
	for i, srv := range l.servers {
		_ = srv.Close()
		_ = l.listeners[i].Close()
	}
}

// serve runs the bound servers until ctx ends or one fails, then calls release,
// which ends what would hold a request open, and lets the API's unary requests
// drain within api.shutdown_timeout. The model proxy still answers when it returns, for the
// actors of the scenarios to tear down; listening.Close ends it. It logs on
// ctx's logger.
func serve(ctx context.Context, cfg *config.AppConfig, l *listening, release func()) error {
	logger := logging.FromContext(ctx, nil)
	logListeners(logger, cfg, l.listeners)

	// Run every server; the first failure, or the signal, ends the wait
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

	release()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.API.ShutdownTimeout)
	defer cancel()
	err := l.servers[0].Shutdown(shutdownCtx)
	logger.Info("control plane stopped", "cause", context.Cause(ctx))
	return errors.Join(failure, err)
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

const (
	// readHeaderTimeout is how long a client may take to send its request headers.
	readHeaderTimeout = 5 * time.Second
	// readTimeout bounds the reading of a whole request to the model proxy.
	readTimeout = 30 * time.Second
	// idleTimeout closes a keep-alive connection idle this long.
	idleTimeout = 2 * time.Minute
)

// newAPIServer builds the control-plane server, speaking HTTP/1.1 for
// browsers and HTTP/2 without TLS for gRPC clients such as the Python SDK.
func newAPIServer(cfg *config.AppConfig, handler http.Handler) *http.Server {
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	return &http.Server{
		Addr:              cfg.API.Address,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		Protocols:         &protocols,
	}
}

// newModelProxyServer builds the model proxy's server; its clients are
// guest actor nodes, so every read is bounded.
func newModelProxyServer(cfg *config.AppConfig, modelProxy http.Handler) *http.Server {
	return &http.Server{
		Addr:              cfg.Observer.ModelProxy.Listen,
		Handler:           modelProxy,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
	}
}
