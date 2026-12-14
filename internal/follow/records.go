package follow

import (
	"bytes"
	"context"
	"fmt"

	"golang.org/x/mod/sumdb/tlog"
)

// Records calls fn for each record in [from, to) of the tree in cp, in
// order, after checking that it is the record the tree commits to.
func Records(ctx context.Context, c *Client, cp Checkpoint, from, to int64, fn func(index int64, record []byte) error) error {
	if from < 0 || from > to || to > cp.Tree.N {
		return fmt.Errorf("records [%d, %d) outside tree of size %d", from, to, cp.Tree.N)
	}
	if from == to {
		return nil
	}
	r := newTileReader(ctx, c)
	hashes := tlog.TileHashReader(cp.Tree, r)
	for first := from &^ (1<<height - 1); first < to; first += 1 << height {
		tile := tlog.Tile{H: height, L: -1, N: first >> height, W: int(min(1<<height, cp.Tree.N-first))}
		data, err := c.Get(ctx, tile.Path())
		if err != nil {
			return err
		}
		r.served = map[string][]byte{tile.Path(): data}
		recs := split(data)
		if len(recs) != tile.W {
			return &VerifyError{Reason: "data tile", Err: fmt.Errorf("%s holds %d records, want %d", tile.Path(), len(recs), tile.W), Served: r.served}
		}
		lo, hi := max(from, first), min(to, first+int64(tile.W))
		indexes := make([]int64, 0, hi-lo)
		for i := lo; i < hi; i++ {
			indexes = append(indexes, tlog.StoredHashIndex(0, i))
		}
		leaves, err := hashes.ReadHashes(indexes)
		if err != nil {
			return r.check(err)
		}
		for i := lo; i < hi; i++ {
			rec := recs[i-first]
			if tlog.RecordHash(rec) != leaves[i-lo] {
				return &VerifyError{Reason: "record", Err: fmt.Errorf("record %d does not match the tree", i), Served: r.served}
			}
			if err := fn(i, rec); err != nil {
				return err
			}
		}
	}
	return nil
}

// split cuts a data tile into records. Each record ends in a newline and
// records are separated by a blank line.
func split(data []byte) [][]byte {
	var recs [][]byte
	for len(data) > 0 {
		i := bytes.Index(data, []byte("\n\n"))
		if i < 0 {
			return append(recs, data)
		}
		recs = append(recs, data[:i+1])
		data = data[i+2:]
	}
	return recs
}
