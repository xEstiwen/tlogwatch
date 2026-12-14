package sumdbtest

import (
	"fmt"
	"io"
	"net/http"
	"testing"

	"golang.org/x/mod/sumdb/note"
	"golang.org/x/mod/sumdb/tlog"
)

func record(i int) string {
	return fmt.Sprintf("example.com/m%d v1.0.0 h1:a=\nexample.com/m%d v1.0.0/go.mod h1:b=\n", i, i)
}

type httpTiles struct {
	t   *testing.T
	url string
}

func (r httpTiles) Height() int { return 8 }

func (r httpTiles) ReadTiles(tiles []tlog.Tile) ([][]byte, error) {
	var out [][]byte
	for _, tile := range tiles {
		resp, err := http.Get(r.url + "/" + tile.Path())
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

func (r httpTiles) SaveTiles([]tlog.Tile, [][]byte) {}

func TestFakeLogVerifies(t *testing.T) {
	l := New(t)
	for i := range 10 {
		l.Add(record(i))
	}
	small := l.Checkpoint()
	for i := 10; i < 300; i++ {
		l.Add(record(i))
	}
	srv := l.Server()

	v, err := note.NewVerifier(l.VerifierKey())
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(srv.URL + "/latest")
	if err != nil {
		t.Fatal(err)
	}
	latest, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	trees := make([]tlog.Tree, 2)
	for i, msg := range [][]byte{small, latest} {
		n, err := note.Open(msg, note.VerifierList(v))
		if err != nil {
			t.Fatal(err)
		}
		if trees[i], err = tlog.ParseTree([]byte(n.Text)); err != nil {
			t.Fatal(err)
		}
	}
	if trees[0].N != 10 || trees[1].N != 300 {
		t.Fatalf("tree sizes %d, %d; want 10, 300", trees[0].N, trees[1].N)
	}

	hr := tlog.TileHashReader(trees[1], httpTiles{t, srv.URL})
	p, err := tlog.ProveTree(300, 10, hr)
	if err != nil {
		t.Fatal(err)
	}
	if err := tlog.CheckTree(p, 300, trees[1].Hash, 10, trees[0].Hash); err != nil {
		t.Fatal(err)
	}
}
