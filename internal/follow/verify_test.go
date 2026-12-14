package follow

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/sumdb/note"

	"github.com/xEstiwen/tlogwatch/internal/sumdbtest"
)

func records(from, to int, tag string) []string {
	var out []string
	for i := from; i < to; i++ {
		out = append(out, fmt.Sprintf("example.com/%s%d v1.0.0 h1:a=\nexample.com/%s%d v1.0.0/go.mod h1:b=\n", tag, i, tag, i))
	}
	return out
}

func verifier(t *testing.T, l *sumdbtest.Log) note.Verifier {
	t.Helper()
	v, err := note.NewVerifier(l.VerifierKey())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func open(t *testing.T, l *sumdbtest.Log, msg []byte) Checkpoint {
	t.Helper()
	cp, err := Open(msg, verifier(t, l))
	if err != nil {
		t.Fatal(err)
	}
	return cp
}

func client(l *sumdbtest.Log) *Client {
	srv := l.Server()
	return &Client{URL: srv.URL, HTTP: srv.Client()}
}

func wantVerifyError(t *testing.T, err error, reason string) *VerifyError {
	t.Helper()
	var ve *VerifyError
	if !errors.As(err, &ve) {
		t.Fatalf("got %v, want a *VerifyError", err)
	}
	if reason != "" && ve.Reason != reason {
		t.Fatalf("reason %q, want %q (%v)", ve.Reason, reason, err)
	}
	return ve
}

func TestAdvanceGrowth(t *testing.T) {
	l := sumdbtest.New(t)
	l.Add(records(0, 10, "m")...)
	old := open(t, l, l.Checkpoint())
	l.Add(records(10, 300, "m")...)
	cp := open(t, l, l.Checkpoint())
	if err := Advance(context.Background(), client(l), old, cp); err != nil {
		t.Fatal(err)
	}
}

// A cache in front of the log can serve a checkpoint older than one already
// seen. That is fine as long as it is on the same timeline.
func TestAdvanceOlderCheckpoint(t *testing.T) {
	l := sumdbtest.New(t)
	l.Add(records(0, 10, "m")...)
	small := open(t, l, l.Checkpoint())
	l.Add(records(10, 300, "m")...)
	large := open(t, l, l.Checkpoint())
	if err := Advance(context.Background(), client(l), large, small); err != nil {
		t.Fatal(err)
	}
}

func TestAdvanceOlderFork(t *testing.T) {
	l := sumdbtest.New(t)
	l.Add(records(0, 300, "m")...)
	f := l.ForkAt(5, records(5, 10, "x")...)
	err := Advance(context.Background(), client(l), open(t, l, l.Checkpoint()), open(t, f, f.Checkpoint()))
	wantVerifyError(t, err, "inconsistent")
}

func TestAdvanceForkSameSize(t *testing.T) {
	l := sumdbtest.New(t)
	l.Add(records(0, 10, "m")...)
	f := l.ForkAt(5, records(5, 10, "x")...)
	err := Advance(context.Background(), client(f), open(t, l, l.Checkpoint()), open(t, f, f.Checkpoint()))
	wantVerifyError(t, err, "fork")
}

func TestAdvanceForkLarger(t *testing.T) {
	l := sumdbtest.New(t)
	l.Add(records(0, 10, "m")...)
	f := l.ForkAt(5, records(5, 300, "x")...)
	err := Advance(context.Background(), client(f), open(t, l, l.Checkpoint()), open(t, f, f.Checkpoint()))
	ve := wantVerifyError(t, err, "inconsistent")
	if len(ve.Served) == 0 {
		t.Fatal("no tiles kept as evidence")
	}
}

func TestAdvanceTamperedHashTile(t *testing.T) {
	l := sumdbtest.New(t)
	l.Add(records(0, 10, "m")...)
	old := open(t, l, l.Checkpoint())
	l.Add(records(10, 300, "m")...)
	cp := open(t, l, l.Checkpoint())
	l.Mutate = func(path string, body []byte) []byte {
		if strings.HasPrefix(path, "tile/8/0/") {
			body = bytes.Clone(body)
			body[0] ^= 1
		}
		return body
	}
	ve := wantVerifyError(t, Advance(context.Background(), client(l), old, cp), "")
	if len(ve.Served) == 0 {
		t.Fatal("no tiles kept as evidence")
	}
}

func TestOpenBadSignature(t *testing.T) {
	l := sumdbtest.New(t)
	l.Add(records(0, 3, "m")...)
	msg := string(l.Checkpoint())
	i := strings.LastIndex(msg, " ")
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(msg[i+1:]))
	if err != nil {
		t.Fatal(err)
	}
	sig[len(sig)-1] ^= 1
	bad := msg[:i+1] + base64.StdEncoding.EncodeToString(sig) + "\n"
	if _, err := Open([]byte(bad), verifier(t, l)); err == nil {
		t.Fatal("Open accepted a bad signature")
	}
}

func TestOpenUnknownExtraSignature(t *testing.T) {
	l := sumdbtest.New(t)
	l.Add(records(0, 3, "m")...)
	msg := l.Checkpoint()
	n, err := note.Open(msg, note.VerifierList(verifier(t, l)))
	if err != nil {
		t.Fatal(err)
	}
	skey, _, err := note.GenerateKey(rand.Reader, "sumdbtest.example")
	if err != nil {
		t.Fatal(err)
	}
	other, err := note.NewSigner(skey)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := note.Sign(&note.Note{Text: n.Text}, other)
	if err != nil {
		t.Fatal(err)
	}
	extra := signed[bytes.LastIndex(signed[:len(signed)-1], []byte("\n"))+1:]
	cp, err := Open(append(bytes.Clone(msg), extra...), verifier(t, l))
	if err != nil {
		t.Fatal(err)
	}
	if cp.Tree.N != 3 {
		t.Fatalf("N = %d, want 3", cp.Tree.N)
	}
}

func TestClientRetries(t *testing.T) {
	defer func(b []time.Duration) { backoff = b }(backoff)
	backoff = []time.Duration{0, 0, 0}
	l := sumdbtest.New(t)
	l.Add(records(0, 3, "m")...)
	failures := 2
	l.Status = func(path string) int {
		if failures > 0 {
			failures--
			return 503
		}
		return 0
	}
	if _, err := client(l).Get(context.Background(), "latest"); err != nil {
		t.Fatal(err)
	}
	if failures != 0 {
		t.Fatalf("%d failures left", failures)
	}
}
