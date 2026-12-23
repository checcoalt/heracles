package config

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// validGitHub is an enabled [github] section with every key set; the tests
// below edit one line of it at a time.
const validGitHub = `[github]
enabled = true
client_id = "Iv23liExampleClient1"
app_slug = "heracles-example"
use_environment_proxy = false
request_timeout = "15s"
max_response_bytes = 65536
retry_limit = 3
retry_backoff = "2s"
refresh_margin = "5m"
refresh_retry_limit = 2
session_idle_timeout = "2h"
session_max_lifetime = "12h"
max_sessions = 32
session_poll_interval = "5s"
attempt_poll_interval = "2s"
fetch_max_bytes = 268435456
fetch_max_objects = 200000
object_max_bytes = 67108864
push_max_bytes = 268435456
listing_max_bytes = 8388608
remote_operation_timeout = "300s"
remote_stale_after = "15m"
remote_message_max_bytes = 512
pull_request_response_max_bytes = 4194304
pull_request_max_files = 3000
pull_request_diff_max_bytes = 1048576
pull_request_title_max_bytes = 256
pull_request_body_max_bytes = 65536
pull_request_rename_similarity = 50
pull_request_rename_limit = 1000
`

// TestParseOriginCanonicalizes checks every accepted spelling of an origin
// comes out the way a browser serializes it, with the matching Host header.
func TestParseOriginCanonicalizes(t *testing.T) {
	cases := []struct {
		raw, origin, host string
	}{
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080", "127.0.0.1:8080"},
		{"HTTP://LocalHost:5173", "http://localhost:5173", "localhost:5173"},
		{"http://localhost:80", "http://localhost", "localhost"},
		{"https://127.0.0.1:443", "https://127.0.0.1", "127.0.0.1"},
		{"https://localhost:8443", "https://localhost:8443", "localhost:8443"},
		{"http://[::1]:8080", "http://[::1]:8080", "[::1]:8080"},
		{"http://[0:0:0:0:0:0:0:1]:8080", "http://[::1]:8080", "[::1]:8080"},
		{"http://heracles.example.org", "http://heracles.example.org", "heracles.example.org"},
	}
	for _, c := range cases {
		o, err := parseOrigin(c.raw)
		if err != nil {
			t.Fatalf("parseOrigin(%q): %v", c.raw, err)
		}
		if o.String() != c.origin || o.HostHeader() != c.host {
			t.Fatalf("parseOrigin(%q) = %q host %q, want %q host %q", c.raw, o.String(), o.HostHeader(), c.origin, c.host)
		}
	}
}

// TestParseOriginRefusesWhatIsNotAnExactOrigin checks wildcards, null,
// paths (even "/"), queries, fragments, credentials, bad ports, other
// schemes, and ambiguous hosts are all refused.
func TestParseOriginRefusesWhatIsNotAnExactOrigin(t *testing.T) {
	for _, raw := range []string{
		"", " http://localhost:5173", "http://localhost:5173 ", "null", "*", "http://*", "http://*.localhost:5173",
		"ftp://localhost", "localhost:5173", "http://", "http://:8080", "http://localhost:5173/", "http://localhost:5173/app",
		"http://localhost:5173?", "http://localhost:5173?x=1", "http://localhost:5173#", "http://localhost:5173#top",
		"http://user@localhost:5173", "http://user:pw@localhost:5173", "http://localhost:0", "http://localhost:65536",
		"http://localhost:08080", "http://localhost:", "http://localhost:abc", "http://127.1:8080",
		"http://[::ffff:127.0.0.1]:8080", "http://[fe80::1%25eth0]:8080", "http://bad_host", "http://-bad.example",
		"http://bad-.example", "http://a..b", "mailto:someone", "http://" + strings.Repeat("a.", 127) + "com",
	} {
		_, err := parseOrigin(raw)
		if err == nil || !errors.Is(err, errNotExactOrigin) {
			t.Fatalf("parseOrigin(%q) = %v, want a not-an-exact-origin error", raw, err)
		}
	}
}

// TestOriginIsLoopback checks only localhost and loopback IP literals count
// as the local machine.
func TestOriginIsLoopback(t *testing.T) {
	cases := map[string]bool{
		"http://localhost:5173":       true,
		"http://127.0.0.1:8080":       true,
		"http://127.10.20.30:8080":    true,
		"http://[::1]:8080":           true,
		"https://localhost":           true,
		"http://heracles.localhost":   false,
		"http://192.168.1.10:8080":    false,
		"http://[::2]:8080":           false,
		"http://example.org":          false,
		"http://localhost.example.io": false,
	}
	for raw, want := range cases {
		o, err := parseOrigin(raw)
		if err != nil {
			t.Fatalf("parseOrigin(%q): %v", raw, err)
		}
		if o.IsLoopback() != want {
			t.Fatalf("IsLoopback(%q) = %v, want %v", raw, !want, want)
		}
	}
}

// TestIsLoopbackListenAddress checks only a loopback IP literal with a port
// counts as a private bind.
func TestIsLoopbackListenAddress(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:8080":   true,
		"127.0.0.2:9000":   true,
		"[::1]:8080":       true,
		"0.0.0.0:8080":     false,
		"[::]:8080":        false,
		":8080":            false,
		"localhost:8080":   false,
		"192.168.1.1:8080": false,
		"127.0.0.1":        false,
		"127.0.0.1:":       false,
		"[fe80::1%lo]:80":  false,
		"not an address":   false,
	}
	for addr, want := range cases {
		if got := isLoopbackListenAddress(addr); got != want {
			t.Fatalf("isLoopbackListenAddress(%q) = %v, want %v", addr, got, want)
		}
	}
}

// TestGitHubDisabledSectionIsNotValidated checks a configuration without a
// [github] section, or with a disabled one holding zero values, loads: a
// home bootstrapped before the integration existed must keep starting.
func TestGitHubDisabledSectionIsNotValidated(t *testing.T) {
	cfg, err := Parse([]byte(validBase))
	if err != nil {
		t.Fatalf("Parse without [github]: %v", err)
	}
	if cfg.GitHub.Enabled || len(cfg.API.AllowedOrigins) != 0 {
		t.Fatalf("defaults = %+v / %v, want disabled and no origins", cfg.GitHub, cfg.API.AllowedOrigins)
	}
	if _, err := Parse([]byte(validBase + "[github]\nenabled = false\nmax_sessions = 0\n")); err != nil {
		t.Fatalf("Parse with a disabled zero-valued [github]: %v", err)
	}
}

// TestParseGitHub checks an enabled section decodes into its typed values.
func TestParseGitHub(t *testing.T) {
	cfg, err := Parse([]byte(validBase + validGitHub))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := GitHub{
		Enabled: true, ClientID: "Iv23liExampleClient1", AppSlug: "heracles-example", RequestTimeout: 15 * time.Second, MaxResponseBytes: 65536,
		RetryLimit: 3, RetryBackoff: 2 * time.Second, RefreshMargin: 5 * time.Minute, RefreshRetryLimit: 2,
		SessionIdleTimeout: 2 * time.Hour, SessionMaxLifetime: 12 * time.Hour, MaxSessions: 32,
		SessionPollInterval: 5 * time.Second, AttemptPollInterval: 2 * time.Second,
		FetchMaxBytes: 268435456, FetchMaxObjects: 200000, ObjectMaxBytes: 67108864, PushMaxBytes: 268435456,
		ListingMaxBytes: 8388608, RemoteOperationTimeout: 300 * time.Second, RemoteStaleAfter: 15 * time.Minute,
		RemoteMessageMaxBytes: 512, PullRequestResponseMaxBytes: 4194304,
		PullRequestMaxFiles: 3000, PullRequestDiffMaxBytes: 1048576, PullRequestTitleMaxBytes: 256, PullRequestBodyMaxBytes: 65536,
		PullRequestRenameSimilarity: 50, PullRequestRenameLimit: 1000,
	}
	if !reflect.DeepEqual(cfg.GitHub, want) {
		t.Fatalf("GitHub = %+v, want %+v", cfg.GitHub, want)
	}
}

// TestParseGitHubWithoutAppSlug checks the App slug is optional: without it
// the section still loads and offers no installation page.
func TestParseGitHubWithoutAppSlug(t *testing.T) {
	cfg, err := Parse([]byte(validBase + strings.Replace(validGitHub, "app_slug = \"heracles-example\"\n", "", 1)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.GitHub.AppSlug != "" {
		t.Fatalf("AppSlug = %q, want empty", cfg.GitHub.AppSlug)
	}
}

// TestParseInvalidGitHub checks every enabled-section requirement names the
// key it refuses.
func TestParseInvalidGitHub(t *testing.T) {
	cases := map[string]struct{ from, to, key string }{
		"client id missing":    {`client_id = "Iv23liExampleClient1"`, ``, "github.client_id"},
		"client id spaces":     {`client_id = "Iv23liExampleClient1"`, `client_id = "Iv23 li"`, "github.client_id"},
		"client id slash":      {`client_id = "Iv23liExampleClient1"`, `client_id = "Iv23li/../x"`, "github.client_id"},
		"client id too long":   {`client_id = "Iv23liExampleClient1"`, `client_id = "` + strings.Repeat("a", 129) + `"`, "github.client_id"},
		"app slug uppercase":   {`app_slug = "heracles-example"`, `app_slug = "Heracles"`, "github.app_slug"},
		"app slug slash":       {`app_slug = "heracles-example"`, `app_slug = "x/../y"`, "github.app_slug"},
		"app slug too long":    {`app_slug = "heracles-example"`, `app_slug = "` + strings.Repeat("a", 35) + `"`, "github.app_slug"},
		"request timeout":      {`request_timeout = "15s"`, `request_timeout = "0s"`, "github.request_timeout"},
		"max response bytes":   {`max_response_bytes = 65536`, `max_response_bytes = 0`, "github.max_response_bytes"},
		"retry limit":          {`retry_limit = 3`, `retry_limit = 0`, "github.retry_limit"},
		"retry backoff":        {`retry_backoff = "2s"`, `retry_backoff = "-1s"`, "github.retry_backoff"},
		"refresh margin":       {`refresh_margin = "5m"`, ``, "github.refresh_margin"},
		"refresh retry limit":  {`refresh_retry_limit = 2`, `refresh_retry_limit = -1`, "github.refresh_retry_limit"},
		"idle timeout":         {`session_idle_timeout = "2h"`, ``, "github.session_idle_timeout"},
		"max lifetime":         {`session_max_lifetime = "12h"`, `session_max_lifetime = "0s"`, "github.session_max_lifetime"},
		"idle above lifetime":  {`session_idle_timeout = "2h"`, `session_idle_timeout = "13h"`, "github.session_idle_timeout"},
		"max sessions":         {`max_sessions = 32`, `max_sessions = 0`, "github.max_sessions"},
		"session poll sub-ms":  {`session_poll_interval = "5s"`, `session_poll_interval = "100us"`, "github.session_poll_interval"},
		"attempt poll missing": {`attempt_poll_interval = "2s"`, ``, "github.attempt_poll_interval"},
		"fetch bytes missing":  {`fetch_max_bytes = 268435456`, ``, "github.fetch_max_bytes"},
		"fetch objects":        {`fetch_max_objects = 200000`, `fetch_max_objects = 0`, "github.fetch_max_objects"},
		"object bytes":         {`object_max_bytes = 67108864`, `object_max_bytes = -1`, "github.object_max_bytes"},
		"push bytes":           {`push_max_bytes = 268435456`, ``, "github.push_max_bytes"},
		"listing bytes":        {`listing_max_bytes = 8388608`, `listing_max_bytes = 0`, "github.listing_max_bytes"},
		"remote timeout":       {`remote_operation_timeout = "300s"`, `remote_operation_timeout = "0s"`, "github.remote_operation_timeout"},
		"stale after":          {`remote_stale_after = "15m"`, ``, "github.remote_stale_after"},
		"message bytes":        {`remote_message_max_bytes = 512`, `remote_message_max_bytes = 0`, "github.remote_message_max_bytes"},
		"pr response":          {`pull_request_response_max_bytes = 4194304`, `pull_request_response_max_bytes = -1`, "github.pull_request_response_max_bytes"},
		"pr files":             {`pull_request_max_files = 3000`, ``, "github.pull_request_max_files"},
		"pr diff":              {`pull_request_diff_max_bytes = 1048576`, `pull_request_diff_max_bytes = 0`, "github.pull_request_diff_max_bytes"},
		"pr title":             {`pull_request_title_max_bytes = 256`, ``, "github.pull_request_title_max_bytes"},
		"pr body":              {`pull_request_body_max_bytes = 65536`, `pull_request_body_max_bytes = 0`, "github.pull_request_body_max_bytes"},
		"pr similarity":        {`pull_request_rename_similarity = 50`, `pull_request_rename_similarity = 0`, "github.pull_request_rename_similarity"},
		"pr similarity >100":   {`pull_request_rename_similarity = 50`, `pull_request_rename_similarity = 101`, "github.pull_request_rename_similarity"},
		"pr rename limit":      {`pull_request_rename_limit = 1000`, ``, "github.pull_request_rename_limit"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			section := strings.Replace(validGitHub, c.from+"\n", c.to+"\n", 1)
			_, err := Parse([]byte(validBase + section))
			if err == nil || !strings.Contains(err.Error(), c.key) {
				t.Fatalf("Parse error = %v, want one naming %s", err, c.key)
			}
		})
	}
}

// TestAllowedOriginsAreValidatedEvenWhenDisabled checks a malformed origin
// refuses the configuration with or without the integration.
func TestAllowedOriginsAreValidatedEvenWhenDisabled(t *testing.T) {
	for _, entry := range []string{`"*"`, `"null"`, `"http://localhost:5173/"`, `"localhost:5173"`} {
		data := strings.Replace(validBase, "shutdown_timeout = \"10s\"\n", "shutdown_timeout = \"10s\"\nallowed_origins = [\"http://127.0.0.1:8080\", "+entry+"]\n", 1)
		_, err := Parse([]byte(data))
		if err == nil || !strings.Contains(err.Error(), "api.allowed_origins[1]") {
			t.Fatalf("Parse with %s = %v, want an error naming api.allowed_origins[1]", entry, err)
		}
	}
	data := strings.Replace(validBase, "shutdown_timeout = \"10s\"\n", "shutdown_timeout = \"10s\"\nallowed_origins = [\"http://127.0.0.1:8080\", \"http://localhost:5173\"]\n", 1)
	cfg, err := Parse([]byte(data))
	if err != nil {
		t.Fatalf("Parse with valid origins: %v", err)
	}
	if strings.Join(cfg.API.AllowedOrigins, ",") != "http://127.0.0.1:8080,http://localhost:5173" {
		t.Fatalf("AllowedOrigins = %v", cfg.API.AllowedOrigins)
	}
}

// secureAPI is an [api] section that satisfies the personal local model.
func secureAPI() API {
	return API{
		Address:        "127.0.0.1:8080",
		AllowedOrigins: []string{"http://127.0.0.1:8080", "http://localhost:5173"},
	}
}

// TestGitHubExposureProblems checks each requirement of the personal local
// installation model is reported on its own, and a compliant [api] passes.
func TestGitHubExposureProblems(t *testing.T) {
	if problems := GitHubExposureProblems(&AppConfig{API: secureAPI()}); len(problems) != 0 {
		t.Fatalf("compliant API reported %v", problems)
	}
	sameOriginCORS := secureAPI()
	sameOriginCORS.CORSOrigin = "HTTP://LOCALHOST:5173"
	if problems := GitHubExposureProblems(&AppConfig{API: sameOriginCORS}); len(problems) != 0 {
		t.Fatalf("CORS limited to an allowed origin reported %v", problems)
	}
	cases := map[string]struct {
		edit func(*API)
		want string
	}{
		"wildcard bind":     {func(a *API) { a.Address = "0.0.0.0:8080" }, "api.address"},
		"lan bind":          {func(a *API) { a.Address = "192.168.1.10:8080" }, "api.address"},
		"name bind":         {func(a *API) { a.Address = "localhost:8080" }, "api.address"},
		"no origins":        {func(a *API) { a.AllowedOrigins = nil }, "api.allowed_origins is empty"},
		"lan origin":        {func(a *API) { a.AllowedOrigins = []string{"http://192.168.1.10:8080"} }, "not on a loopback host"},
		"malformed origin":  {func(a *API) { a.AllowedOrigins = []string{"http://localhost/"} }, "not an exact origin"},
		"foreign cors":      {func(a *API) { a.CORSOrigin = "https://evil.example" }, "not one of api.allowed_origins"},
		"malformed cors":    {func(a *API) { a.CORSOrigin = "null" }, "not one of api.allowed_origins"},
		"subdomain lookout": {func(a *API) { a.AllowedOrigins = []string{"http://localhost.evil.example:5173"} }, "not on a loopback host"},
	}
	for name, c := range cases {
		api := secureAPI()
		c.edit(&api)
		problems := GitHubExposureProblems(&AppConfig{API: api})
		if !strings.Contains(strings.Join(problems, "\n"), c.want) {
			t.Fatalf("%s: problems = %v, want one containing %q", name, problems, c.want)
		}
	}
}

// TestAllowedOriginSet checks the policy's two sets are canonical and free
// of duplicates.
func TestAllowedOriginSet(t *testing.T) {
	api := API{AllowedOrigins: []string{"http://LOCALHOST:5173", "http://localhost:5173", "https://127.0.0.1:443", "http://[::1]:8080", "bad"}}
	origins, hosts := api.AllowedOriginSet()
	if strings.Join(origins, ",") != "http://localhost:5173,https://127.0.0.1,http://[::1]:8080" {
		t.Fatalf("origins = %v", origins)
	}
	if strings.Join(hosts, ",") != "localhost:5173,127.0.0.1,[::1]:8080" {
		t.Fatalf("hosts = %v", hosts)
	}
}

// TestRetiredKeysAreIgnored checks a home that still sets keys no longer
// read loads.
func TestRetiredKeysAreIgnored(t *testing.T) {
	text, err := os.ReadFile("../../config.toml")
	if err != nil {
		t.Fatal(err)
	}
	const key = "remote_message_max_bytes = 512\n"
	older := strings.Replace(string(text), key, key+"pull_request_page_size = 100\npull_request_max_pages = 10\n", 1)
	older = strings.Replace(older, "[vcs]\n", "[vcs]\nrecovery_dir = \"var/recovery\"\n", 1)
	if strings.Count(older, "\n") != strings.Count(string(text), "\n")+3 {
		t.Fatal("the retired keys were not added to the repository config.toml")
	}
	if _, err := Parse([]byte(older)); err != nil {
		t.Fatalf("Parse() = %v", err)
	}
}
