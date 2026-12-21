package schema

import (
	"strings"
	"testing"
)

// TestParsePublishedPort covers the accepted forms and the tcp default.
func TestParsePublishedPort(t *testing.T) {
	cases := map[string]PublishedPort{
		"8086:8086":     {HostPort: 8086, ContainerPort: 8086, Proto: PortTCP},
		"8086:80/tcp":   {HostPort: 8086, ContainerPort: 80, Proto: PortTCP},
		"5353:53/udp":   {HostPort: 5353, ContainerPort: 53, Proto: PortUDP},
		"65535:1":       {HostPort: 65535, ContainerPort: 1, Proto: PortTCP},
		"0080:0080/udp": {HostPort: 80, ContainerPort: 80, Proto: PortUDP},
	}
	for rule, want := range cases {
		got, err := ParsePublishedPort(rule)
		if err != nil || got != want {
			t.Errorf("ParsePublishedPort(%q) = %+v, %v; want %+v", rule, got, err, want)
		}
	}
}

// TestParsePublishedPortRefuses covers each malformed rule and the words of
// its error.
func TestParsePublishedPortRefuses(t *testing.T) {
	cases := map[string]string{
		"8086":           "must be \"hostPort:containerPort[/proto]\"",
		"8086:8086/sctp": "proto must be",
		"0:80":           "port \"0\" must be between",
		"80:65536":       "port \"65536\" must be between",
		"+80:80":         "port \"+80\" must be between",
		"80-90:80":       "port \"80-90\" must be between",
		":80":            "port \"\" must be between",
		"80:":            "port \"\" must be between",
		"127.0.0.1:80":   "port \"127.0.0.1\" must be between",
	}
	for rule, want := range cases {
		_, err := ParsePublishedPort(rule)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParsePublishedPort(%q) error = %v; want it to contain %q", rule, err, want)
		}
	}
}
