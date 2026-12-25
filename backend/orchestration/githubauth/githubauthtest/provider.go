package githubauthtest

import (
	"context"
	"sync"
	"time"

	domain "heracles/backend/domain/github"
)

// Methods of the Provider, as named in Call and Count.
const (
	MethodDeviceCode = "RequestDeviceCode"
	MethodPoll       = "PollAccessToken"
	MethodRefresh    = "RefreshAccessToken"
	MethodUser       = "AuthenticatedUser"
)

// Fixed values the default scripts return. The two token constants are
// fixed test fixtures, never real credentials.
const (
	DeviceCode   = "device-code-0001"
	UserCode     = "ABCD-1234"
	AccessToken  = "ghu_access_0001"  // #nosec G101 -- a test fixture, not a real credential.
	RefreshToken = "ghr_refresh_0001" // #nosec G101 -- a test fixture, not a real credential.
	UserLogin    = "octocat"
)

// DefaultDeviceAuthorization is what RequestDeviceCode returns by default.
func DefaultDeviceAuthorization() domain.DeviceAuthorization {
	return domain.DeviceAuthorization{
		DeviceCode: DeviceCode,
		UserCode:   UserCode,
		ExpiresIn:  15 * time.Minute,
		Interval:   5 * time.Second,
	}
}

// DefaultUser is what AuthenticatedUser returns by default.
func DefaultUser() domain.User {
	return domain.User{Login: UserLogin, Name: "The Octocat", ProfileURL: "https://github.com/" + UserLogin}
}

// Provider is a domain/github.Provider whose every call runs the script the
// test set for its method, is counted, and is announced on that method's
// channel (buffered) with its argument, so a test can wait for a call
// instead of sleeping.
type Provider struct {
	mu      sync.Mutex
	scripts map[string]func(ctx context.Context, arg string) (any, error)
	counts  map[string]int
	calls   map[string]chan string
}

// callBuffer bounds the announcements a test may leave unread.
const callBuffer = 1024

// NewProvider returns a Provider with the default scripts: a device code,
// polls answering authorization_pending, refreshes failing as unavailable,
// and DefaultUser.
func NewProvider() *Provider {
	p := &Provider{scripts: map[string]func(context.Context, string) (any, error){}, counts: map[string]int{}, calls: map[string]chan string{}}
	for _, m := range []string{MethodDeviceCode, MethodPoll, MethodRefresh, MethodUser} {
		p.calls[m] = make(chan string, callBuffer)
	}
	p.OnDeviceCode(func(context.Context) (domain.DeviceAuthorization, error) { return DefaultDeviceAuthorization(), nil })
	p.OnPoll(func(context.Context, string) (domain.Token, error) {
		return domain.Token{}, domain.ErrAuthorizationPending
	})
	p.OnRefresh(func(context.Context, string) (domain.Token, error) { return domain.Token{}, domain.ErrUnavailable })
	p.OnUser(func(context.Context, string) (domain.User, error) { return DefaultUser(), nil })
	return p
}

// OnDeviceCode scripts RequestDeviceCode.
func (p *Provider) OnDeviceCode(f func(ctx context.Context) (domain.DeviceAuthorization, error)) {
	p.set(MethodDeviceCode, func(ctx context.Context, _ string) (any, error) { return f(ctx) })
}

// OnPoll scripts PollAccessToken.
func (p *Provider) OnPoll(f func(ctx context.Context, deviceCode string) (domain.Token, error)) {
	p.set(MethodPoll, func(ctx context.Context, arg string) (any, error) { return f(ctx, arg) })
}

// OnRefresh scripts RefreshAccessToken.
func (p *Provider) OnRefresh(f func(ctx context.Context, refreshToken string) (domain.Token, error)) {
	p.set(MethodRefresh, func(ctx context.Context, arg string) (any, error) { return f(ctx, arg) })
}

// OnUser scripts AuthenticatedUser.
func (p *Provider) OnUser(f func(ctx context.Context, accessToken string) (domain.User, error)) {
	p.set(MethodUser, func(ctx context.Context, arg string) (any, error) { return f(ctx, arg) })
}

// set replaces a method's script.
func (p *Provider) set(method string, f func(context.Context, string) (any, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.scripts[method] = f
}

// call counts and announces a call, then runs its script.
func (p *Provider) call(ctx context.Context, method, arg string) (any, error) {
	p.mu.Lock()
	p.counts[method]++
	f := p.scripts[method]
	p.mu.Unlock()
	p.calls[method] <- arg
	return f(ctx, arg)
}

// Count is how many times method was called.
func (p *Provider) Count(method string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.counts[method]
}

// WaitCall waits for the next announced call of method and returns its
// argument; false when ctx ends first.
func (p *Provider) WaitCall(ctx context.Context, method string) (string, bool) {
	select {
	case arg := <-p.calls[method]:
		return arg, true
	case <-ctx.Done():
		return "", false
	}
}

// RequestDeviceCode implements domain/github.Provider.
func (p *Provider) RequestDeviceCode(ctx context.Context) (domain.DeviceAuthorization, error) {
	v, err := p.call(ctx, MethodDeviceCode, "")
	da, _ := v.(domain.DeviceAuthorization)
	return da, err
}

// PollAccessToken implements domain/github.Provider.
func (p *Provider) PollAccessToken(ctx context.Context, deviceCode string) (domain.Token, error) {
	v, err := p.call(ctx, MethodPoll, deviceCode)
	tok, _ := v.(domain.Token)
	return tok, err
}

// RefreshAccessToken implements domain/github.Provider.
func (p *Provider) RefreshAccessToken(ctx context.Context, refreshToken string) (domain.Token, error) {
	v, err := p.call(ctx, MethodRefresh, refreshToken)
	tok, _ := v.(domain.Token)
	return tok, err
}

// AuthenticatedUser implements domain/github.Provider.
func (p *Provider) AuthenticatedUser(ctx context.Context, accessToken string) (domain.User, error) {
	v, err := p.call(ctx, MethodUser, accessToken)
	u, _ := v.(domain.User)
	return u, err
}

// Domain values re-exported so a test of a layer that may not import the
// domain (the API) can script the Provider.
type (
	// Token is a scripted token pair.
	Token = domain.Token
	// DeviceAuthorization is a scripted device code.
	DeviceAuthorization = domain.DeviceAuthorization
	// RateLimitError is a scripted rate limit.
	RateLimitError = domain.RateLimitError
)

// Scripted provider errors.
var (
	ErrAuthorizationPending = domain.ErrAuthorizationPending
	ErrUnavailable          = domain.ErrUnavailable
	ErrUnauthorized         = domain.ErrUnauthorized
)
