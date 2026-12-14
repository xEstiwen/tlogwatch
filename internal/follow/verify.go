package follow

import (
	"context"
	"fmt"

	"golang.org/x/mod/sumdb/note"
	"golang.org/x/mod/sumdb/tlog"
)

const height = 8

// A Checkpoint is a verified tree head and the signed note it came from.
type Checkpoint struct {
	Tree tlog.Tree
	Note []byte
}

// A VerifyError means the log, or something between it and us, served data
// that does not check out. Network and server errors are not VerifyErrors.
type VerifyError struct {
	Reason string
	Err    error
	// Served holds what the server sent for the step that failed, by path.
	Served map[string][]byte
}

func (e *VerifyError) Error() string {
	if e.Err == nil {
		return "verification failed: " + e.Reason
	}
	return fmt.Sprintf("verification failed: %s: %v", e.Reason, e.Err)
}

func (e *VerifyError) Unwrap() error { return e.Err }

// Open verifies msg with v and parses the tree it signs. Signatures by keys
// other than v are ignored.
func Open(msg []byte, v note.Verifier) (Checkpoint, error) {
	n, err := note.Open(msg, note.VerifierList(v))
	if err != nil {
		return Checkpoint{}, err
	}
	tree, err := tlog.ParseTree([]byte(n.Text))
	if err != nil {
		return Checkpoint{}, err
	}
	return Checkpoint{Tree: tree, Note: msg}, nil
}

// Advance proves that next extends prev.
func Advance(ctx context.Context, c *Client, prev, next Checkpoint) error {
	switch {
	case next.Tree.N < prev.Tree.N:
		return &VerifyError{Reason: "rollback", Err: fmt.Errorf("tree size went from %d to %d", prev.Tree.N, next.Tree.N)}
	case next.Tree.N == prev.Tree.N:
		if next.Tree.Hash != prev.Tree.Hash {
			return &VerifyError{Reason: "fork", Err: fmt.Errorf("two hashes for tree size %d", next.Tree.N)}
		}
		return nil
	}
	r := newTileReader(ctx, c)
	p, err := tlog.ProveTree(next.Tree.N, prev.Tree.N, tlog.TileHashReader(next.Tree, r))
	if err != nil {
		return r.check(err)
	}
	if err := tlog.CheckTree(p, next.Tree.N, next.Tree.Hash, prev.Tree.N, prev.Tree.Hash); err != nil {
		return &VerifyError{Reason: "inconsistent", Err: err, Served: r.served}
	}
	return nil
}

// tileReader serves hash tiles over HTTP. tlog verifies them; fetch errors
// are kept so that they are not mistaken for verification failures.
type tileReader struct {
	ctx    context.Context
	c      *Client
	err    error
	cache  map[string][]byte // tlog checks cached tiles again on every use
	served map[string][]byte
}

func newTileReader(ctx context.Context, c *Client) *tileReader {
	return &tileReader{ctx: ctx, c: c, cache: map[string][]byte{}, served: map[string][]byte{}}
}

func (r *tileReader) Height() int { return height }

func (r *tileReader) ReadTiles(tiles []tlog.Tile) ([][]byte, error) {
	data := make([][]byte, len(tiles))
	for i, t := range tiles {
		b, ok := r.cache[t.Path()]
		if !ok {
			var err error
			if b, err = r.c.Get(r.ctx, t.Path()); err != nil {
				r.err = err
				return nil, err
			}
			r.cache[t.Path()] = b
		}
		data[i] = b
		r.served[t.Path()] = b
	}
	return data, nil
}

func (r *tileReader) SaveTiles([]tlog.Tile, [][]byte) {}

// check classifies an error from tlog: a fetch failure is returned as is,
// anything else means the tiles did not verify.
func (r *tileReader) check(err error) error {
	if r.err != nil {
		return r.err
	}
	return &VerifyError{Reason: "tile", Err: err, Served: r.served}
}
