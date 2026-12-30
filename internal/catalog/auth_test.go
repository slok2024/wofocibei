package catalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAuthLoadErrors(t *testing.T) {
	files, _ := filepath.Glob(`F:/佛经/Authority-Databases/authority_catalog/json/*.json`)
	if len(files) == 0 {
		t.Skip("authority json absent")
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		var m map[string]*AuthorityWork
		if err := json.Unmarshal(b, &m); err != nil {
			t.Logf("%s ERROR: %v", filepath.Base(f), err)
		}
	}
}
