package schema

import (
	"strings"
	"testing"
)

// TestModelProviderCheckBaseURL checks a provider's base URL must be an
// absolute https URL, or http to a loopback host, unless the provider opts
// in to plain http.
func TestModelProviderCheckBaseURL(t *testing.T) {
	for _, tc := range []struct {
		name     string
		baseURL  string
		insecure bool
		// want is a substring of the error; empty means accepted
		want string
	}{
		{name: "https", baseURL: "https://api.example.com/v1"},
		{name: "http to localhost", baseURL: "http://localhost:11434/v1"},
		{name: "http to IPv4 loopback", baseURL: "http://127.0.0.1:8000/v1"},
		{name: "http to IPv6 loopback", baseURL: "http://[::1]:8000/v1"},
		{name: "http to an IPv4-mapped loopback", baseURL: "http://[::ffff:127.0.0.1]/v1"},
		{name: "http to LOCALHOST in capitals", baseURL: "http://LOCALHOST:11434/v1", want: "allow_insecure_http"},
		{name: "http to a shortened IPv4 loopback", baseURL: "http://127.1/v1", want: "allow_insecure_http"},
		{name: "http to a hex IPv4 loopback", baseURL: "http://0x7f.0.0.1/v1", want: "allow_insecure_http"},
		{name: "http to a zero-padded loopback", baseURL: "http://127.000.0.1/v1", want: "allow_insecure_http"},
		{name: "http to a LAN host with the opt-in", baseURL: "http://192.168.1.20:8000/v1", insecure: true},
		{name: "http to a LAN host", baseURL: "http://192.168.1.20:8000/v1", want: "allow_insecure_http"},
		{name: "http to a named host", baseURL: "http://models.lan/v1", want: "allow_insecure_http"},
		{name: "relative", baseURL: "localhost:11434/v1", want: "absolute"},
		{name: "no host", baseURL: "https:///v1", want: "absolute"},
		{name: "unparsable", baseURL: "http://[::1", want: "absolute"},
		{name: "other scheme", baseURL: "ftp://host/v1", want: "https"},
		{name: "other scheme with the opt-in", baseURL: "ftp://host/v1", insecure: true, want: "https"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ModelProvider{Name: "p", BaseURL: tc.baseURL, AllowInsecureHTTP: tc.insecure}.CheckBaseURL()
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("CheckBaseURL(%q) = %v, want nil", tc.baseURL, err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Fatalf("CheckBaseURL(%q) = %v, want an error naming %q", tc.baseURL, err, tc.want)
			}
		})
	}
}
