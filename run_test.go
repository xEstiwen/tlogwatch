package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/mod/sumdb/note"

	"github.com/xEstiwen/tlogwatch/internal/sumdbtest"
	"github.com/xEstiwen/tlogwatch/internal/watch"
)

func filler(from, to int) []string {
	var out []string
	for i := from; i < to; i++ {
		out = append(out, fmt.Sprintf("example.com/f%d v1.0.0 h1:a=\nexample.com/f%d v1.0.0/go.mod h1:b=\n", i, i))
	}
	return out
}

func version(path, v string) string {
	return fmt.Sprintf("%s %s h1:a=\n%s %s/go.mod h1:b=\n", path, v, path, v)
}

type fakeTags map[string]map[string]bool

func (f fakeTags) Tags(ctx context.Context, repo string) (map[string]bool, error) {
	return f[repo], nil
}

type harness struct {
	t      *testing.T
	log    *sumdbtest.Log
	cfg    config
	stdout bytes.Buffer
	stderr bytes.Buffer
}

func newHarness(t *testing.T, mods ...string) *harness {
	l := sumdbtest.New(t)
	l.Add(filler(0, 10)...)
	h := &harness{t: t, log: l}
	h.cfg = config{
		State: filepath.Join(t.TempDir(), "state"),
		Key:   l.VerifierKey(),
		Tags:  fakeTags{"https://github.com/o/r": {"v1.0.0": true, "v1.1.0": true}},
	}
	for _, m := range mods {
		mod, err := watch.ParseModule(m)
		if err != nil {
			t.Fatal(err)
		}
		h.cfg.Modules = append(h.cfg.Modules, mod)
	}
	h.serve(l)
	return h
}

func (h *harness) serve(l *sumdbtest.Log) {
	srv := l.Server()
	h.cfg.URL, h.cfg.HTTP = srv.URL, srv.Client()
}

func (h *harness) run() int {
	h.t.Helper()
	h.stdout.Reset()
	h.stderr.Reset()
	return run(context.Background(), h.cfg, &h.stdout, &h.stderr)
}

func (h *harness) state() []byte {
	h.t.Helper()
	b, err := os.ReadFile(h.cfg.State)
	if err != nil {
		h.t.Fatal(err)
	}
	return b
}

func (h *harness) want(code int) {
	h.t.Helper()
	if got := h.run(); got != code {
		h.t.Fatalf("exit %d, want %d\nstdout:\n%s\nstderr:\n%s", got, code, &h.stdout, &h.stderr)
	}
}

func TestRunFirstRun(t *testing.T) {
	h := newHarness(t, "github.com/o/r")
	h.want(0)
	if h.stdout.Len() != 0 {
		t.Fatalf("output on first run: %s", &h.stdout)
	}
	if !bytes.Equal(h.state(), h.log.Checkpoint()) {
		t.Fatalf("state %q, want the latest checkpoint", h.state())
	}
}

func TestRunReportsVersion(t *testing.T) {
	h := newHarness(t, "github.com/o/r")
	h.want(0)
	h.log.Add(filler(10, 300)...)
	h.log.Add(version("github.com/o/r", "v1.1.0"))
	h.want(1)
	if got, want := h.stdout.String(), "300 github.com/o/r v1.1.0 tagged\n"; got != want {
		t.Fatalf("output %q, want %q", got, want)
	}
	if !bytes.Equal(h.state(), h.log.Checkpoint()) {
		t.Fatal("state not advanced")
	}
}

func TestRunUntagged(t *testing.T) {
	h := newHarness(t, "github.com/o/r")
	h.want(0)
	h.log.Add(version("github.com/o/r", "v1.2.0"))
	h.want(2)
	if got, want := h.stdout.String(), "10 github.com/o/r v1.2.0 untagged\n"; got != want {
		t.Fatalf("output %q, want %q", got, want)
	}
}

func TestRunTwoVersions(t *testing.T) {
	h := newHarness(t, "github.com/o/r")
	h.want(0)
	h.log.Add(version("github.com/o/r", "v1.2.0"))
	h.log.Add(filler(11, 20)...)
	h.log.Add(version("github.com/o/r", "v1.1.0"))
	h.want(2)
	if got, want := h.stdout.String(), "10 github.com/o/r v1.2.0 untagged\n20 github.com/o/r v1.1.0 tagged\n"; got != want {
		t.Fatalf("output %q, want %q", got, want)
	}
}

func TestRunUnchecked(t *testing.T) {
	h := newHarness(t, "example.com/vanity")
	h.want(0)
	h.log.Add(version("example.com/vanity", "v1.0.0"))
	h.want(1)
	if !strings.Contains(h.stderr.String(), "example.com/vanity") {
		t.Fatalf("no note that tags were not checked: %q", &h.stderr)
	}
}

func TestRunNoGrowth(t *testing.T) {
	h := newHarness(t, "github.com/o/r")
	h.want(0)
	var mu sync.Mutex
	var paths []string
	h.log.Status = func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		paths = append(paths, path)
		return 0
	}
	h.want(0)
	if len(paths) != 1 || paths[0] != "latest" {
		t.Fatalf("fetched %v, want only latest", paths)
	}
}

func TestRunFork(t *testing.T) {
	h := newHarness(t, "github.com/o/r")
	h.want(0)
	before := h.state()
	h.serve(h.log.ForkAt(5, filler(100, 300)...))
	h.want(3)
	if !bytes.Equal(h.state(), before) {
		t.Fatal("state changed after a failed run")
	}
	ev, err := os.ReadFile(h.cfg.State + ".evidence")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(ev, before) || !bytes.Contains(ev, []byte("inconsistent")) {
		t.Fatalf("evidence lacks the stored checkpoint or the reason:\n%s", ev)
	}
}

func TestRunBadSignature(t *testing.T) {
	h := newHarness(t, "github.com/o/r")
	h.want(0)
	before := h.state()
	h.log.Add(filler(10, 20)...)
	h.log.Mutate = func(path string, body []byte) []byte {
		if path == "latest" {
			body = bytes.Replace(body, []byte("\n20\n"), []byte("\n21\n"), 1)
		}
		return body
	}
	h.want(3)
	if !bytes.Equal(h.state(), before) {
		t.Fatal("state changed after a failed run")
	}
}

func TestRunServerErrorKeepsState(t *testing.T) {
	h := newHarness(t, "github.com/o/r")
	h.want(0)
	before := h.state()
	h.log.Add(filler(10, 300)...)
	h.log.Status = func(path string) int {
		if strings.HasPrefix(path, "tile/8/data/001") {
			return 404
		}
		return 0
	}
	h.want(4)
	if !bytes.Equal(h.state(), before) {
		t.Fatal("state changed after a failed run")
	}
	if _, err := os.Stat(h.cfg.State + ".evidence"); err == nil {
		t.Fatal("evidence written for a server error")
	}
}

func TestRunBadStateFile(t *testing.T) {
	h := newHarness(t, "github.com/o/r")
	skey, _, err := note.GenerateKey(rand.Reader, "other.example")
	if err != nil {
		t.Fatal(err)
	}
	s, _ := note.NewSigner(skey)
	msg, _ := note.Sign(&note.Note{Text: "go.sum database tree\n1\nAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n"}, s)
	if err := os.WriteFile(h.cfg.State, msg, 0o644); err != nil {
		t.Fatal(err)
	}
	h.want(4)
	if !strings.Contains(h.stderr.String(), h.cfg.State) {
		t.Fatalf("message does not name the state file: %q", &h.stderr)
	}
	if !bytes.Equal(h.state(), msg) {
		t.Fatal("state file replaced")
	}
}

func TestRunJSON(t *testing.T) {
	h := newHarness(t, "github.com/o/r")
	h.cfg.JSON = true
	h.want(0)
	h.log.Add(version("github.com/o/r", "v1.2.0"))
	h.want(2)
	var e struct {
		Index   int64  `json:"index"`
		Module  string `json:"module"`
		Version string `json:"version"`
		Status  string `json:"status"`
	}
	dec := json.NewDecoder(&h.stdout)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		t.Fatal(err)
	}
	if e.Index != 10 || e.Module != "github.com/o/r" || e.Version != "v1.2.0" || e.Status != "untagged" {
		t.Fatalf("got %+v", e)
	}
}

func TestParseFlags(t *testing.T) {
	var stderr bytes.Buffer
	cfg, err := parseFlags([]string{"-state", "s", "-module", "github.com/o/r", "-module", "example.com/m=https://x/m,m/"}, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.State != "s" || cfg.URL != defaultURL || cfg.Key != defaultKey || len(cfg.Modules) != 2 || cfg.Modules[1].TagPrefix != "m/" {
		t.Fatalf("got %+v", cfg)
	}
	for _, args := range [][]string{{"-nope"}, {"-module", "not a path"}, {"extra"}} {
		if _, err := parseFlags(args, &stderr); err == nil {
			t.Errorf("parseFlags(%q) succeeded", args)
		}
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestRunOutputErrorKeepsState(t *testing.T) {
	h := newHarness(t, "github.com/o/r")
	h.want(0)
	before := h.state()
	h.log.Add(version("github.com/o/r", "v1.2.0"))
	if code := run(context.Background(), h.cfg, brokenWriter{}, &h.stderr); code != exitError {
		t.Fatalf("exit %d, want %d", code, exitError)
	}
	if !bytes.Equal(h.state(), before) {
		t.Fatal("state advanced although the report was not written")
	}
}

func TestRunOlderCheckpoint(t *testing.T) {
	h := newHarness(t, "github.com/o/r")
	old := h.log.Checkpoint()
	h.log.Add(filler(10, 300)...)
	h.want(0)
	before := h.state()
	h.log.Mutate = func(path string, body []byte) []byte {
		if path == "latest" {
			return old
		}
		return body
	}
	h.want(0)
	if h.stdout.Len() != 0 {
		t.Fatalf("output for an older checkpoint: %s", &h.stdout)
	}
	if !bytes.Equal(h.state(), before) {
		t.Fatal("state moved back to an older checkpoint")
	}
}
