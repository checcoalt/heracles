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
	"io"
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

// do sends one request for op, with a bearer token when non-empty, and decodes
// a JSON answer into out unless it is nil. Its errors name op.
func (c *openPLCClient) do(ctx context.Context, op, method, path, token, contentType string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("%s: runtime returned status %d", op, resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("%s: decode the answer: %w", op, err)
	}
	return nil
}

// postJSON sends fields as an unauthenticated JSON POST, through do.
func (c *openPLCClient) postJSON(ctx context.Context, op, path string, fields map[string]string, out any) error {
	body, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	return c.do(ctx, op, http.MethodPost, path, "", "application/json", bytes.NewReader(body), out)
}

// createUser creates the account Heracles drives the runtime with.
func (c *openPLCClient) createUser(ctx context.Context, username, password string) error {
	return c.postJSON(ctx, "create openplc user", "/api/create-user", map[string]string{"username": username, "password": password, "role": "user"}, nil)
}

// login authenticates as the Heracles account and returns its JWT.
func (c *openPLCClient) login(ctx context.Context, username, password string) (string, error) {
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := c.postJSON(ctx, "login to openplc runtime", "/api/login", map[string]string{"username": username, "password": password}, &out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", errors.New("openplc login returned no access token")
	}
	return out.AccessToken, nil
}

// uploadProgram uploads a compiled program.zip, which starts the runtime's
// own build of it.
func (c *openPLCClient) uploadProgram(ctx context.Context, token string, programZip []byte) error {
	const op = "upload openplc program"
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", "program.zip")
	if err == nil {
		_, err = part.Write(programZip)
	}
	if err := errors.Join(err, w.Close()); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	var out struct {
		UploadFileFail string `json:"UploadFileFail"`
	}
	if err := c.do(ctx, op, http.MethodPost, "/api/upload-file", token, w.FormDataContentType(), &buf, &out); err != nil {
		return err
	}
	if out.UploadFileFail != "" {
		return fmt.Errorf("%s: %s", op, out.UploadFileFail)
	}
	return nil
}

// compilationStatus reads the runtime's current compilation status and logs.
func (c *openPLCClient) compilationStatus(ctx context.Context, token string) (openplcCompilationStatus, error) {
	var out openplcCompilationStatus
	err := c.do(ctx, "get openplc compilation status", http.MethodGet, "/api/compilation-status", token, "", nil, &out)
	return out, err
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
	return c.do(ctx, "start openplc program", http.MethodGet, "/api/start-plc", token, "", nil, nil)
}

// randomPassword returns a fresh random password for the Heracles account.
func randomPassword() (string, error) {
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate openplc password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// uploadedOpenPLC is an openplc node whose runtime has its program, driven
// through the session its client logged in with.
type uploadedOpenPLC struct {
	client *openPLCClient
	token  string
}

// wait waits until the runtime has built the program.
func (l uploadedOpenPLC) wait(ctx context.Context, timeout, interval time.Duration) error {
	return l.client.waitForCompile(ctx, l.token, timeout, interval)
}

// start starts the node's built program.
func (l uploadedOpenPLC) start(ctx context.Context) error {
	return l.client.startPLC(ctx, l.token)
}

// uploadOpenPLCAt gives the runtime at baseURL its program: wait for its API,
// create the account, log in and upload. Only the login token is kept.
func uploadOpenPLCAt(ctx context.Context, baseURL string, programZip []byte, waitTimeout, pollInterval time.Duration) (uploadedOpenPLC, error) {
	client := newOpenPLCClient(baseURL)
	if err := client.waitReady(ctx, waitTimeout, pollInterval); err != nil {
		return uploadedOpenPLC{}, err
	}
	password, err := randomPassword()
	if err != nil {
		return uploadedOpenPLC{}, err
	}
	if err := client.createUser(ctx, openplcUsername, password); err != nil {
		return uploadedOpenPLC{}, err
	}
	token, err := client.login(ctx, openplcUsername, password)
	if err != nil {
		return uploadedOpenPLC{}, err
	}
	if err := client.uploadProgram(ctx, token, programZip); err != nil {
		return uploadedOpenPLC{}, err
	}
	return uploadedOpenPLC{client: client, token: token}, nil
}
