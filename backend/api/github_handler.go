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
		return nil, githubError(err)
	}
	res := connect.NewResponse(&heraclesv1.GetSessionResponse{
		Session:   toProtoGitHubSession(opened.Snapshot),
		CsrfToken: opened.CSRFToken,
	})
	setSessionCookie(res.Header(), req.Header(), opened.NewCookie)
	return res, nil
}

// StartAuthorization starts, or joins, the session's device-flow attempt.
func (h *GitHubHandler) StartAuthorization(ctx context.Context, req *connect.Request[heraclesv1.StartAuthorizationRequest]) (*connect.Response[heraclesv1.StartAuthorizationResponse], error) {
	started, err := h.svc.StartAuthorization(sessionCookies(req.Header()), req.Header().Get(CSRFHeader))
	if err != nil {
		return nil, githubError(err)
	}
	res := connect.NewResponse(&heraclesv1.StartAuthorizationResponse{
		Session:   toProtoGitHubSession(started.Snapshot),
		CsrfToken: started.CSRFToken,
	})
	setSessionCookie(res.Header(), req.Header(), started.NewCookie)
	logging.FromContext(ctx, h.logger).Info("github authorization started or joined", "attempt_id", started.Snapshot.Attempt.ID)
	return res, nil
}

// CancelAuthorization cancels the session's attempt in progress.
func (h *GitHubHandler) CancelAuthorization(ctx context.Context, req *connect.Request[heraclesv1.CancelAuthorizationRequest]) (*connect.Response[heraclesv1.CancelAuthorizationResponse], error) {
	snap, err := h.svc.CancelAuthorization(sessionCookies(req.Header()), req.Header().Get(CSRFHeader))
	if err != nil {
		return nil, githubError(err)
	}
	if att := snap.Attempt; att != nil && att.Status == githubauth.AttemptCancelled {
		logging.FromContext(ctx, h.logger).Info("github authorization cancelled", "attempt_id", att.ID)
	}
	return connect.NewResponse(&heraclesv1.CancelAuthorizationResponse{Session: toProtoGitHubSession(snap)}), nil
}

// Logout disconnects the account locally.
func (h *GitHubHandler) Logout(ctx context.Context, req *connect.Request[heraclesv1.LogoutRequest]) (*connect.Response[heraclesv1.LogoutResponse], error) {
	snap, err := h.svc.Logout(sessionCookies(req.Header()), req.Header().Get(CSRFHeader))
	if err != nil {
		return nil, githubError(err)
	}
	logging.FromContext(ctx, h.logger).Info("github account logged out")
	return connect.NewResponse(&heraclesv1.LogoutResponse{Session: toProtoGitHubSession(snap)}), nil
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
// request's origin -- already validated by the origin policy -- is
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
var githubErrors = refusals[heraclesv1.GitHubErrorReason]{
	{githubauth.ErrIntegrationDisabled, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_INTEGRATION_DISABLED},
	{githubauth.ErrInsecureConfiguration, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_INSECURE_CONFIGURATION},
	{githubauth.ErrSessionRequired, connect.CodeUnauthenticated, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_SESSION_REQUIRED},
	{githubauth.ErrSessionRotated, connect.CodeAborted, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_SESSION_ROTATED},
	{githubauth.ErrCSRFInvalid, connect.CodePermissionDenied, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_CSRF_INVALID},
	{githubauth.ErrSessionLimit, connect.CodeResourceExhausted, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_SESSION_LIMIT},
	{githubauth.ErrAlreadyAuthorized, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_ALREADY_AUTHORIZED},
	{githubauth.ErrNotAuthorized, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_NOT_AUTHORIZED},
	{githubauth.ErrReauthorizationRequired, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_REAUTHORIZATION_REQUIRED},
	{githubauth.ErrProviderConfiguration, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_PROVIDER_CONFIGURATION},
	{githubauth.ErrProviderRejected, connect.CodeFailedPrecondition, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_PROVIDER_REJECTED},
	{githubauth.ErrRateLimited, connect.CodeResourceExhausted, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_RATE_LIMITED},
	{githubauth.ErrInvalidProviderResponse, connect.CodeUnavailable, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_INVALID_PROVIDER_RESPONSE},
	{githubauth.ErrProviderUnavailable, connect.CodeUnavailable, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_PROVIDER_UNAVAILABLE},
	{githubauth.ErrForbidden, connect.CodePermissionDenied, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_FORBIDDEN},
}

// githubReason is the wire reason of a service error, or UNSPECIFIED.
func githubReason(err error) heraclesv1.GitHubErrorReason {
	_, reason, _ := githubErrors.find(err)
	return reason
}

// gitHubAuthError returns the Connect error of a githubauth refusal, with
// its GitHubError detail, or nil for any other error. The version-control
// handler shares it, so a remote operation's session refusal reads exactly
// like GitHubService's.
func gitHubAuthError(err error) *connect.Error {
	code, reason, ok := githubErrors.find(err)
	if !ok {
		return nil
	}
	return detailedError(code, err, &heraclesv1.GitHubError{Reason: reason})
}

// retryAfterSeconds is a rate limit's wait in whole seconds, rounded up so that a
// client never comes back early, 0 for any other error.
func retryAfterSeconds(err error) int64 {
	var rl *githubauth.RateLimitedError
	if !errors.As(err, &rl) {
		return 0
	}
	return int64((rl.RetryAfter + time.Second - 1) / time.Second)
}

// githubError converts a failed call's error.
func githubError(err error) error {
	if cerr := gitHubAuthError(err); cerr != nil {
		return cerr
	}
	return commonError(err)
}

// toProtoGitHubSession converts a snapshot. Nothing in a snapshot is a
// credential.
func toProtoGitHubSession(s githubauth.Snapshot) *heraclesv1.GitHubSession {
	out := &heraclesv1.GitHubSession{
		Epoch:        s.Epoch,
		StateVersion: s.Version,
		Integration: &heraclesv1.GitHubIntegration{
			State:             integrationStateToProto[s.Integration.State],
			Problems:          s.Integration.Problems,
			AuthorizationsUrl: s.Integration.AuthorizationsURL,
			InstallationUrl:   s.Integration.InstallationURL,
		},
		Status:                authStatusToProto[s.Status],
		Attempt:               toProtoGitHubAttempt(s.Attempt),
		AuthorizedAt:          optionalTimestamp(s.AuthorizedAt),
		SessionExpiresAt:      optionalTimestamp(s.SessionExpiresAt),
		SessionPollIntervalMs: githubauth.SessionPollInterval.Milliseconds(),
		AttemptPollIntervalMs: githubauth.AttemptPollInterval.Milliseconds(),
	}
	if s.Account != nil {
		out.Account = &heraclesv1.GitHubAccount{
			Login:      s.Account.Login,
			Name:       s.Account.Name,
			ProfileUrl: s.Account.ProfileURL,
		}
	}
	return out
}

// toProtoGitHubAttempt converts an attempt; nil stays nil.
func toProtoGitHubAttempt(a *githubauth.Attempt) *heraclesv1.GitHubAuthorizationAttempt {
	if a == nil {
		return nil
	}
	return &heraclesv1.GitHubAuthorizationAttempt{
		AttemptId:         a.ID,
		Status:            attemptStatusToProto[a.Status],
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

// integrationStateToProto maps integration states.
var integrationStateToProto = map[githubauth.IntegrationState]heraclesv1.GitHubIntegrationState{
	githubauth.IntegrationDisabled:    heraclesv1.GitHubIntegrationState_GIT_HUB_INTEGRATION_STATE_DISABLED,
	githubauth.IntegrationUnavailable: heraclesv1.GitHubIntegrationState_GIT_HUB_INTEGRATION_STATE_UNAVAILABLE,
	githubauth.IntegrationReady:       heraclesv1.GitHubIntegrationState_GIT_HUB_INTEGRATION_STATE_READY,
}

// authStatusToProto maps authorization states.
var authStatusToProto = map[githubauth.AuthStatus]heraclesv1.GitHubAuthStatus{
	githubauth.StatusUnauthenticated:         heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_UNAUTHENTICATED,
	githubauth.StatusAuthorizing:             heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_AUTHORIZING,
	githubauth.StatusAuthorized:              heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_AUTHORIZED,
	githubauth.StatusReauthorizationRequired: heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_REAUTHORIZATION_REQUIRED,
}

// attemptStatusToProto maps attempt statuses.
var attemptStatusToProto = map[githubauth.AttemptStatus]heraclesv1.GitHubAttemptStatus{
	githubauth.AttemptRequestingCode: heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_REQUESTING_CODE,
	githubauth.AttemptAwaitingUser:   heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_AWAITING_USER,
	githubauth.AttemptVerifying:      heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_VERIFYING,
	githubauth.AttemptAuthorized:     heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_AUTHORIZED,
	githubauth.AttemptDenied:         heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_DENIED,
	githubauth.AttemptExpired:        heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_EXPIRED,
	githubauth.AttemptCancelled:      heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_CANCELLED,
	githubauth.AttemptFailed:         heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_FAILED,
}
