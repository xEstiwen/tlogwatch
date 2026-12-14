package follow

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/xEstiwen/tlogwatch/internal/sumdbtest"
)

func collect(t *testing.T, l *sumdbtest.Log, from, to int64) ([]int64, [][]byte, error) {
	t.Helper()
	var idx []int64
	var recs [][]byte
	err := Records(context.Background(), client(l), open(t, l, l.Checkpoint()), from, to,
		func(i int64, rec []byte) error {
			idx = append(idx, i)
			recs = append(recs, bytes.Clone(rec))
			return nil
		})
	return idx, recs, err
}

func TestRecordsRange(t *testing.T) {
	l := sumdbtest.New(t)
	want := records(0, 300, "m")
	l.Add(want...)
	idx, recs, err := collect(t, l, 250, 300)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx) != 50 || idx[0] != 250 || idx[49] != 299 {
		t.Fatalf("indexes %v", idx)
	}
	for i, rec := range recs {
		if string(rec) != want[250+i] {
			t.Fatalf("record %d = %q, want %q", 250+i, rec, want[250+i])
		}
	}
}

func TestRecordsPartialEdges(t *testing.T) {
	l := sumdbtest.New(t)
	l.Add(records(0, 10, "m")...)
	idx, _, err := collect(t, l, 3, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx) != 2 || idx[0] != 3 || idx[1] != 4 {
		t.Fatalf("indexes %v, want [3 4]", idx)
	}
}

func TestRecordsManyTiles(t *testing.T) {
	l := sumdbtest.New(t)
	l.Add(records(0, 700, "m")...)
	idx, _, err := collect(t, l, 0, 700)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx) != 700 {
		t.Fatalf("%d records, want 700", len(idx))
	}
	for i, x := range idx {
		if x != int64(i) {
			t.Fatalf("index %d at position %d", x, i)
		}
	}
}

func TestRecordsTamperedData(t *testing.T) {
	l := sumdbtest.New(t)
	l.Add(records(0, 10, "m")...)
	l.Mutate = func(path string, body []byte) []byte {
		if strings.HasPrefix(path, "tile/8/data/") {
			return bytes.Replace(body, []byte("m7 v1.0.0 h1:a="), []byte("m7 v1.0.1 h1:a="), 1)
		}
		return body
	}
	_, _, err := collect(t, l, 0, 10)
	ve := wantVerifyError(t, err, "record")
	if !bytes.Contains(ve.Served["tile/8/data/000.p/10"], []byte("m7 v1.0.1")) {
		t.Fatalf("tampered data tile not kept as evidence: %v", ve.Served)
	}
}

func TestRecordsDroppedRecord(t *testing.T) {
	l := sumdbtest.New(t)
	recs := records(0, 10, "m")
	l.Add(recs...)
	l.Mutate = func(path string, body []byte) []byte {
		if strings.HasPrefix(path, "tile/8/data/") {
			return bytes.Replace(body, []byte(recs[4]+"\n"), nil, 1)
		}
		return body
	}
	_, _, err := collect(t, l, 0, 10)
	wantVerifyError(t, err, "data tile")
}

func TestRecordsFetchesEachTileOnce(t *testing.T) {
	l := sumdbtest.New(t)
	l.Add(records(0, 3000, "m")...)
	var mu sync.Mutex
	seen := map[string]int{}
	l.Status = func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		seen[path]++
		return 0
	}
	if _, _, err := collect(t, l, 0, 3000); err != nil {
		t.Fatal(err)
	}
	for path, n := range seen {
		if n > 1 {
			t.Errorf("%s fetched %d times", path, n)
		}
	}
}
