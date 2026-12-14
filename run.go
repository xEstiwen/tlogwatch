package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"

	"golang.org/x/mod/sumdb/note"

	"github.com/xEstiwen/tlogwatch/internal/follow"
	"github.com/xEstiwen/tlogwatch/internal/watch"
)

// Exit codes. When several apply, the highest wins.
const (
	exitReported = 1
	exitUntagged = 2
	exitVerify   = 3
	exitError    = 4
)

type config struct {
	State, URL, Key string
	JSON            bool
	Modules         []watch.Module
	Tags            watch.Tags
	HTTP            *http.Client
}

func run(ctx context.Context, cfg config, stdout, stderr io.Writer) int {
	var (
		code        int
		stored, msg []byte
	)
	fail := func(err error) int {
		fmt.Fprintf(stderr, "tlogwatch: %v\n", err)
		var ve *follow.VerifyError
		if !errors.As(err, &ve) {
			return max(code, exitError)
		}
		if err := writeEvidence(cfg.State+".evidence", ve, stored, msg); err != nil {
			fmt.Fprintf(stderr, "tlogwatch: writing evidence: %v\n", err)
		} else {
			fmt.Fprintf(stderr, "tlogwatch: evidence in %s\n", cfg.State+".evidence")
		}
		return max(code, exitVerify)
	}

	v, err := note.NewVerifier(cfg.Key)
	if err != nil {
		return fail(fmt.Errorf("-key: %v", err))
	}
	stored, err = readState(cfg.State)
	if err != nil {
		return fail(err)
	}
	var prev follow.Checkpoint
	if stored != nil {
		if prev, err = follow.Open(stored, v); err != nil {
			return fail(fmt.Errorf("state file %s does not verify with the configured key: %v", cfg.State, err))
		}
	}

	c := &follow.Client{URL: cfg.URL, HTTP: cfg.HTTP}
	if msg, err = c.Get(ctx, "latest"); err != nil {
		return fail(err)
	}
	next, err := follow.Open(msg, v)
	if err != nil {
		return fail(&follow.VerifyError{Reason: "checkpoint", Err: err})
	}
	if stored == nil {
		if err := writeState(cfg.State, msg); err != nil {
			return fail(err)
		}
		return 0
	}
	if err := follow.Advance(ctx, c, prev, next); err != nil {
		return fail(err)
	}
	if next.Tree.N <= prev.Tree.N {
		return 0 // nothing new, or an older view of the same log
	}

	for _, m := range cfg.Modules {
		if m.Repo == "" {
			fmt.Fprintf(stderr, "tlogwatch: %s: no repository given, tags not checked\n", m.Path)
		}
	}
	w := watch.New(cfg.Modules, cfg.Tags)
	err = follow.Records(ctx, c, next, prev.Tree.N, next.Tree.N, func(i int64, rec []byte) error {
		events, err := w.Record(ctx, i, rec)
		for _, e := range events {
			if err := report(stdout, e, cfg.JSON); err != nil {
				return err
			}
			code = max(code, exitReported)
			if e.Status == watch.Untagged {
				code = max(code, exitUntagged)
			}
		}
		return err
	})
	if err != nil {
		return fail(err)
	}
	if err := writeState(cfg.State, msg); err != nil {
		return fail(err)
	}
	return code
}

// report prints e. If it cannot, the run must not advance the state, or
// the version would never be reported.
func report(w io.Writer, e watch.Event, asJSON bool) error {
	if !asJSON {
		_, err := fmt.Fprintf(w, "%d %s %s %s\n", e.Index, e.Module, e.Version, e.Status)
		return err
	}
	return json.NewEncoder(w).Encode(struct {
		Index   int64        `json:"index"`
		Module  string       `json:"module"`
		Version string       `json:"version"`
		Status  watch.Status `json:"status"`
	}{e.Index, e.Module, e.Version, e.Status})
}

// writeEvidence records what was seen when verification failed, so that it
// can be shown to someone else.
func writeEvidence(path string, ve *follow.VerifyError, stored, latest []byte) error {
	var b bytes.Buffer
	fmt.Fprintf(&b, "tlogwatch %v\n", ve)
	if stored != nil {
		fmt.Fprintf(&b, "\n-- stored checkpoint --\n%s", stored)
	}
	fmt.Fprintf(&b, "\n-- served latest --\n%s", latest)
	for _, p := range slices.Sorted(maps.Keys(ve.Served)) {
		fmt.Fprintf(&b, "\n-- served %s (base64) --\n", p)
		enc := base64.StdEncoding.EncodeToString(ve.Served[p])
		for len(enc) > 76 {
			b.WriteString(enc[:76] + "\n")
			enc = enc[76:]
		}
		b.WriteString(enc + "\n")
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}
