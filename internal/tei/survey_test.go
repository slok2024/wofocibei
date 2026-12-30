package tei

import (
	"cbeta-zen/internal/catalog"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRandomSurvey(t *testing.T) {
	if _, err := os.Stat(`F://佛经//xml-p5`); err != nil {
		t.Skip("corpus absent")
	}
	meta, _ := catalog.NewMetadata(`F:/佛经/xml-p5`, `F:/佛经`)
	var fs []string
	filepath.Walk(`F:/佛经/xml-p5`, func(p string, i os.FileInfo, e error) error {
		if e == nil && !i.IsDir() && strings.HasSuffix(p, ".xml") {
			fs = append(fs, p)
		}
		return nil
	})
	rand.Seed(7)
	noPass, noAuth, noTitle, emptyText, mkP, noteDocs, totalPass := 0, 0, 0, 0, 0, 0, 0
	for i := 0; i < 180; i++ {
		p := fs[rand.Intn(len(fs))]
		d, err := ParseFile(p, meta)
		if err != nil {
			t.Errorf("parse %s: %v", p, err)
			continue
		}
		if len(d.Passages) == 0 {
			noPass++
		}
		if meta.Authority[d.WorkID] == nil {
			noAuth++
		}
		if d.Title == "" {
			noTitle++
		}
		if len(d.Notes) > 0 {
			noteDocs++
		}
		for _, ps := range d.Passages {
			if strings.TrimSpace(ps.Text) == "" {
				emptyText++
			}
			if ps.Markers != "" {
				mkP++
			}
			totalPass++
		}
	}
	t.Logf("180 random files: noPass=%d noAuth=%d noTitle=%d emptyText=%d markedPassages=%d/%d noteDocs=%d", noPass, noAuth, noTitle, emptyText, mkP, totalPass, noteDocs)
}
