package schema

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestParseBinds checks each mode on the sources that allow it, read-only as the
// default of both, and that an entry renders back without the default mode.
func TestParseBinds(t *testing.T) {
	cases := []struct {
		entry    string
		want     Bind
		fromHost bool
		rendered string
	}{
		{"files/a.conf:/etc/a.conf", Bind{"files/a.conf", "/etc/a.conf", BindReadOnly}, false, "files/a.conf:/etc/a.conf"},
		{"files/a.conf:/etc/a.conf:ro", Bind{"files/a.conf", "/etc/a.conf", BindReadOnly}, false, "files/a.conf:/etc/a.conf"},
		{"files/a.conf:/etc//a.conf:copy", Bind{"files/a.conf", "/etc/a.conf", BindCopy}, false, "files/a.conf:/etc/a.conf:copy"},
		{"/srv/data:/data/", Bind{"/srv/data", "/data", BindReadOnly}, true, "/srv/data:/data"},
		{"files/a:/data:copy", Bind{"files/a", "/data", BindCopy}, false, "files/a:/data:copy"},
		{"/srv/data:/data:rw", Bind{"/srv/data", "/data", BindReadWrite}, true, "/srv/data:/data:rw"},
	}
	for _, tc := range cases {
		got, err := ParseBinds([]string{tc.entry})
		if err != nil || !reflect.DeepEqual(got, []Bind{tc.want}) {
			t.Errorf("ParseBinds(%q) = %+v, %v; want %+v", tc.entry, got, err, tc.want)
			continue
		}
		if got[0].FromHost() != tc.fromHost {
			t.Errorf("%q: FromHost = %v", tc.entry, got[0].FromHost())
		}
		if rendered := BindEntries(got); !slices.Equal(rendered, []string{tc.rendered}) {
			t.Errorf("BindEntries of %q = %q, want %q", tc.entry, rendered, tc.rendered)
		}
	}
	// A file mounted under a host folder, and a copy beside one, write nothing into it
	for _, apart := range [][]string{{"/srv:/data", "files/a:/data/a"}, {"/srv:/data:rw", "files/a:/database:copy"}} {
		if got, err := ParseBinds(apart); err != nil || len(got) != 2 {
			t.Errorf("ParseBinds(%q) = %v, %v", apart, got, err)
		}
	}
	if got, err := ParseBinds(nil); got != nil || err != nil || BindEntries(nil) != nil {
		t.Errorf("no entries = %v, %v; want none", got, err)
	}
}

// TestParseBindsRefuses covers each malformed entry and the words of its error; a
// mode the source does not allow names the one to use.
func TestParseBindsRefuses(t *testing.T) {
	cases := map[string]struct {
		entries []string
		want    string
	}{
		"one part":                 {[]string{"/srv"}, `must be "source:containerPath[:mode]"`},
		"four parts":               {[]string{"/a:/b:ro:x"}, `must be "source:containerPath[:mode]"`},
		"no source":                {[]string{":/a"}, "source is empty"},
		"source leaves src":        {[]string{"files/../../x:/a"}, `without ".."`},
		"relative container path":  {[]string{"/srv:data"}, "container path must be absolute"},
		"empty container path":     {[]string{"/srv:"}, "container path must be absolute"},
		"container path with dots": {[]string{"files/a:/etc/../a"}, "container path must be absolute"},
		"container root":           {[]string{"/srv:/"}, "root"},
		"file onto a folder":       {[]string{"files/a:/etc/"}, "must name a file"},
		"unknown mode":             {[]string{"/srv:/a:rx"}, `mode "rx"`},
		"empty mode":               {[]string{"/srv:/a:"}, `mode ""`},
		"scenario file written":    {[]string{"files/a:/a:rw"}, `":copy"`},
		"host folder copied":       {[]string{"/srv:/a:copy"}, `":rw"`},
		"same container path":      {[]string{"files/a:/x/a", "files/b:/x//a:copy"}, `container path "/x/a" is taken by bind "files/a:/x/a"`},
		"copy into a host folder":  {[]string{"/srv:/data:rw", "files/a:/data/in/a:copy"}, `is taken by bind "/srv:/data:rw"`},
		"copy, then the folder":    {[]string{"files/a:/data/a:copy", "/srv:/data"}, `is taken by bind "files/a:/data/a:copy"`},
	}
	for name, tc := range cases {
		_, err := ParseBinds(tc.entries)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want it to contain %q", name, err, tc.want)
		}
	}
}
