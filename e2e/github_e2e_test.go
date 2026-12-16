//go:build e2e

package e2e

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/coder/websocket"

	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"heracles/e2e/harness"
)

// githubReason returns err's code and its GitHubError reason, UNSPECIFIED
// when it carries none.
func githubReason(t *testing.T, err error) (connect.Code, heraclesv1.GitHubErrorReason) {
	t.Helper()
	return connect.CodeOf(err), errorDetail[*heraclesv1.GitHubError](t, err).GetReason()
}

// rawReply is what rawPost read of a response.
type rawReply struct {
	status  int
	header  http.Header
	cookies []*http.Cookie
	body    string
}

// rawPost sends a JSON POST to one RPC with the given Host and headers and
// returns the response read whole, for forging provenance a Connect client
// cannot.
func rawPost(t *testing.T, target, host string, headers map[string]string) rawReply {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, target, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if host != "" {
		req.Host = host
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("raw POST %s: %v", target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("raw POST %s: read body: %v", target, err)
	}
	return rawReply{status: resp.StatusCode, header: resp.Header, cookies: resp.Cookies(), body: string(body)}
}

// TestGitHubSessionAndExposureAgainstTheBinary checks, with the integration
// enabled, what does not reach GitHub: the session cookie and CSRF contract,
// and the provenance policy on Connect RPCs and both WebSocket endpoints.
// The device flow needs a real GitHub App and is not covered here.
func TestGitHubSessionAndExposureAgainstTheBinary(t *testing.T) {
	srv := harness.Start(t, harness.WithGitHub())

	// A browser profile: a cookie jar carries the session cookie the
	// backend sets, same origin as the server so the policy admits it.
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	github := heraclesv1connect.NewGitHubServiceClient(client, srv.BaseURL)

	// GetSession is the bootstrap: ready integration, a CSRF token, and a
	// session cookie. It never reaches GitHub.
	res, err := github.GetSession(context.Background(), connect.NewRequest(&heraclesv1.GetSessionRequest{}))
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if res.Msg.GetSession().GetIntegration().GetState() != heraclesv1.GitHubIntegrationState_GIT_HUB_INTEGRATION_STATE_READY {
		t.Fatalf("integration = %v, want ready", res.Msg.GetSession().GetIntegration().GetState())
	}
	csrf := res.Msg.GetCsrfToken()
	if csrf == "" {
		t.Fatal("no CSRF token returned")
	}
	if res.Msg.GetSession().GetSessionPollIntervalMs() == 0 {
		t.Fatal("no poll interval served to the tab")
	}

	// The cookie is set host-only, HttpOnly, and not cacheable. A raw read
	// shows the attributes a Connect response hides.
	raw := rawPost(t, srv.BaseURL+"/heracles.v1.GitHubService/GetSession", "", map[string]string{"Origin": srv.BaseURL})
	if raw.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", raw.header.Get("Cache-Control"))
	}
	var sessionCookie *http.Cookie
	for _, c := range raw.cookies {
		if c.Name == "heracles_session" {
			sessionCookie = c
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteStrictMode || sessionCookie.Path != "/" || sessionCookie.Domain != "" {
		t.Fatalf("session cookie = %+v", sessionCookie)
	}

	// A state-changing call without the CSRF token is refused before any
	// GitHub traffic.
	_, err = github.StartAuthorization(context.Background(), connect.NewRequest(&heraclesv1.StartAuthorizationRequest{}))
	if code, reason := githubReason(t, err); code != connect.CodePermissionDenied || reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_CSRF_INVALID {
		t.Fatalf("StartAuthorization without CSRF = %v %v", code, reason)
	}

	// The provenance policy guards the whole server once the integration is
	// active: a hostile Origin and an unexpected Host are refused on a
	// privileged RPC and on the GitHub one, with HTTP 403, before anything
	// runs. X-Forwarded-Host is never read: it can neither vouch for an
	// unexpected Host nor get a request with the real Host refused.
	controlURL := srv.BaseURL + "/heracles.v1.ControlService/List"
	githubURL := srv.BaseURL + "/heracles.v1.GitHubService/GetSession"
	base, err := url.Parse(srv.BaseURL)
	if err != nil {
		t.Fatal(err)
	}
	hostileHost := "evil.example:" + base.Port()
	for _, c := range []struct {
		name, url, host string
		headers         map[string]string
		want            int
	}{
		{"hostile origin on control", controlURL, "", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"hostile origin on github", githubURL, "", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"null origin", controlURL, "", map[string]string{"Origin": "null"}, http.StatusForbidden},
		{"unexpected host", controlURL, hostileHost, nil, http.StatusForbidden},
		{"forwarded host cannot vouch for an unexpected host", controlURL, hostileHost, map[string]string{"X-Forwarded-Host": base.Host}, http.StatusForbidden},
		{"hostile forwarded host is ignored", controlURL, "", map[string]string{"Origin": srv.BaseURL, "X-Forwarded-Host": hostileHost}, http.StatusOK},
	} {
		resp := rawPost(t, c.url, c.host, c.headers)
		if resp.status != c.want {
			t.Fatalf("%s: status %d, want %d (%s)", c.name, resp.status, c.want, resp.body)
		}
	}

	// Both WebSocket endpoints are behind the same policy: a hostile page's
	// handshake is refused with 403, while the server's own page reaches the
	// endpoint, which then answers for the absent scenario itself.
	dial := func(endpoint, origin string) (*websocket.Conn, int, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return dialWS(ctx, endpoint, http.Header{"Origin": {origin}})
	}
	for _, endpoint := range []string{srv.ShellURL("absent", "box"), srv.DisplayURL("absent", "box")} {
		if _, status, err := dial(endpoint, "https://evil.example"); err == nil || status != http.StatusForbidden {
			t.Fatalf("hostile handshake on %s = %d, %v; want 403", endpoint, status, err)
		}
	}
	conn, status, err := dial(srv.ShellURL("absent", "box"), srv.BaseURL)
	if err != nil {
		t.Fatalf("same-origin shell handshake = %d, %v", status, err)
	}
	if f := readShellFrame(t, conn); f.Type != "error" {
		t.Fatalf("shell frame for an absent scenario = %+v, want an error frame from the endpoint", f)
	}
	_ = conn.CloseNow()
	conn, status, err = dial(srv.DisplayURL("absent", "box"), srv.BaseURL)
	if err != nil {
		t.Fatalf("same-origin display handshake = %d, %v", status, err)
	}
	readCtx, cancelRead := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelRead()
	if _, _, err := conn.Read(readCtx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("display read for an absent scenario = %v, want the endpoint's policy-violation close", err)
	}
	_ = conn.CloseNow()

	// A local non-browser client (no Origin, the server's own host) is
	// admitted: the harness's default Connect clients reach List.
	if _, err := srv.Control.List(context.Background(), connect.NewRequest(&heraclesv1.ListRequest{})); err != nil {
		t.Fatalf("local client List: %v", err)
	}
	// A same-origin request is admitted too.
	if ok := rawPost(t, controlURL, "", map[string]string{"Origin": srv.BaseURL}); ok.status != http.StatusOK {
		t.Fatalf("same-origin List = %d", ok.status)
	}
}

// TestGitHubDisabledAgainstTheBinary checks the integration turned off:
// GetSession reports it disabled without a CSRF token, an authorization is
// refused, and no provenance policy runs, so a privileged RPC with any
// Origin still works.
func TestGitHubDisabledAgainstTheBinary(t *testing.T) {
	srv := harness.Start(t)

	res, err := srv.GitHub.GetSession(context.Background(), connect.NewRequest(&heraclesv1.GetSessionRequest{}))
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if res.Msg.GetSession().GetIntegration().GetState() != heraclesv1.GitHubIntegrationState_GIT_HUB_INTEGRATION_STATE_DISABLED {
		t.Fatalf("integration = %v, want disabled", res.Msg.GetSession().GetIntegration().GetState())
	}
	if res.Msg.GetCsrfToken() != "" {
		t.Fatal("a disabled integration returned a CSRF token")
	}
	_, err = srv.GitHub.StartAuthorization(context.Background(), connect.NewRequest(&heraclesv1.StartAuthorizationRequest{}))
	if code, reason := githubReason(t, err); code != connect.CodeFailedPrecondition || reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_INTEGRATION_DISABLED {
		t.Fatalf("StartAuthorization = %v %v", code, reason)
	}

	// No provenance policy: a hostile Origin reaches List as before, since
	// the control plane is unauthenticated and restricted at the network
	// layer, not by this policy, when GitHub is off.
	resp := rawPost(t, srv.BaseURL+"/heracles.v1.ControlService/List", "", map[string]string{"Origin": "https://anywhere.example"})
	if resp.status != http.StatusOK {
		t.Fatalf("List with the integration off = %d, want 200 (policy must be inactive)", resp.status)
	}
}
