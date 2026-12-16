package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"heracles/backend/logging"
	"heracles/backend/orchestration/githubauth"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// The session contract's wire names (github.proto).
const (
	// SessionCookieName is the cookie that carries the opaque session id.
	SessionCookieName = "heracles_session"
	// CSRFHeader carries the session's CSRF token on state-changing calls.
	CSRFHeader = "X-Heracles-CSRF"
)

// GitHubHandler serves GitHubService over a githubauth.Service: it reads
// the session cookie and the CSRF header, sets the cookie the service
// issues (host-only, HttpOnly, SameSite=Strict, Secure for an https
// origin), and converts results and refusals. It holds no state; the
// identity of every call comes only from the cookie.
type GitHubHandler struct {
	svc    *githubauth.Service
	logger *slog.Logger
}

// NewGitHubHandler builds the handler over svc.
func NewGitHubHandler(svc *githubauth.Service, logger *slog.Logger) *GitHubHandler {
	return &GitHubHandler{svc: svc, logger: logging.WithComponent(logger, "api")}
}

// GitHubHandler implements the generated Connect server interface.
var _ heraclesv1connect.GitHubServiceHandler = (*GitHubHandler)(nil)

// GetSession resumes or creates the session.
func (h *GitHubHandler) GetSession(_ context.Context, req *connect.Request[heraclesv1.GetSessionRequest]) (*connect.Response[heraclesv1.GetSessionResponse], error) {
	opened, err := h.svc.OpenSession(sessionCookies(req.Header()))
	if err != nil {
		return nil, githubError(err, "", req.Header())
	}
	res := connect.NewResponse(&heraclesv1.GetSessionResponse{
		Session:              toProtoGitHubSession(opened.Snapshot),
		CsrfToken:            opened.CSRFToken,
		PreviousSessionEnded: opened.PreviousEnded,
	})
	setSessionCookie(res.Header(), req.Header(), opened.NewCookie)
	return res, nil
}

// StartAuthorization starts, or joins, the session's device-flow attempt.
func (h *GitHubHandler) StartAuthorization(ctx context.Context, req *connect.Request[heraclesv1.StartAuthorizationRequest]) (*connect.Response[heraclesv1.StartAuthorizationResponse], error) {
	started, err := h.svc.StartAuthorization(ctx, sessionCookies(req.Header()), req.Header().Get(CSRFHeader))
	if err != nil {
		return nil, githubError(err, started.NewCookie, req.Header())
	}
	res := connect.NewResponse(&heraclesv1.StartAuthorizationResponse{
		Session:   toProtoGitHubSession(started.Snapshot),
		Attempt:   toProtoGitHubAttempt(&started.Attempt),
		CsrfToken: started.CSRFToken,
	})
	setSessionCookie(res.Header(), req.Header(), started.NewCookie)
	logging.FromContext(ctx, h.logger).Info("github authorization started", "attempt_id", started.Attempt.ID)
	return res, nil
}

// GetAuthorization reports one of the session's attempts.
func (h *GitHubHandler) GetAuthorization(_ context.Context, req *connect.Request[heraclesv1.GetAuthorizationRequest]) (*connect.Response[heraclesv1.GetAuthorizationResponse], error) {
	att, snap, err := h.svc.GetAuthorization(sessionCookies(req.Header()), req.Msg.GetAttemptId())
	if err != nil {
		return nil, githubError(err, "", req.Header())
	}
	return connect.NewResponse(&heraclesv1.GetAuthorizationResponse{
		Session: toProtoGitHubSession(snap),
		Attempt: toProtoGitHubAttempt(&att),
	}), nil
}

// CancelAuthorization cancels the session's attempt in progress.
func (h *GitHubHandler) CancelAuthorization(ctx context.Context, req *connect.Request[heraclesv1.CancelAuthorizationRequest]) (*connect.Response[heraclesv1.CancelAuthorizationResponse], error) {
	snap, err := h.svc.CancelAuthorization(sessionCookies(req.Header()), req.Header().Get(CSRFHeader), req.Msg.GetAttemptId())
	if err != nil {
		return nil, githubError(err, "", req.Header())
	}
	logging.FromContext(ctx, h.logger).Info("github authorization cancelled", "attempt_id", req.Msg.GetAttemptId())
	return connect.NewResponse(&heraclesv1.CancelAuthorizationResponse{Session: toProtoGitHubSession(snap)}), nil
}

// Logout disconnects the account locally.
func (h *GitHubHandler) Logout(ctx context.Context, req *connect.Request[heraclesv1.LogoutRequest]) (*connect.Response[heraclesv1.LogoutResponse], error) {
	snap, err := h.svc.Logout(sessionCookies(req.Header()), req.Header().Get(CSRFHeader))
	if err != nil {
		return nil, githubError(err, "", req.Header())
	}
	logging.FromContext(ctx, h.logger).Info("github account logged out")
	return connect.NewResponse(&heraclesv1.LogoutResponse{Session: toProtoGitHubSession(snap)}), nil
}

// VerifyAccount re-reads the connected user from GitHub.
func (h *GitHubHandler) VerifyAccount(ctx context.Context, req *connect.Request[heraclesv1.VerifyAccountRequest]) (*connect.Response[heraclesv1.VerifyAccountResponse], error) {
	snap, err := h.svc.VerifyAccount(ctx, sessionCookies(req.Header()), req.Header().Get(CSRFHeader))
	if err != nil {
		return nil, githubError(err, "", req.Header())
	}
	return connect.NewResponse(&heraclesv1.VerifyAccountResponse{Session: toProtoGitHubSession(snap)}), nil
}

// sessionCookies returns every heracles_session value the request carries:
// the service tries each, so a stray cookie with a narrower path cannot hide
// the real one.
func sessionCookies(h http.Header) []string {
	req := http.Request{Header: h}
	var values []string
	for _, c := range req.Cookies() {
		if c.Name == SessionCookieName {
			values = append(values, c.Value)
		}
	}
	return values
}

// setSessionCookie sets the session cookie when value is a new one: host
// only (no Domain), whole site, HttpOnly, SameSite=Strict, no expiry (it
// lasts as long as the backend keeps the session), and Secure when the
// request's origin -- already validated by the exposure policy -- is
// https.
func setSessionCookie(dst, request http.Header, value string) {
	if value == "" {
		return
	}
	// #nosec G124 -- Secure is set exactly when the validated origin is
	// https; the personal local installation model deliberately allows http
	// on loopback, where a Secure cookie would never be sent back. HttpOnly
	// and SameSite=Strict are always set.
	c := &http.Cookie{
		Name:     SessionCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   strings.HasPrefix(strings.ToLower(request.Get("Origin")), "https://"),
	}
	dst.Add("Set-Cookie", c.String())
}

// githubErrors maps each service refusal to its Connect code and reason.
var githubErrors = []struct {
	err    error
	code   connect.Code
	reason heraclesv1.GitHubErrorReason
}{
	{githubauth.ErrIntegrationDisabled, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_INTEGRATION_DISABLED},
	{githubauth.ErrInsecureConfiguration, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_INSECURE_CONFIGURATION},
	{githubauth.ErrSessionRequired, connect.CodeUnauthenticated, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_SESSION_REQUIRED},
	{githubauth.ErrSessionRotated, connect.CodeAborted, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_SESSION_ROTATED},
	{githubauth.ErrCSRFInvalid, connect.CodePermissionDenied, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_CSRF_INVALID},
	{githubauth.ErrSessionLimit, connect.CodeResourceExhausted, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_SESSION_LIMIT},
	{githubauth.ErrAttemptNotFound, connect.CodeNotFound, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_ATTEMPT_NOT_FOUND},
	{githubauth.ErrAlreadyAuthorized, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_ALREADY_AUTHORIZED},
	{githubauth.ErrNotAuthorized, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_NOT_AUTHORIZED},
	{githubauth.ErrReauthorizationRequired, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_REAUTHORIZATION_REQUIRED},
	{githubauth.ErrCancelled, connect.CodeCanceled, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_CANCELLED},
	{githubauth.ErrExpired, connect.CodeDeadlineExceeded, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_EXPIRED},
	{githubauth.ErrDenied, connect.CodePermissionDenied, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_DENIED},
	{githubauth.ErrProviderConfiguration, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_PROVIDER_CONFIGURATION},
	{githubauth.ErrProviderRejected, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_PROVIDER_REJECTED},
	{githubauth.ErrRateLimited, connect.CodeResourceExhausted, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_RATE_LIMITED},
	{githubauth.ErrInvalidProviderResponse, connect.CodeUnavailable, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_INVALID_PROVIDER_RESPONSE},
	{githubauth.ErrProviderUnavailable, connect.CodeUnavailable, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_PROVIDER_UNAVAILABLE},
	{githubauth.ErrForbidden, connect.CodePermissionDenied, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_FORBIDDEN},
	{githubauth.ErrIdentityMismatch, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_IDENTITY_MISMATCH},
}

// githubReason is the wire reason of a service error, or UNSPECIFIED.
func githubReason(err error) heraclesv1.GitHubErrorReason {
	for _, c := range githubErrors {
		if errors.Is(err, c.err) {
			return c.reason
		}
	}
	return heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_UNSPECIFIED
}

// gitHubAuthError returns the Connect error of a githubauth refusal, with
// its GitHubError detail, or nil for any other error. The version-control
// handler shares it, so a remote operation's session refusal reads exactly
// like GitHubService's.
func gitHubAuthError(err error) *connect.Error {
	for _, c := range githubErrors {
		if errors.Is(err, c.err) {
			cerr := connect.NewError(c.code, err)
			addGitHubDetail(cerr, err)
			return cerr
		}
	}
	return nil
}

// addGitHubDetail attaches err's GitHubError detail to cerr.
func addGitHubDetail(cerr *connect.Error, err error) {
	if detail, detailErr := connect.NewErrorDetail(&heraclesv1.GitHubError{Reason: githubReason(err), RetryAfterSeconds: retryAfterSeconds(err)}); detailErr == nil {
		cerr.AddDetail(detail)
	}
}

// retryAfterSeconds is a rate limit's wait in whole seconds, rounded up.
func retryAfterSeconds(err error) int64 {
	var rl *githubauth.RateLimitedError
	if !errors.As(err, &rl) {
		return 0
	}
	return int64((rl.RetryAfter + time.Second - 1) / time.Second)
}

// githubError converts a refusal: its code and GitHubError detail, and the
// new session cookie when the call rotated it before failing.
func githubError(err error, cookie string, request http.Header) error {
	cerr := contextError(err)
	if cerr == nil {
		if cerr = gitHubAuthError(err); cerr == nil {
			cerr = connect.NewError(connect.CodeInternal, err)
			addGitHubDetail(cerr, err)
		}
	}
	setSessionCookie(cerr.Meta(), request, cookie)
	return cerr
}

// toProtoGitHubSession converts a snapshot. Nothing in a snapshot is a
// credential.
func toProtoGitHubSession(s githubauth.Snapshot) *heraclesv1.GitHubSession {
	out := &heraclesv1.GitHubSession{
		Epoch:        s.Epoch,
		StateVersion: s.Version,
		Integration: &heraclesv1.GitHubIntegration{
			State:             toProtoIntegrationState(s.Integration.State),
			Problems:          s.Integration.Problems,
			AuthorizationsUrl: s.Integration.AuthorizationsURL,
			InstallationUrl:   s.Integration.InstallationURL,
		},
		Status:                toProtoAuthStatus(s.Status),
		Attempt:               toProtoGitHubAttempt(s.Attempt),
		AuthorizedAt:          optionalTimestamp(s.AuthorizedAt),
		ReauthorizationReason: githubReason(s.ReauthReason),
		SessionExpiresAt:      optionalTimestamp(s.SessionExpiresAt),
		SessionPollIntervalMs: s.SessionPollInterval.Milliseconds(),
		AttemptPollIntervalMs: s.AttemptPollInterval.Milliseconds(),
	}
	if s.Account != nil {
		out.Account = &heraclesv1.GitHubAccount{
			Id:         s.Account.ID,
			Login:      s.Account.Login,
			Name:       s.Account.Name,
			ProfileUrl: s.Account.ProfileURL,
			VerifiedAt: optionalTimestamp(s.Account.VerifiedAt),
		}
	}
	return out
}

// toProtoGitHubAttempt converts an attempt; nil stays nil.
func toProtoGitHubAttempt(a *githubauth.Attempt) *heraclesv1.GitHubAuthorizationAttempt {
	if a == nil || a.ID == "" {
		return nil
	}
	return &heraclesv1.GitHubAuthorizationAttempt{
		AttemptId:         a.ID,
		Status:            toProtoAttemptStatus(a.Status),
		UserCode:          a.UserCode,
		VerificationUri:   a.VerificationURI,
		ExpiresAt:         optionalTimestamp(a.ExpiresAt),
		Failure:           githubReason(a.Failure),
		Retrying:          a.Retrying,
		RetryAfterSeconds: retryAfterSeconds(a.Failure),
	}
}

// optionalTimestamp converts a time, leaving the zero time unset.
func optionalTimestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

// toProtoIntegrationState converts an integration state.
func toProtoIntegrationState(s githubauth.IntegrationState) heraclesv1.GitHubIntegrationState {
	switch s {
	case githubauth.IntegrationDisabled:
		return heraclesv1.GitHubIntegrationState_GIT_HUB_INTEGRATION_STATE_DISABLED
	case githubauth.IntegrationUnavailable:
		return heraclesv1.GitHubIntegrationState_GIT_HUB_INTEGRATION_STATE_UNAVAILABLE
	case githubauth.IntegrationReady:
		return heraclesv1.GitHubIntegrationState_GIT_HUB_INTEGRATION_STATE_READY
	}
	return heraclesv1.GitHubIntegrationState_GIT_HUB_INTEGRATION_STATE_UNSPECIFIED
}

// toProtoAuthStatus converts an authorization state.
func toProtoAuthStatus(s githubauth.AuthStatus) heraclesv1.GitHubAuthStatus {
	switch s {
	case githubauth.StatusUnauthenticated:
		return heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_UNAUTHENTICATED
	case githubauth.StatusAuthorizing:
		return heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_AUTHORIZING
	case githubauth.StatusAuthorized:
		return heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_AUTHORIZED
	case githubauth.StatusReauthorizationRequired:
		return heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_REAUTHORIZATION_REQUIRED
	}
	return heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_UNSPECIFIED
}

// toProtoAttemptStatus converts an attempt status.
func toProtoAttemptStatus(s githubauth.AttemptStatus) heraclesv1.GitHubAttemptStatus {
	switch s {
	case githubauth.AttemptRequestingCode:
		return heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_REQUESTING_CODE
	case githubauth.AttemptAwaitingUser:
		return heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_AWAITING_USER
	case githubauth.AttemptVerifying:
		return heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_VERIFYING
	case githubauth.AttemptAuthorized:
		return heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_AUTHORIZED
	case githubauth.AttemptDenied:
		return heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_DENIED
	case githubauth.AttemptExpired:
		return heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_EXPIRED
	case githubauth.AttemptCancelled:
		return heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_CANCELLED
	case githubauth.AttemptFailed:
		return heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_FAILED
	}
	return heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_UNSPECIFIED
}
