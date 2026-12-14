// Package watch picks watched modules out of checksum database records and
// checks each new version against the tags in its repository.
package watch

import (
	"context"
	"fmt"
	"slices"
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

// ParseRecord returns the module versions a record names. The go command
// takes any line that starts with "path version " as a hash for that
// module version, so every line counts, whatever the rest of the record.
func ParseRecord(rec []byte) []module.Version {
	var vs []module.Version
	for line := range strings.Lines(string(rec)) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		v := module.Version{Path: f[0], Version: strings.TrimSuffix(f[1], "/go.mod")}
		if !slices.Contains(vs, v) {
			vs = append(vs, v)
		}
	}
	return vs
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

// Record returns the events for the watched modules rec names.
func (w *Watcher) Record(ctx context.Context, index int64, rec []byte) ([]Event, error) {
	var events []Event
	for _, v := range ParseRecord(rec) {
		m, ok := w.mods[v.Path]
		if !ok {
			continue
		}
		status, err := w.status(ctx, m, v.Version)
		if err != nil {
			return nil, err
		}
		events = append(events, Event{Index: index, Module: v.Path, Version: v.Version, Status: status})
	}
	return events, nil
}

func (w *Watcher) status(ctx context.Context, m Module, version string) (Status, error) {
	if module.IsPseudoVersion(version) {
		return Pseudo, nil
	}
	if m.Repo == "" {
		return Unchecked, nil
	}
	tags, ok := w.seen[m.Repo]
	if !ok {
		var err error
		if tags, err = w.tags.Tags(ctx, m.Repo); err != nil {
			return "", err
		}
		w.seen[m.Repo] = tags
	}
	if tags[m.TagPrefix+strings.TrimSuffix(version, "+incompatible")] {
		return Tagged, nil
	}
	return Untagged, nil
}
