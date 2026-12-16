package deployment

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net"
	"net/http"
	"strings"
	"time"
)

// openplcAPIPort is the OpenPLC runtime's REST API port.
const openplcAPIPort = "8443"

// openplcUsername is the account Heracles creates to drive the runtime; its
// password is fresh per deploy.
const openplcUsername = "heracles"

// openplcHTTPTimeout bounds one request to the runtime's REST API.
const openplcHTTPTimeout = 30 * time.Second

// readOpenPLCProgram reads an openplc node's program archive rel under srcDir.
func readOpenPLCProgram(srcDir, rel string) ([]byte, error) {
	s, err := readScript(srcDir, rel, "openplc")
	if err != nil {
		return nil, err
	}
	return []byte(s), nil
}

// openplcCompilationStatus is the runtime's /api/compilation-status answer.
type openplcCompilationStatus struct {
	Status string   `json:"status"`
	Logs   []string `json:"logs"`
}

// openPLCClient talks to one openplc node's REST API.
type openPLCClient struct {
	http    *http.Client
	baseURL string
}

// newOpenPLCClient builds a client for the runtime at baseURL. It skips
// certificate verification: the runtime serves a self-signed certificate.
func newOpenPLCClient(baseURL string) *openPLCClient {
	transport := &http.Transport{
		// #nosec G402 -- the runtime's own self-signed certificate.
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	return &openPLCClient{
		http:    &http.Client{Transport: transport, Timeout: openplcHTTPTimeout},
		baseURL: baseURL,
	}
}

// waitReady polls the unauthenticated get-users-info until the API answers
// (200, or 404 before any account exists) or timeout elapses.
func (c *openPLCClient) waitReady(ctx context.Context, timeout, interval time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/get-users-info", nil)
		if err != nil {
			return fmt.Errorf("build openplc readiness request: %w", err)
		}
		resp, err := c.http.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < http.StatusMultipleChoices || resp.StatusCode == http.StatusNotFound {
				return nil
			}
			lastErr = fmt.Errorf("runtime returned status %d", resp.StatusCode)
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
	return fmt.Errorf("openplc REST API not reachable within %s: %w", timeout, lastErr)
}

// postJSON issues a JSON POST, attaching a bearer token when non-empty.
func (c *openPLCClient) postJSON(ctx context.Context, path, token string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return c.http.Do(req)
}

// getAuth issues a bearer-authenticated GET.
func (c *openPLCClient) getAuth(ctx context.Context, path, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return c.http.Do(req)
}

// createUser creates the account Heracles drives the runtime with.
func (c *openPLCClient) createUser(ctx context.Context, username, password string) error {
	body, err := json.Marshal(map[string]string{"username": username, "password": password, "role": "user"})
	if err != nil {
		return fmt.Errorf("build openplc create-user request: %w", err)
	}
	resp, err := c.postJSON(ctx, "/api/create-user", "", body)
	if err != nil {
		return fmt.Errorf("create openplc user: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("create openplc user: runtime returned status %d", resp.StatusCode)
	}
	return nil
}

// login authenticates as the Heracles account and returns its JWT.
func (c *openPLCClient) login(ctx context.Context, username, password string) (string, error) {
	body, err := json.Marshal(map[string]string{"username": username, "password": password})
	if err != nil {
		return "", fmt.Errorf("build openplc login request: %w", err)
	}
	resp, err := c.postJSON(ctx, "/api/login", "", body)
	if err != nil {
		return "", fmt.Errorf("login to openplc runtime: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("login to openplc runtime: runtime returned status %d", resp.StatusCode)
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("decode openplc login response: %w", err)
	}
	if out.AccessToken == "" {
		return "", errors.New("openplc login returned no access token")
	}
	return out.AccessToken, nil
}

// uploadProgram uploads a compiled program.zip, which starts the runtime's
// own build of it.
func (c *openPLCClient) uploadProgram(ctx context.Context, token string, programZip []byte) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", "program.zip")
	if err != nil {
		return fmt.Errorf("build openplc upload request: %w", err)
	}
	if _, err := part.Write(programZip); err != nil {
		return fmt.Errorf("build openplc upload request: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("build openplc upload request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/upload-file", &buf)
	if err != nil {
		return fmt.Errorf("build openplc upload request: %w", err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("upload openplc program: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("upload openplc program: runtime returned status %d", resp.StatusCode)
	}
	var out struct {
		UploadFileFail string `json:"UploadFileFail"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return fmt.Errorf("decode openplc upload response: %w", err)
	}
	if out.UploadFileFail != "" {
		return fmt.Errorf("upload openplc program: %s", out.UploadFileFail)
	}
	return nil
}

// compilationStatus reads the runtime's current compilation status and logs.
func (c *openPLCClient) compilationStatus(ctx context.Context, token string) (openplcCompilationStatus, error) {
	resp, err := c.getAuth(ctx, "/api/compilation-status", token)
	if err != nil {
		return openplcCompilationStatus{}, fmt.Errorf("get openplc compilation status: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusMultipleChoices {
		return openplcCompilationStatus{}, fmt.Errorf("get openplc compilation status: runtime returned status %d", resp.StatusCode)
	}
	var out openplcCompilationStatus
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return openplcCompilationStatus{}, fmt.Errorf("decode openplc compilation status: %w", err)
	}
	return out, nil
}

// waitForCompile polls the compilation status until SUCCESS, or FAILED
// with the compiler's logs, within timeout; a request timeout is retried.
func (c *openPLCClient) waitForCompile(ctx context.Context, token string, timeout, interval time.Duration) error {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var lastErr error
	for waitCtx.Err() == nil {
		st, err := c.compilationStatus(waitCtx, token)
		if err != nil {
			var transportErr net.Error
			if !errors.As(err, &transportErr) || !transportErr.Timeout() {
				return err
			}
			// The API may answer before the runtime finished starting
			lastErr = err
		} else {
			switch st.Status {
			case "SUCCESS":
				return nil
			case "FAILED":
				return fmt.Errorf("openplc program compilation failed:\n%s", strings.Join(st.Logs, ""))
			}
		}
		select {
		case <-waitCtx.Done():
		case <-time.After(interval):
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("openplc program compilation did not finish within %s: %w", timeout, errors.Join(waitCtx.Err(), lastErr))
}

// startPLC starts the runtime's compiled program.
func (c *openPLCClient) startPLC(ctx context.Context, token string) error {
	resp, err := c.getAuth(ctx, "/api/start-plc", token)
	if err != nil {
		return fmt.Errorf("start openplc program: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("start openplc program: runtime returned status %d", resp.StatusCode)
	}
	return nil
}

// randomPassword returns a fresh random password for the Heracles account.
func randomPassword() (string, error) {
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate openplc password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// loadedOpenPLC is an openplc node whose program is uploaded and compiled,
// ready to start through the session its client logged in with.
type loadedOpenPLC struct {
	client *openPLCClient
	token  string
}

// start starts the node's compiled program.
func (l loadedOpenPLC) start(ctx context.Context) error {
	return l.client.startPLC(ctx, l.token)
}

// loadOpenPLCAt brings the runtime at baseURL to a compiled program: wait
// for its API, create the account, log in, upload and wait for the build.
// Only the login token is kept, to start the program.
func loadOpenPLCAt(ctx context.Context, baseURL string, programZip []byte, waitTimeout, pollInterval time.Duration) (loadedOpenPLC, error) {
	client := newOpenPLCClient(baseURL)
	if err := client.waitReady(ctx, waitTimeout, pollInterval); err != nil {
		return loadedOpenPLC{}, err
	}
	password, err := randomPassword()
	if err != nil {
		return loadedOpenPLC{}, err
	}
	if err := client.createUser(ctx, openplcUsername, password); err != nil {
		return loadedOpenPLC{}, err
	}
	token, err := client.login(ctx, openplcUsername, password)
	if err != nil {
		return loadedOpenPLC{}, err
	}
	if err := client.uploadProgram(ctx, token, programZip); err != nil {
		return loadedOpenPLC{}, err
	}
	if err := client.waitForCompile(ctx, token, waitTimeout, pollInterval); err != nil {
		return loadedOpenPLC{}, err
	}
	return loadedOpenPLC{client: client, token: token}, nil
}
