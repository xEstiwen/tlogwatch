package watch

import (
	"context"
	"fmt"
	"testing"
)

func TestParseModule(t *testing.T) {
	tests := []struct {
		in   string
		want Module
		err  bool
	}{
		{in: "github.com/o/r", want: Module{Path: "github.com/o/r", Repo: "https://github.com/o/r"}},
		{in: "github.com/o/r/v3", want: Module{Path: "github.com/o/r/v3", Repo: "https://github.com/o/r"}},
		{in: "github.com/o/r/sub", want: Module{Path: "github.com/o/r/sub"}},
		{in: "example.com/m=https://git.example.com/m,sub/", want: Module{Path: "example.com/m", Repo: "https://git.example.com/m", TagPrefix: "sub/"}},
		{in: "example.com/m=https://git.example.com/m", want: Module{Path: "example.com/m", Repo: "https://git.example.com/m"}},
		{in: "golang.org/x/mod", want: Module{Path: "golang.org/x/mod"}},
		{in: "example.com/m=", err: true},
		{in: "", err: true},
		{in: "not a path", err: true},
	}
	for _, tt := range tests {
		got, err := ParseModule(tt.in)
		if (err != nil) != tt.err {
			t.Errorf("ParseModule(%q) error = %v, want error %v", tt.in, err, tt.err)
			continue
		}
		if got != tt.want {
			t.Errorf("ParseModule(%q) = %+v, want %+v", tt.in, got, tt.want)
		}
	}
}

func rec(path, version string) []byte {
	return fmt.Appendf(nil, "%s %s h1:a=\n%s %s/go.mod h1:b=\n", path, version, path, version)
}

func TestParseRecord(t *testing.T) {
	path, version, err := ParseRecord(rec("example.com/m", "v1.2.3"))
	if err != nil || path != "example.com/m" || version != "v1.2.3" {
		t.Fatalf("got %q %q %v", path, version, err)
	}
	for _, bad := range []string{
		"example.com/m v1.2.3 h1:a=\n",
		"example.com/m v1.2.3 h1:a=\nexample.com/n v1.2.3/go.mod h1:b=\n",
		"example.com/m h1:a=\nexample.com/m /go.mod h1:b=\n",
	} {
		if _, _, err := ParseRecord([]byte(bad)); err == nil {
			t.Errorf("ParseRecord(%q) succeeded", bad)
		}
	}
}

type fakeTags struct {
	tags  map[string]map[string]bool
	calls map[string]int
}

func (f *fakeTags) Tags(ctx context.Context, repo string) (map[string]bool, error) {
	f.calls[repo]++
	return f.tags[repo], nil
}

func TestWatcher(t *testing.T) {
	tags := &fakeTags{
		tags: map[string]map[string]bool{
			"https://github.com/o/r":    {"v1.0.0": true, "v2.0.0": true},
			"https://git.example.com/m": {"sub/v0.3.0": true},
		},
		calls: map[string]int{},
	}
	mods := []Module{
		{Path: "github.com/o/r", Repo: "https://github.com/o/r"},
		{Path: "example.com/m/sub", Repo: "https://git.example.com/m", TagPrefix: "sub/"},
		{Path: "golang.org/x/mod"},
	}
	w := New(mods, tags)
	tests := []struct {
		rec  []byte
		want *Event
	}{
		{rec("github.com/o/r", "v1.0.0"), &Event{Module: "github.com/o/r", Version: "v1.0.0", Status: Tagged}},
		{rec("github.com/o/r", "v1.0.1"), &Event{Module: "github.com/o/r", Version: "v1.0.1", Status: Untagged}},
		{rec("github.com/o/r", "v0.0.0-20240101000000-abcdefabcdef"), &Event{Module: "github.com/o/r", Version: "v0.0.0-20240101000000-abcdefabcdef", Status: Pseudo}},
		{rec("github.com/o/r", "v2.0.0+incompatible"), &Event{Module: "github.com/o/r", Version: "v2.0.0+incompatible", Status: Tagged}},
		{rec("example.com/m/sub", "v0.3.0"), &Event{Module: "example.com/m/sub", Version: "v0.3.0", Status: Tagged}},
		{rec("example.com/m/sub", "v0.4.0"), &Event{Module: "example.com/m/sub", Version: "v0.4.0", Status: Untagged}},
		{rec("golang.org/x/mod", "v0.44.0"), &Event{Module: "golang.org/x/mod", Version: "v0.44.0", Status: Unchecked}},
		{rec("github.com/o/other", "v1.0.0"), nil},
		{rec("github.com/o/r/v2", "v2.0.0"), nil},
	}
	for i, tt := range tests {
		got, err := w.Record(context.Background(), int64(i), tt.rec)
		if err != nil {
			t.Fatal(err)
		}
		if tt.want != nil {
			tt.want.Index = int64(i)
		}
		if (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
			t.Errorf("record %d: got %+v, want %+v", i, got, tt.want)
		}
	}
	if tags.calls["https://github.com/o/r"] != 1 || tags.calls["https://git.example.com/m"] != 1 {
		t.Errorf("tag lookups %v, want one per repo", tags.calls)
	}
}

func TestParseLsRemote(t *testing.T) {
	out := []byte("aaaa\trefs/tags/v1.0.0\n" +
		"bbbb\trefs/tags/v1.1.0\n" +
		"cccc\trefs/tags/v1.1.0^{}\n" +
		"dddd\trefs/tags/sub/v0.3.0\n")
	got := parseLsRemote(out)
	want := map[string]bool{"v1.0.0": true, "v1.1.0": true, "sub/v0.3.0": true}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k := range want {
		if !got[k] {
			t.Errorf("missing %s in %v", k, got)
		}
	}
}
