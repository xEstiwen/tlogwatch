// Package watch picks watched modules out of checksum database records and
// checks each new version against the tags in its repository.
package watch

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"golang.org/x/mod/module"
)

// A Module is a module path to watch and where its tags live.
// An empty Repo means tags are not checked.
type Module struct {
	Path, Repo, TagPrefix string
}

// ParseModule parses PATH[=REPO[,PREFIX]]. Without a repository, modules at
// the root of a GitHub repository (or its /vN) use that repository.
func ParseModule(s string) (Module, error) {
	path, rest, explicit := strings.Cut(s, "=")
	if err := module.CheckPath(path); err != nil {
		return Module{}, err
	}
	m := Module{Path: path}
	if explicit {
		m.Repo, m.TagPrefix, _ = strings.Cut(rest, ",")
		if m.Repo == "" {
			return Module{}, fmt.Errorf("%s: empty repository", s)
		}
		return m, nil
	}
	prefix, _, _ := module.SplitPathVersion(path)
	if parts := strings.Split(prefix, "/"); len(parts) == 3 && parts[0] == "github.com" {
		m.Repo = "https://" + prefix
	}
	return m, nil
}

// ParseRecord returns the module path and version a record is for.
func ParseRecord(rec []byte) (path, version string, err error) {
	lines := bytes.Split(bytes.TrimSuffix(rec, []byte("\n")), []byte("\n"))
	if len(lines) == 2 {
		f, g := strings.Fields(string(lines[0])), strings.Fields(string(lines[1]))
		if len(f) == 3 && len(g) == 3 && f[1] != "" && g[0] == f[0] && g[1] == f[1]+"/go.mod" {
			return f[0], f[1], nil
		}
	}
	return "", "", fmt.Errorf("malformed record %q", rec)
}

// A Status says what was found for a version's tag.
type Status string

const (
	Tagged    Status = "tagged"
	Untagged  Status = "untagged"
	Pseudo    Status = "pseudo"
	Unchecked Status = "unchecked"
)

// An Event is a new version of a watched module.
type Event struct {
	Index           int64
	Module, Version string
	Status          Status
}

// Tags lists the tags in a repository.
type Tags interface {
	Tags(ctx context.Context, repo string) (map[string]bool, error)
}

// A Watcher turns records into events. It lists each repository's tags at
// most once, so it is meant to live for one run.
type Watcher struct {
	mods map[string]Module
	tags Tags
	seen map[string]map[string]bool
}

func New(mods []Module, tags Tags) *Watcher {
	w := &Watcher{mods: map[string]Module{}, tags: tags, seen: map[string]map[string]bool{}}
	for _, m := range mods {
		w.mods[m.Path] = m
	}
	return w
}

// Record returns the event for rec, or nil if its module is not watched.
func (w *Watcher) Record(ctx context.Context, index int64, rec []byte) (*Event, error) {
	path, version, err := ParseRecord(rec)
	if err != nil {
		return nil, err
	}
	m, ok := w.mods[path]
	if !ok {
		return nil, nil
	}
	e := &Event{Index: index, Module: path, Version: version, Status: Unchecked}
	switch {
	case module.IsPseudoVersion(version):
		e.Status = Pseudo
	case m.Repo != "":
		tags, ok := w.seen[m.Repo]
		if !ok {
			if tags, err = w.tags.Tags(ctx, m.Repo); err != nil {
				return nil, err
			}
			w.seen[m.Repo] = tags
		}
		e.Status = Untagged
		if tags[m.TagPrefix+strings.TrimSuffix(version, "+incompatible")] {
			e.Status = Tagged
		}
	}
	return e, nil
}
