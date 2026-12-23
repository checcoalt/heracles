package schema

import (
	"fmt"
	"net"
	"net/url"
)

// ModelProvider is one entry of an actor's ordered model-provider chain: an
// OpenAI-compatible endpoint outside Heracles the observer's model proxy
// forwards the actor's calls to.
type ModelProvider struct {
	// Name identifies the provider within its node's chain.
	Name string `yaml:"name,omitempty"`
	// BaseURL is the provider's OpenAI-compatible base URL, e.g.
	// https://api.openai.com/v1 or http://localhost:11434/v1.
	BaseURL string `yaml:"base_url,omitempty"`
	// Model replaces the model of every call forwarded to this provider.
	Model string `yaml:"model,omitempty"`
	// APIKey is sent upstream as a bearer token; empty sends none.
	APIKey string `yaml:"api_key,omitempty" secret:"value"`
	// ExportKey keeps APIKey in the scenario's source, so export and version
	// control carry it; when false the key lives only in the scenario's local
	// metadata.
	ExportKey bool `yaml:"export_key,omitempty"`
	// AllowInsecureHTTP lets BaseURL use plain http to a host other than
	// loopback, such as a model server on the LAN; the API key and the calls
	// then travel in clear.
	AllowInsecureHTTP bool `yaml:"allow_insecure_http,omitempty"`
}

// CheckBaseURL reports why p's BaseURL cannot carry its calls: it is not an
// absolute URL, its scheme is neither https nor http, or it is http to a
// host other than loopback while AllowInsecureHTTP is off.
func (p ModelProvider) CheckBaseURL() error {
	u, err := url.Parse(p.BaseURL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("model provider %q: base_url %q is not an absolute URL", p.Name, p.BaseURL)
	}
	switch {
	case u.Scheme == "https":
		return nil
	case u.Scheme != "http":
		return fmt.Errorf("model provider %q: base_url %q must use https", p.Name, p.BaseURL)
	case p.AllowInsecureHTTP || isLoopbackHost(u.Hostname()):
		return nil
	default:
		return fmt.Errorf("model provider %q: base_url %q must use https, or http to a loopback host; set allow_insecure_http to send its key and calls in clear", p.Name, p.BaseURL)
	}
}

// isLoopbackHost reports whether host is localhost or a loopback address.
func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
