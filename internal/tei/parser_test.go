package tei

import (
	"cbeta-zen/internal/catalog"
	"os"
	"path/filepath"
	"testing"
)

func TestParseSamples(t *testing.T) {
	if _, err := os.Stat(`F://佛经//xml-p5`); err != nil {
		t.Skip("corpus absent")
	}
	meta, err := catalog.NewMetadata(`F:/佛经/xml-p5`, `F:/佛经`)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{`T\T08\T08n0251.xml`, `T\T01\T01n0001.xml`, `J\J31\J31nB271.xml`, `B\B00\B00na001.xml`} {
		d, err := ParseFile(filepath.Join(`F:/佛经/xml-p5`, rel), meta)
		if err != nil {
			t.Fatal(err)
		}
		chars := int64(0)
		mk := 0
		for _, p := range d.Passages {
			chars += int64(len([]rune(p.Text)))
			if p.Markers != "" {
				mk++
			}
		}
		t.Logf("%s work=%s vol=%d title=%s byline=%s passages=%d chars=%d notes=%d juans=%d outlines=%d markedP=%d", rel, d.WorkID, d.Vol, d.Title, d.Byline, len(d.Passages), chars, len(d.Notes), len(d.Juans), len(d.Outlines), mk)
		foundHeart := false
		for _, p := range d.Passages {
			if p.Text == "" {
				t.Errorf("empty text")
			}
			if mk > 0 && p.Markers != "" && len(d.Notes) > 0 && foundHeart == false {
				t.Logf("  sample marker: %.50s -> %s", p.Text, p.Markers)
				foundHeart = true
			}
		}
		for i := 0; i < 3 && i < len(d.Notes); i++ {
			t.Logf("  note %s (%s): %.60s", d.Notes[i].Key, d.Notes[i].Type, d.Notes[i].Text)
		}
	}
}
