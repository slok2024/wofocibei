package catalog

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Canon describes a Buddhist canon from CBETA canons.json.
type Canon struct {
	Code        string `json:"-"`
	TitleEn     string `json:"title"`
	TitleZh     string `json:"title-zh"`
	ShortZh     string `json:"short-title-zh"`
	Abbrev      string `json:"abbreviation"`
	VolumesDecl int    `json:"volumes"`
}

// Contributor is a normalized creator/translator record.
type Contributor struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

// Place describes translation location metadata.
type Place struct {
	Name string `json:"name"`
	ID   string `json:"id"`
	Lat  any    `json:"lat"`
	Lng  any    `json:"long"`
}

// AuthorityWork is the official CBETA Authority-Databases work metadata record.
type AuthorityWork struct {
	AuthorityID  string        `json:"authorityID"`
	Vol          string        `json:"vol"`
	Type         string        `json:"type"`
	Category     string        `json:"category"`
	OrigCategory string        `json:"orig_category"`
	Title        string        `json:"title"`
	Juans        int           `json:"juans"`
	CJKChars     int           `json:"cjk_chars"`
	EnWords      int           `json:"en_words"`
	Byline       string        `json:"byline"`
	Dynasty      string        `json:"dynasty"`
	TimeFrom     int           `json:"time_from"`
	TimeTo       int           `json:"time_to"`
	Contributors []Contributor `json:"contributors"`
	Places       []Place       `json:"places"`
	Alt          string        `json:"alt"`
	Fulltext     bool          `json:"fulltext"`
}

// BuleiNode is one node of CBETA's official 23-category classification tree.
type BuleiNode struct {
	ID       int64  `json:"id"`
	ParentID int64  `json:"parent_id"`
	Depth    int    `json:"depth"`
	Label    string `json:"label"`
	WorkID   string `json:"work_id,omitempty"`
	JuanFrom int    `json:"juan_from,omitempty"`
	JuanTo   int    `json:"juan_to,omitempty"`
	Order    int    `json:"order"`
}

type gaijiEntry struct {
	Unicode     string `json:"unicode"`
	UniChar     string `json:"uni_char"`
	NormBig5    string `json:"norm_big5_char"`
	Composition string `json:"composition"`
}

// Metadata bundles all external classification and authority catalogs.
type Metadata struct {
	Canons     map[string]Canon
	Authority  map[string]*AuthorityWork
	Gaiji      map[string]string
	Bulei      []BuleiNode
	RootCodes  []string
	Canonicals map[string]string // canonical full name -> short alias (e.g. 大正藏)
}

var (
	reEntity   = regexp.MustCompile(`&([A-Za-z0-9]+);`)
	reNumStart = regexp.MustCompile(`^(\d+)(.*)$`)
)

// NewMetadata loads canons.json, authority JSONs, gaiji table and bulei.txt.
func NewMetadata(repoRoot string, metaRoot string) (*Metadata, error) {
	m := &Metadata{
		Canons:     map[string]Canon{},
		Authority:  map[string]*AuthorityWork{},
		Gaiji:      map[string]string{},
		Canonicals: map[string]string{},
	}

	// 1. canons.json
	canonPath := filepath.Join(repoRoot, "canons.json")
	if b, err := os.ReadFile(canonPath); err == nil {
		var raw map[string]Canon
		if err := json.Unmarshal(b, &raw); err == nil {
			for code, c := range raw {
				c.Code = code
				m.Canons[code] = c
			}
		}
	}
	codes := make([]string, 0, len(m.Canons))
	for k := range m.Canons {
		codes = append(codes, k)
	}
	// Longest prefix first (ZW, GA, TX before single letters).
	sort.Slice(codes, func(i, j int) bool {
		if len(codes[i]) != len(codes[j]) {
			return len(codes[i]) > len(codes[j])
		}
		return codes[i] < codes[j]
	})
	m.RootCodes = codes
	for _, c := range m.Canons {
		if c.ShortZh != "" {
			m.Canonicals[c.ShortZh] = c.Code
		}
	}

	// 2. Gaiji character fallback table
	gaijiPath := filepath.Join(metaRoot, "catalog-data", "cbeta_gaiji.json")
	if b, err := os.ReadFile(gaijiPath); err == nil {
		var raw map[string]gaijiEntry
		if json.Unmarshal(b, &raw) == nil {
			for k, v := range raw {
				ch := v.UniChar
				if ch == "" {
					ch = v.NormBig5
				}
				if ch == "" {
					ch = v.Composition
				}
				m.Gaiji[k] = ch
			}
		}
	}

	// 3. Authority-Databases json
	authDir := filepath.Join(metaRoot, "Authority-Databases", "authority_catalog", "json")
	files, _ := filepath.Glob(filepath.Join(authDir, "*.json"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var rec map[string]*AuthorityWork
		_ = json.Unmarshal(b, &rec)
		for id, w := range rec {
			if w != nil {
				m.Authority[id] = w
			}
		}
	}

	// 4. Bulei category tree
	buleiPath := filepath.Join(metaRoot, "catalog-data", "bulei.txt")
	if err := m.loadBulei(buleiPath); err != nil {
		return nil, fmt.Errorf("load bulei: %w", err)
	}
	return m, nil
}

func (m *Metadata) decodeEntities(s string) string {
	return reEntity.ReplaceAllStringFunc(s, func(ent string) string {
		key := strings.TrimSuffix(strings.TrimPrefix(ent, "&"), ";")
		if v, ok := m.Gaiji[key]; ok {
			return v
		}
		return ent
	})
}

func (m *Metadata) loadBulei(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	var stack []int64 // stack[depth] = node ID
	var lastID int64
	nextID := int64(1)
	order := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \t\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		depth := 0
		for depth < len(line) && line[depth] == '\t' {
			depth++
		}
		if depth > 32 {
			continue
		}
		fields := strings.SplitN(trimmed, "\t", 2)
		col0 := strings.TrimSpace(fields[0])
		if col0 == "" {
			continue
		}
		label := m.cleanBuleiLabel(col0)
		wid, jf, jt := m.extractWorkInfo(col0)

		parentID := int64(0)
		if depth > 0 && depth-1 < len(stack) {
			parentID = stack[depth-1]
		}
		n := BuleiNode{
			ID:       nextID,
			ParentID: parentID,
			Depth:    depth,
			Label:    label,
			WorkID:   wid,
			JuanFrom: jf,
			JuanTo:   jt,
			Order:    order,
		}
		order++
		nextID++
		m.Bulei = append(m.Bulei, n)
		lastID = n.ID
		if depth >= len(stack) {
			stack = append(stack, make([]int64, depth-len(stack)+1)...)
		}
		stack[depth] = lastID
		// truncate deeper stale entries
		if len(stack) > depth+1 {
			stack = stack[:depth+1]
		}
	}
	return sc.Err()
}

func (m *Metadata) cleanBuleiLabel(col0 string) string {
	s := m.decodeEntities(col0)
	fields := strings.Fields(s)
	if len(fields) >= 3 {
		if len(fields[0]) == 2 && isAllDigits(fields[0]) {
			if strings.HasPrefix(fields[2], "T") && strings.Contains(fields[2], "-") {
				return fields[0] + " " + fields[1]
			}
		}
	}
	return s
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (m *Metadata) extractWorkInfo(col0 string) (string, int, int) {
	fields := strings.Fields(col0)
	if len(fields) == 0 {
		return "", 0, 0
	}
	tok := fields[0]
	if strings.Contains(tok, "/") {
		return "", 0, 0
	}
	base := tok
	jf, jt := 0, 0
	if idx := strings.Index(tok, "_"); idx >= 0 {
		base = tok[:idx]
		rng := tok[idx+1:]
		parts := strings.Split(rng, "..")
		jf, _ = strconv.Atoi(parts[0])
		if len(parts) == 2 {
			jt, _ = strconv.Atoi(parts[1])
		} else {
			jt = jf
		}
	}
	if strings.ContainsAny(base, ".,()-_~") || base == "" {
		return "", 0, 0
	}
	for _, code := range m.RootCodes {
		if strings.HasPrefix(base, code) && len(base) > len(code) {
			if !validWorkRest(base[len(code):]) {
				continue
			}
			if _, ok := m.Authority[base]; ok {
				return base, jf, jt
			}
		}
	}
	return "", 0, 0
}

func validWorkRest(s string) bool {
	if len(s) < 3 || len(s) > 7 {
		return false
	}
	hasDigit := false
	for _, r := range s {
		if r >= '0' && r <= '9' {
			hasDigit = true
			continue
		}
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
			continue
		}
		return false
	}
	return hasDigit
}

// CanonicalWorkID derives canonical work ID (e.g. T0001, JB271, Ba001, ZWa001) from idno canon/no.
func CanonicalWorkID(canon, no string) string {
	canon = strings.TrimSpace(canon)
	no = strings.TrimSpace(no)
	if no == "" {
		return canon
	}
	if m := reNumStart.FindStringSubmatch(no); m != nil {
		n, err := strconv.Atoi(m[1])
		if err == nil {
			return canon + fmt.Sprintf("%04d", n) + m[2]
		}
	}
	return canon + no
}

// GaijiChar returns Unicode fallback character for a reference like #CB00001.
func (m *Metadata) GaijiChar(ref string) string {
	key := strings.TrimPrefix(ref, "#")
	return m.Gaiji[key]
}
