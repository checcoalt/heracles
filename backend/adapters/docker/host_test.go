package docker

import "testing"

// TestParseRepoTag checks the repository/tag split: untagged, a plain
// reference, and a port-qualified private registry host whose own colon must
// not be mistaken for the tag separator.
func TestParseRepoTag(t *testing.T) {
	cases := map[string][2]string{
		"myimage":                     {"myimage", ""},
		"myimage:latest":              {"myimage", "latest"},
		"localhost:5000/myimage":      {"localhost:5000/myimage", ""},
		"localhost:5000/myimage:v1":   {"localhost:5000/myimage", "v1"},
		"registry.example.com/a/b:v2": {"registry.example.com/a/b", "v2"},
	}
	for ref, want := range cases {
		repo, tag := parseRepoTag(ref)
		if repo != want[0] || tag != want[1] {
			t.Errorf("parseRepoTag(%q) = (%q, %q), want (%q, %q)", ref, repo, tag, want[0], want[1])
		}
	}
}

// TestContainerName checks the display name falls back to a short id, and that
// an id shorter than the short form is not sliced out of range.
func TestContainerName(t *testing.T) {
	cases := map[string]struct {
		id    string
		names []string
		want  string
	}{
		"named":             {"abc123", []string{"/heracles-plant-plc1"}, "heracles-plant-plc1"},
		"first name wins":   {"abc123", []string{"/one", "/two"}, "one"},
		"unnamed long id":   {"0123456789abcdef0123", nil, "0123456789ab"},
		"unnamed short id":  {"abc", nil, "abc"},
		"unnamed exact len": {"0123456789ab", nil, "0123456789ab"},
		"empty id":          {"", nil, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := containerName(tc.id, tc.names); got != tc.want {
				t.Fatalf("containerName(%q, %v) = %q, want %q", tc.id, tc.names, got, tc.want)
			}
		})
	}
}

// TestDisplayRepoTag checks the shown repository and tag, "<none>" for each
// missing part.
func TestDisplayRepoTag(t *testing.T) {
	cases := map[string]struct {
		tags      []string
		repo, tag string
	}{
		"untagged":  {nil, "<none>", "<none>"},
		"tagged":    {[]string{"heracles/frr:latest", "other:x"}, "heracles/frr", "latest"},
		"no tag":    {[]string{"myimage"}, "myimage", "<none>"},
		"empty ref": {[]string{""}, "<none>", "<none>"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			repo, tag := displayRepoTag(tc.tags)
			if repo != tc.repo || tag != tc.tag {
				t.Fatalf("displayRepoTag(%v) = (%q, %q), want (%q, %q)", tc.tags, repo, tag, tc.repo, tc.tag)
			}
		})
	}
}
