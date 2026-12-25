package githubauth

import (
	"context"
	"sync"
)

// Grant is one remote operation's hold on one GitHub authorization of a browser
// session. Its context ends with that authorization, and its tokens are refused
// once a later one of the session replaced it.
type Grant struct {
	svc   *Service
	sess  *session
	phase *authorizedPhase

	// mu guards credVer and rejected; it is a leaf, never held while the
	// service is called.
	mu sync.Mutex
	// credVer is the credential version of the last token handed out.
	credVer uint64
	// rejected counts the 401 answers reported for this grant's tokens.
	rejected int
}

// Authorize grants one remote operation the authorization of the session one
// of cookies names; requireCSRF is set for an operation that changes state.
// It fails with ErrNotAuthorized or ErrReauthorizationRequired when the
// session holds no usable authorization.
func (s *Service) Authorize(cookies []string, csrf string, requireCSRF bool) (*Grant, error) {
	sess, err := s.authenticate(cookies, csrf, requireCSRF)
	if err != nil {
		return nil, err
	}
	defer sess.mu.Unlock()
	ph, ok := sess.phase.(*authorizedPhase)
	if !ok {
		return nil, phaseError(sess)
	}
	return &Grant{svc: s, sess: sess, phase: ph, credVer: ph.credVer}, nil
}

// Context ends when the granted authorization ends.
func (g *Grant) Context() context.Context { return g.phase.ctx }

// Login is the GitHub account the authorization belongs to: the account a
// pull request is created as.
func (g *Grant) Login() string { return g.phase.account.Login }

// Token returns an access token of the granted authorization, refreshed
// through the session's shared refresh when it is about to expire. It fails
// once the authorization ended or was replaced.
func (g *Grant) Token(ctx context.Context) (string, error) {
	return g.token(ctx, 0)
}

// Rejected reports that GitHub answered 401 to the last token handed out.
// The first time it forces one refresh (unless another call already
// replaced the credentials) and returns the new token; the second time it
// drops the credentials and returns ErrReauthorizationRequired.
func (g *Grant) Rejected(ctx context.Context) (string, error) {
	g.mu.Lock()
	g.rejected++
	n, ver := g.rejected, g.credVer
	g.mu.Unlock()
	if n > 1 {
		g.svc.requireReauth(g.sess, g.phase, ver)
		return "", ErrReauthorizationRequired
	}
	return g.token(ctx, ver)
}

// Err reports why the granted authorization no longer holds, nil while it
// does.
func (g *Grant) Err() error {
	g.sess.mu.Lock()
	defer g.sess.mu.Unlock()
	if g.sess.holds(g.phase) {
		return nil
	}
	return phaseError(g.sess)
}

// token is Token, or the forced refresh of Rejected when GitHub refused the
// credentials of version refused (0 for none).
func (g *Grant) token(ctx context.Context, refused uint64) (string, error) {
	tok, ver, err := g.svc.accessToken(ctx, g.sess, g.phase, refused)
	if err != nil {
		return "", err
	}
	g.mu.Lock()
	g.credVer = ver
	g.mu.Unlock()
	return tok, nil
}
