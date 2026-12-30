package tei

import (
	"cbeta-zen/internal/catalog"
	"os"
	"testing"
)

func TestNoDocNumberMeta(t *testing.T) {
	xmlPath := os.Getenv("CBETA_TEST_XML")
	if xmlPath == "" {
		xmlPath = `F://佛经//xml-p5//T//T08//T08n0251.xml`
	}
	if _, err := os.Stat(xmlPath); err != nil {
		t.Skip("CBETA xml-p5 corpus not present; set CBETA_TEST_XML to run")
	}
	meta, _ := catalog.NewMetadata(`F://佛经//xml-p5`, `F://佛经`)
	d, err := ParseFile(xmlPath, meta)
	if err != nil {
		t.Fatal(err)
	}
	cnt := 0
	for _, p := range d.Passages {
		if p.Kind == "meta" {
			cnt++
		}
	}
	if cnt != 0 {
		t.Fatal("meta passages still emitted")
	}
}
