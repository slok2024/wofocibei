package db

import (
	"context"
	"encoding/json"
	"os"
	"testing"
)

func TestSampleQueries(t *testing.T) {
	p := `F:/佛经/CBETA-Zen/testdata/sample.db`
	if _, err := os.Stat(p); err != nil {
		t.Skip("sample db absent")
	}
	ctx := context.Background()
	d, err := OpenReader(ctx, p, 4, 32768)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	r, err := d.Search(ctx, SearchParams{Q: "般若", Mode: "phrase", Limit: 10, Lang: "s"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	t.Logf("search len=%d", len(b))
	if _, err = d.Locate(ctx, "A1057", "s"); err != nil {
		t.Fatal(err)
	}
	if _, err = d.DocumentDetail(ctx, "A091n1057", "s"); err != nil {
		t.Fatal(err)
	}
	if _, err = d.ReadPassages(ctx, ReadParams{DocID: 2, JuanNo: 1, Limit: 5, Lang: "s", WithNotes: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Overview(ctx); err != nil {
		t.Fatal(err)
	}
}
