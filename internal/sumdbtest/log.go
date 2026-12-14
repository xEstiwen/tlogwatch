// Package sumdbtest serves an in-memory checksum database for tests.
package sumdbtest

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"golang.org/x/mod/sumdb/note"
	"golang.org/x/mod/sumdb/tlog"
)

const height = 8

// A Log is a checksum database held in memory and served over HTTP with
// the same paths as sum.golang.org.
type Log struct {
	t      testing.TB
	skey   string
	vkey   string
	signer note.Signer

	mu      sync.Mutex
	hashes  []tlog.Hash
	records [][]byte
	server  *httptest.Server

	// Mutate, if set, rewrites every response body before it is sent.
	Mutate func(path string, body []byte) []byte
	// Status, if set and non-zero for a path, is sent with an empty body.
	Status func(path string) int
}

// New returns an empty log signed by a fresh key.
func New(t testing.TB) *Log {
	t.Helper()
	skey, vkey, err := note.GenerateKey(rand.Reader, "sumdbtest.example")
	if err != nil {
		t.Fatal(err)
	}
	return newWithKey(t, skey, vkey)
}

func newWithKey(t testing.TB, skey, vkey string) *Log {
	t.Helper()
	signer, err := note.NewSigner(skey)
	if err != nil {
		t.Fatal(err)
	}
	return &Log{t: t, skey: skey, vkey: vkey, signer: signer}
}

// VerifierKey returns the key that verifies the log's checkpoints.
func (l *Log) VerifierKey() string { return l.vkey }

// Add appends records to the log.
func (l *Log) Add(records ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range records {
		h, err := tlog.StoredHashes(int64(len(l.records)), []byte(r), l.hashReader())
		if err != nil {
			l.t.Fatal(err)
		}
		l.hashes = append(l.hashes, h...)
		l.records = append(l.records, []byte(r))
	}
}

// ForkAt returns a log with the same key that holds the first n records of
// l followed by records.
func (l *Log) ForkAt(n int64, records ...string) *Log {
	f := newWithKey(l.t, l.skey, l.vkey)
	l.mu.Lock()
	prefix := l.records[:n]
	l.mu.Unlock()
	for _, r := range prefix {
		f.Add(string(r))
	}
	f.Add(records...)
	return f
}

// Checkpoint returns the signed note for the current tree.
func (l *Log) Checkpoint() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.checkpoint()
}

func (l *Log) checkpoint() []byte {
	n := int64(len(l.records))
	h, err := tlog.TreeHash(n, l.hashReader())
	if err != nil {
		l.t.Fatal(err)
	}
	msg, err := note.Sign(&note.Note{Text: string(tlog.FormatTree(tlog.Tree{N: n, Hash: h}))}, l.signer)
	if err != nil {
		l.t.Fatal(err)
	}
	return msg
}

func (l *Log) hashReader() tlog.HashReader {
	return tlog.HashReaderFunc(func(indexes []int64) ([]tlog.Hash, error) {
		out := make([]tlog.Hash, len(indexes))
		for i, x := range indexes {
			if x < 0 || x >= int64(len(l.hashes)) {
				return nil, fmt.Errorf("hash %d not stored", x)
			}
			out[i] = l.hashes[x]
		}
		return out, nil
	})
}

// Server returns the HTTP server for the log, starting it on first use.
func (l *Log) Server() *httptest.Server {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.server == nil {
		l.server = httptest.NewServer(http.HandlerFunc(l.serve))
		l.t.Cleanup(l.server.Close)
	}
	return l.server
}

func (l *Log) serve(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/")
	if l.Status != nil {
		if code := l.Status(path); code != 0 {
			w.WriteHeader(code)
			return
		}
	}
	body, ok := l.body(path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if l.Mutate != nil {
		body = l.Mutate(path, body)
	}
	w.Write(body)
}

func (l *Log) body(path string) ([]byte, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if path == "latest" {
		return l.checkpoint(), true
	}
	tile, err := tlog.ParseTilePath(path)
	if err != nil || tile.H != height {
		return nil, false
	}
	if tile.L == -1 {
		start := tile.N << height
		end := start + int64(tile.W)
		if end > int64(len(l.records)) {
			return nil, false
		}
		var b []byte
		for _, rec := range l.records[start:end] {
			b = append(b, rec...)
			b = append(b, '\n')
		}
		return b, true
	}
	data, err := tlog.ReadTileData(tile, l.hashReader())
	if err != nil {
		return nil, false
	}
	return data, true
}
