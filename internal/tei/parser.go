package tei

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"cbeta-zen/internal/catalog"
)

// Passage is a searchable/readable structural unit of a document.
type Passage struct {
	JuanNo  int
	Page    string
	Line    string
	EndLine string
	Kind    string
	Level   int
	Section string
	Text    string
	Markers string // JSON [[pos,"code1,code2"],...]
	Spans   string // JSON [[start,end,"i"],...] inline notes
}

// JuanStat summarizes one juan/scroll within a document.
type JuanStat struct {
	JuanNo     int
	Label      string
	StartSeq   int
	EndSeq     int // exclusive
	PassageCnt int
	CharCount  int64
}

// Outline is a TOC entry linked to a passage sequence index.
type Outline struct {
	JuanNo     int
	PassageSeq int
	Level      int
	Title      string
}

// Note is a footnote / collation note / critical apparatus entry from <back>.
type Note struct {
	N      string
	Type   string
	Key    string
	Target string
	Text   string
}

// Document is the parsed result of one XML file.
type Document struct {
	FileID     string
	WorkID     string
	Canon      string
	Vol        int
	VolCode    string
	NoText     string
	Title      string // file-specific title (may include juan range)
	WorkTitle  string // canonical clean title
	CanonZh    string
	Byline     string
	Extent     string
	SourceBibl string
	PubDate    string
	Passages   []Passage
	Juans      []JuanStat
	Outlines   []Outline
	Notes      []Note
	CharCount  int64
}

type posCode struct {
	pos  int
	code string
}

type spanMark struct {
	s, e int
	kind string
}

type rawPassage struct {
	juanNo  int
	page    string
	line    string
	endLine string
	kind    string
	level   int
	section string
	text    string
	marks   []posCode
	spans   []spanMark
	charLen int
}

type headingEnt struct {
	level int
	title string
}

type juanAgg struct {
	juanNo     int
	label      string
	startSeq   int
	endSeq     int
	passageCnt int
	charCount  int64
	seen       bool
}

type parser struct {
	meta *catalog.Metadata
	dec  *xml.Decoder
	path string

	stack []string

	inBody   bool
	inBack   bool
	bodyDone bool

	// Header capture
	titleLevel string
	titleLang  string
	inTitle    bool
	titleM     string
	titleS     string
	titleCur   strings.Builder
	inAuthor   bool
	authorBuf  strings.Builder
	inBibl     bool
	biblBuf    strings.Builder
	inExtent   bool
	extentBuf  strings.Builder
	inPubDate  bool
	dateBuf    strings.Builder
	idnoStack  []string // types of open idno
	idnoVals   map[string]string
	inWitness  bool
	witID      string
	witBuf     strings.Builder
	witnesses  map[string]string

	// Mulu capture
	docNumDepth      int
	muluDepth        int
	muluBuf          strings.Builder
	muluLevel        int
	pendingMuluLevel int

	// Juan capture
	juanDepth    int
	juanFun      string
	juanNumStr   string
	juanOpenDone bool
	jheadDepth   int
	jheadBuf     strings.Builder
	curJuan      int
	juanAggs     map[int]*juanAgg
	juanOrder    []int

	// Body block accumulator
	buf      strings.Builder
	curRunes int
	bKind    string
	bLevel   int
	bJuan    int
	bPage    string
	bLine    string
	lastLine string
	bSection string
	marks    []posCode
	spans    []spanMark

	// Note inside body (inline note)
	bodyNoteDepth int
	bodyNoteStart []int
	bodyNotePlace []string

	// Inline apparatus (rare): only emit lem text
	rdgDepth int
	sicDepth int

	// Gaiji <g>
	gStack []gFrame

	// Section headings stack
	headings []headingEnt
	divDepth int

	// Back note / app capture
	noteDepth int
	noteAttr  map[string]string
	noteBuf   strings.Builder

	appDepth  int
	appFrom   string
	appLem    strings.Builder
	appRdg    strings.Builder
	inAppLem  bool
	inAppRdg  bool
	appRdgs   []string
	appRdgWit string

	raws       []rawPassage
	outlines   []Outline
	notes      []Note
	noteKeys   map[string]bool
	juanLabels map[int]string
}

type gFrame struct {
	ref   string
	start int
}

var reDirVol = regexp.MustCompile(`^([A-Z]{1,2})(\d{2,3})n`)

// ParseFile parses one TEI P5 XML file in streaming fashion.
func ParseFile(path string, meta *catalog.Metadata) (*Document, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	base := strings.TrimSuffix(filepath.Base(path), ".xml")
	p := &parser{
		meta:       meta,
		dec:        xml.NewDecoder(f),
		path:       path,
		curJuan:    1,
		juanAggs:   map[int]*juanAgg{},
		witnesses:  map[string]string{},
		idnoVals:   map[string]string{},
		noteKeys:   map[string]bool{},
		juanLabels: map[int]string{},
	}
	p.dec.Strict = false

	doc := &Document{FileID: base}
	err = p.run(doc)
	if err != nil {
		return nil, err
	}
	canon := p.idnoVals["canon"]
	vol := 0
	if m := reDirVol.FindStringSubmatch(base); m != nil {
		if canon == "" {
			canon = m[1]
		}
		vol, _ = strconv.Atoi(m[2])
	}
	if vs := strings.TrimSpace(p.idnoVals["vol"]); vs != "" {
		if v, e := strconv.Atoi(vs); e == nil {
			vol = v
		}
	}
	noText := strings.TrimSpace(p.idnoVals["no"])
	doc.Canon = canon
	doc.Vol = vol
	doc.VolCode = canon + fmt.Sprintf("%02d", vol)
	if m := reDirVol.FindStringSubmatch(base); m != nil {
		doc.VolCode = m[1] + m[2]
	}
	doc.NoText = noText
	doc.WorkID = catalog.CanonicalWorkID(canon, noText)
	doc.Title = p.titleM
	doc.CanonZh = p.titleS
	cleanTitle := regexp.MustCompile(`\(第\d+卷-第\d+卷\)$`).ReplaceAllString(p.titleM, "")
	doc.WorkTitle = cleanTitle
	if aw, ok := meta.Authority[doc.WorkID]; ok {
		if aw.Title != "" {
			doc.WorkTitle = aw.Title
		}
	}
	if doc.Title == "" {
		doc.Title = doc.WorkTitle
	}

	doc.Passages = p.finalizePassages()
	doc.Juans = p.finalizeJuans(doc.Passages)
	doc.Outlines = p.outlines
	doc.Notes = p.notes
	return doc, nil
}

func (p *parser) run(doc *Document) error {
	for {
		tok, err := p.dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			p.onStart(t, doc)
		case xml.EndElement:
			p.onEnd(t, doc)
		case xml.CharData:
			p.onText(string(t), doc)
		}
	}
	p.flushBlock()
	return nil
}

func attr(el xml.StartElement, local string) string {
	for _, a := range el.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func (p *parser) top() string {
	if len(p.stack) == 0 {
		return ""
	}
	return p.stack[len(p.stack)-1]
}

func (p *parser) parent(n int) string {
	idx := len(p.stack) - 1 - n
	if idx < 0 || idx >= len(p.stack) {
		return ""
	}
	return p.stack[idx]
}

func (p *parser) push(name string) {
	p.stack = append(p.stack, name)
}

func (p *parser) pop() {
	if len(p.stack) > 0 {
		p.stack = p.stack[:len(p.stack)-1]
	}
}

func (p *parser) in(name string) bool {
	for i := len(p.stack) - 1; i >= 0; i-- {
		if p.stack[i] == name {
			return true
		}
	}
	return false
}

func (p *parser) onStart(el xml.StartElement, doc *Document) {
	name := el.Name.Local
	sp := el.Name.Space

	if name == "back" && !p.inBody {
		p.inBack = true
		p.push(name)
		return
	}

	if name == "body" {
		p.inBody = true
		p.curJuan = 1
	}

	// ---------- Header ----------
	if !p.inBody && !p.inBack {
		switch name {
		case "title":
			p.inTitle = true
			p.titleLevel = attr(el, "level")
			p.titleLang = attr(el, "lang")
		case "author":
			p.inAuthor = true
			p.authorBuf.Reset()
		case "bibl":
			if p.top() == "sourceDesc" || p.in("sourceDesc") {
				p.inBibl = true
				p.biblBuf.Reset()
			}
		case "extent":
			p.inExtent = true
			p.extentBuf.Reset()
		case "idno":
			t := attr(el, "type")
			p.idnoStack = append(p.idnoStack, t)
		case "date":
			if p.in("publicationStmt") {
				p.inPubDate = true
				p.dateBuf.Reset()
			}
		case "witness":
			p.inWitness = true
			p.witID = attr(el, "id")
			p.witBuf.Reset()
		}
		p.push(name)
		return
	}

	// ---------- Back matter ----------
	if p.inBack {
		p.onBackStart(el, name)
		p.push(name)
		return
	}

	// ---------- Body ----------
	// Skip <rdg> variant readings and <sic> incorrect forms when inline apparatus/choice exists.
	if name == "rdg" || (name == "sic" && p.in("choice")) {
		if name == "rdg" {
			p.rdgDepth++
		} else {
			p.sicDepth++
		}
		p.push(name)
		return
	}
	if p.rdgDepth > 0 || p.sicDepth > 0 {
		p.push(name)
		return
	}

	// Skip cb:docNumber ("No. 251 [Nos. ...]") metadata label entirely — never emit as text passage.
	if name == "docNumber" {
		p.docNumDepth = 1
		p.push(name)
		return
	}
	if p.docNumDepth > 0 {
		p.docNumDepth++
		p.push(name)
		return
	}

	// cb:mulu: capture for heading level hint, never emit duplicate TOC text into body.
	if name == "mulu" && sp != "" {
		p.muluDepth = 1
		p.muluBuf.Reset()
		lv, _ := strconv.Atoi(attr(el, "level"))
		p.muluLevel = lv
		if lv == 0 {
			p.muluLevel = p.divDepth
		}
		p.push(name)
		return
	}
	if p.muluDepth > 0 {
		p.muluDepth++
		p.push(name)
		return
	}

	// cb:juan markers
	if name == "juan" && sp != "" {
		fun := attr(el, "fun")
		if fun == "open" || (fun == "" && attr(el, "n") != "") {
			p.flushBlock()
			n := parseJuanNum(attr(el, "n"))
			if n > 0 {
				p.curJuan = n
			}
			p.juanFun = "open"
		} else {
			p.juanFun = "close"
		}
		p.juanNumStr = attr(el, "n")
		p.juanDepth = 1
		p.jheadDepth = 0
		p.jheadBuf.Reset()
		p.push(name)
		return
	}
	if p.juanDepth > 0 {
		p.juanDepth++
		if name == "jhead" && sp != "" {
			p.jheadDepth = 1
			p.jheadBuf.Reset()
		} else if p.jheadDepth > 0 {
			p.jheadDepth++
		}
		p.push(name)
		return
	}

	switch name {
	case "milestone":
		if attr(el, "unit") == "juan" {
			if n := parseJuanNum(attr(el, "n")); n > 0 {
				p.curJuan = n
			}
		}
	case "pb":
		p.flushIfLarge(2600)
		p.bPage = attr(el, "n")
	case "lb":
		if ln := attr(el, "n"); ln != "" {
			if p.curRunes >= 1800 {
				p.flushBlock()
			}
			p.lastLine = ln
			if p.curRunes == 0 {
				p.bLine = ln
			}
		}
	case "anchor":
		p.handleAnchor(el)
	case "space":
		q, _ := strconv.Atoi(attr(el, "quantity"))
		if q > 0 {
			if q > 4 {
				q = 4
			}
			p.appendText(strings.Repeat("　", q))
		}
	case "caesura":
		if p.in("l") {
			p.appendText("　")
		}
	case "g":
		p.gStack = append(p.gStack, gFrame{ref: attr(el, "ref"), start: p.curRunes})
	case "note":
		p.bodyNoteDepth++
		p.bodyNoteStart = append(p.bodyNoteStart, p.curRunes)
		p.bodyNotePlace = append(p.bodyNotePlace, attr(el, "place"))
	case "p":
		p.flushBlock()
		p.bKind = "p"
		p.bLevel = 0
		p.bJuan = p.curJuan
		if p.bLine == "" || p.curRunes == 0 {
			p.bLine = p.lastLine
		}
	case "head":
		p.flushBlock()
		lv, _ := strconv.Atoi(attr(el, "level"))
		if lv <= 0 {
			lv = p.pendingMuluLevel
		}
		if lv <= 0 {
			lv = p.divDepth
		}
		if lv <= 0 {
			lv = 1
		}
		if lv > 6 {
			lv = 6
		}
		p.pendingMuluLevel = 0
		p.bKind = "head"
		p.bLevel = lv
		p.bJuan = p.curJuan
		p.bSection = p.sectionString()
	case "byline":
		p.flushBlock()
		p.bKind = "byline"
		p.bJuan = p.curJuan
	case "lg":
		p.flushBlock()
		p.bKind = "verse"
		p.bLevel = 0
		p.bJuan = p.curJuan
	case "l":
		if !p.in("lg") {
			p.flushBlock()
			p.bKind = "verse"
			p.bJuan = p.curJuan
		}
	case "item":
		p.flushBlock()
		p.bKind = "item"
		p.bJuan = p.curJuan
	case "row":
		p.flushBlock()
		p.bKind = "table"
		p.bJuan = p.curJuan
	case "cell":
		if p.bKind == "table" && p.curRunes > 0 && !strings.HasSuffix(p.buf.String(), "｜　") {
			p.appendText("　｜　")
		}
	case "trailer":
		p.flushBlock()
		p.bKind = "p"
		p.bJuan = p.curJuan
	case "div":
		p.flushBlock()
		p.divDepth++
	}

	p.push(name)
}

func (p *parser) onEnd(el xml.EndElement, doc *Document) {
	name := el.Name.Local
	sp := el.Name.Space

	// Pop stack at the end after logic.
	defer func() {
		if len(p.stack) > 0 {
			// Guard against mismatched tags under Strict=false.
			for i := len(p.stack) - 1; i >= 0; i-- {
				if p.stack[i] == name {
					p.stack = p.stack[:i]
					return
				}
			}
		}
	}()

	if name == "body" {
		p.flushBlock()
		p.inBody = false
		p.bodyDone = true
		return
	}

	// Header endings
	if !p.inBody && !p.inBack && !p.bodyDone {
		switch name {
		case "title":
			val := cleanInline(p.titleBufOrCurrent())
			if p.titleLevel == "m" && (p.titleLang == "zh-Hant" || p.titleLang == "" || p.titleM == "") {
				if p.titleLang == "zh-Hant" || p.titleM == "" {
					p.titleM = val
				}
			} else if p.titleLevel == "s" && p.titleLang == "zh-Hant" {
				p.titleS = val
			}
			p.inTitle = false
			p.titleCur.Reset()
		case "author":
			doc.Byline = strings.Join(strings.Fields(p.authorBuf.String()), " ")
			p.inAuthor = false
		case "bibl":
			if p.biblBuf.Len() > 0 {
				doc.SourceBibl = strings.TrimSpace(p.biblBuf.String())
			}
			p.inBibl = false
		case "extent":
			doc.Extent = strings.TrimSpace(p.extentBuf.String())
			p.inExtent = false
		case "idno":
			if len(p.idnoStack) > 0 {
				// Value captured in onText via idnoVals
				p.idnoStack = p.idnoStack[:len(p.idnoStack)-1]
			}
		case "date":
			if p.inPubDate {
				doc.PubDate = strings.TrimSpace(p.dateBuf.String())
			}
			p.inPubDate = false
		case "witness":
			if p.witID != "" {
				p.witnesses["#"+p.witID] = strings.TrimSpace(p.witBuf.String())
			}
			p.inWitness = false
		}
		return
	}

	// Back endings
	if p.inBack {
		p.onBackEnd(el, name)
		if name == "back" {
			p.inBack = false
		}
		return
	}

	// Body skipping states
	if p.docNumDepth > 0 {
		if name == "docNumber" {
			p.docNumDepth = 0
		} else {
			p.docNumDepth--
		}
		return
	}
	if name == "rdg" && p.rdgDepth > 0 {
		p.rdgDepth--
		return
	}
	if name == "sic" && p.sicDepth > 0 {
		p.sicDepth--
		return
	}
	if p.rdgDepth > 0 || p.sicDepth > 0 {
		return
	}

	if p.muluDepth > 0 {
		if name == "mulu" && sp != "" {
			p.muluDepth = 0
			p.pendingMuluLevel = p.muluLevel
		} else {
			p.muluDepth--
		}
		return
	}

	if p.juanDepth > 0 {
		if p.jheadDepth > 0 {
			if name == "jhead" && sp != "" {
				p.jheadDepth = 0
			} else {
				p.jheadDepth--
			}
		}
		if name == "juan" && sp != "" {
			p.juanDepth = 0
			if p.juanFun == "open" {
				lbl := cleanInline(p.jheadBuf.String())
				if lbl == "" {
					lbl = "卷第" + cnNum(p.curJuan)
				}
				p.juanLabels[p.curJuan] = lbl
				p.emitSpecial("juan", lbl, p.curJuan, 0, p.curPageSafe())
			}
			p.juanFun = ""
			return
		}
		p.juanDepth--
		return
	}

	switch name {
	case "g":
		if len(p.gStack) > 0 {
			gf := p.gStack[len(p.gStack)-1]
			p.gStack = p.gStack[:len(p.gStack)-1]
			if p.curRunes == gf.start {
				if ch := p.meta.GaijiChar(gf.ref); ch != "" {
					p.appendText(ch)
				}
			}
		}
	case "note":
		if p.bodyNoteDepth > 0 {
			idx := len(p.bodyNoteStart) - 1
			s := p.bodyNoteStart[idx]
			p.bodyNoteStart = p.bodyNoteStart[:idx]
			p.bodyNotePlace = p.bodyNotePlace[:idx]
			p.bodyNoteDepth--
			e := p.curRunes
			if e > s {
				p.spans = append(p.spans, spanMark{s: s, e: e, kind: "i"})
			}
		}
	case "p", "head", "byline", "lg", "item", "row", "trailer":
		p.flushBlock()
		if name == "lg" {
			p.bKind = ""
		}
	case "l":
		if !p.in("lg") {
			p.flushBlock()
		} else {
			// Separate verse lines inside a lg stanza with newline.
			if p.curRunes > 0 {
				p.appendText("\n")
			}
		}
	case "div":
		p.flushBlock()
		if p.divDepth > 0 {
			p.divDepth--
		}
	}
}

// curTitle is a small buffer for current title capture.
func (p *parser) titleBufOrCurrent() string { return p.titleCur.String() }

func (p *parser) onText(s string, doc *Document) {
	if s == "" {
		return
	}

	// Header capture
	if !p.inBody && !p.inBack && !p.bodyDone {
		if p.inTitle {
			p.titleCur.WriteString(s)
			return
		}
		if p.inAuthor {
			p.authorBuf.WriteString(s)
			return
		}
		if p.inBibl {
			p.biblBuf.WriteString(s)
			return
		}
		if p.inExtent {
			p.extentBuf.WriteString(s)
			return
		}
		if p.inPubDate {
			p.dateBuf.WriteString(s)
			return
		}
		if p.inWitness {
			p.witBuf.WriteString(s)
			return
		}
		if len(p.idnoStack) > 0 && p.top() == "idno" {
			t := p.idnoStack[len(p.idnoStack)-1]
			if t != "" && t != "CBETA" {
				p.idnoVals[t] = strings.TrimSpace(s)
			}
		}
		return
	}

	if p.inBack {
		p.onBackText(s)
		return
	}
	if !p.inBody {
		return
	}

	if p.rdgDepth > 0 || p.sicDepth > 0 {
		return
	}
	if p.muluDepth > 0 {
		if strings.TrimSpace(s) != "" {
			p.muluBuf.WriteString(s)
		}
		return
	}
	if p.juanDepth > 0 {
		if p.jheadDepth > 0 {
			p.jheadBuf.WriteString(s)
		}
		return
	}

	// Skip pure XML indentation whitespace.
	if strings.Trim(s, " \t\r\n　") == "" {
		return
	}
	clean := strings.ReplaceAll(s, "\r", "")
	clean = strings.ReplaceAll(clean, "\n", "")
	clean = strings.ReplaceAll(clean, "\t", "")
	p.appendText(p.metaClean(clean))
}

func (p *parser) metaClean(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	return reEntity.ReplaceAllStringFunc(s, func(ent string) string {
		key := strings.TrimSuffix(strings.TrimPrefix(ent, "&"), ";")
		if v := p.meta.Gaiji[key]; v != "" {
			return v
		}
		return ent
	})
}

var reEntity = regexp.MustCompile(`&([A-Za-z0-9]+);`)

func (p *parser) appendText(s string) {
	if s == "" {
		return
	}
	if p.curRunes == 0 {
		p.bPage = p.curPageSafe()
		p.bLine = p.lastLine
		p.bJuan = p.curJuan
		if p.bKind == "" {
			p.bKind = "p"
		}
		p.bSection = p.sectionString()
	}
	p.buf.WriteString(s)
	p.curRunes += utf8.RuneCountInString(s)
}

func (p *parser) curPageSafe() string { return p.bPage }

func (p *parser) handleAnchor(el xml.StartElement) {
	if p.rdgDepth > 0 || p.sicDepth > 0 || p.muluDepth > 0 || p.juanDepth > 0 {
		return
	}
	id := attr(el, "id")
	n := attr(el, "n")
	code := ""
	if strings.HasPrefix(id, "nkr_note_") {
		rest := strings.TrimPrefix(id, "nkr_note_")
		parts := strings.SplitN(rest, "_", 2)
		kind := parts[0]
		if n == "" && len(parts) == 2 {
			n = parts[1]
		}
		switch kind {
		case "orig":
			code = "o" + n
		case "mod":
			code = "m" + n
		case "add":
			code = "a" + n
		default:
			code = kind + n
		}
	} else if strings.HasPrefix(id, "beg") && !strings.HasPrefix(id, "begin") {
		suffix := strings.TrimPrefix(id, "beg")
		if suffix != "" {
			code = "p" + suffix
		}
	}
	if code != "" {
		p.marks = append(p.marks, posCode{pos: p.curRunes, code: code})
	}
}

func (p *parser) flushIfLarge(limit int) {
	if p.curRunes >= limit {
		p.flushBlock()
	}
}

func (p *parser) sectionString() string {
	if len(p.headings) == 0 {
		return ""
	}
	parts := make([]string, len(p.headings))
	for i, h := range p.headings {
		parts[i] = h.title
	}
	s := strings.Join(parts, " › ")
	r := []rune(s)
	if len(r) > 120 {
		r = r[:120]
	}
	return string(r)
}

func (p *parser) updateHeadings(title string, level int) {
	r := []rune(title)
	if len(r) > 80 {
		title = string(r[:80])
	}
	for len(p.headings) > 0 && p.headings[len(p.headings)-1].level >= level {
		p.headings = p.headings[:len(p.headings)-1]
	}
	p.headings = append(p.headings, headingEnt{level: level, title: title})
}

func (p *parser) emitSpecial(kind, text string, juan int, level int, page string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	rp := rawPassage{
		juanNo:  juan,
		page:    page,
		line:    p.lastLine,
		endLine: p.lastLine,
		kind:    kind,
		level:   level,
		text:    text,
		charLen: utf8.RuneCountInString(text),
	}
	p.raws = append(p.raws, rp)
}

func (p *parser) flushBlock() {
	text := strings.Trim(p.buf.String(), "\n")
	text = strings.TrimRight(text, " \t")
	if text == "" {
		p.buf.Reset()
		p.curRunes = 0
		p.marks = nil
		p.spans = nil
		p.bKind = ""
		return
	}
	// Recompute exact length after trimming leading/trailing whitespace safely.
	trimmedLeft := strings.TrimLeft(text, "\n ")
	leadRunes := utf8.RuneCountInString(text) - utf8.RuneCountInString(trimmedLeft)
	text = trimmedLeft
	if text == "" {
		p.buf.Reset()
		p.curRunes = 0
		p.marks = nil
		p.spans = nil
		p.bKind = ""
		return
	}
	curLen := utf8.RuneCountInString(text)

	kind := p.bKind
	if kind == "" {
		kind = "p"
	}
	lvl := p.bLevel
	juan := p.bJuan
	if juan == 0 {
		juan = p.curJuan
	}

	rp := rawPassage{
		juanNo:  juan,
		page:    p.bPage,
		line:    firstNonEmpty(p.bLine, p.lastLine),
		endLine: p.lastLine,
		kind:    kind,
		level:   lvl,
		section: firstNonEmpty(p.bSection, p.sectionString()),
		text:    text,
		charLen: curLen,
	}

	for _, m := range p.marks {
		pos := m.pos - leadRunes
		if pos < 0 {
			pos = 0
		}
		if pos > curLen {
			pos = curLen
		}
		rp.marks = append(rp.marks, posCode{pos: pos, code: m.code})
	}
	for _, s := range p.spans {
		a, b := s.s-leadRunes, s.e-leadRunes
		if a < 0 {
			a = 0
		}
		if b > curLen {
			b = curLen
		}
		if b > a {
			rp.spans = append(rp.spans, spanMark{s: a, e: b, kind: s.kind})
		}
	}

	seq := len(p.raws)
	p.raws = append(p.raws, rp)
	if kind == "head" {
		title := cleanInline(text)
		p.updateHeadings(title, lvl)
		p.outlines = append(p.outlines, Outline{
			JuanNo:     juan,
			PassageSeq: seq,
			Level:      lvl,
			Title:      title,
		})
	}

	p.buf.Reset()
	p.curRunes = 0
	p.marks = nil
	p.spans = nil
	p.bKind = ""
	p.bLevel = 0
	p.bLine = ""
}

func (p *parser) onBackStart(el xml.StartElement, name string) {
	if p.noteDepth > 0 {
		p.noteDepth++
		return
	}
	if p.appDepth > 0 {
		p.appDepth++
		if name == "lem" {
			p.inAppLem = true
		} else if name == "rdg" {
			p.inAppRdg = true
			p.appRdgWit = attr(el, "wit")
			p.appRdg.Reset()
		}
		return
	}
	switch name {
	case "note":
		p.noteDepth = 1
		p.noteAttr = map[string]string{
			"n":      attr(el, "n"),
			"type":   attr(el, "type"),
			"target": attr(el, "target"),
		}
		p.noteBuf.Reset()
	case "app":
		p.appDepth = 1
		p.appFrom = strings.TrimPrefix(attr(el, "from"), "#")
		p.appLem.Reset()
		p.appRdgs = nil
		p.inAppLem = false
		p.inAppRdg = false
	}
}

func (p *parser) onBackEnd(el xml.EndElement, name string) {
	if p.noteDepth > 0 {
		if p.noteDepth > 1 {
			p.noteDepth--
			return
		}
		if name == "note" {
			p.noteDepth = 0
			n := p.noteAttr["n"]
			t := p.noteAttr["type"]
			txt := cleanInline(p.noteBuf.String())
			if txt == "" {
				return
			}
			key := noteKeyForType(t, n)
			p.notes = append(p.notes, Note{
				N:      n,
				Type:   t,
				Key:    key,
				Target: p.noteAttr["target"],
				Text:   txt,
			})
			p.noteKeys[key] = true
		}
		return
	}
	if p.appDepth > 0 {
		if name == "lem" {
			p.inAppLem = false
		} else if name == "rdg" && p.inAppRdg {
			v := cleanInline(p.appRdg.String())
			if v != "" || p.appRdgWit != "" {
				wits := p.witLabels(p.appRdgWit)
				if v == "" {
					v = "〔缺〕"
				}
				p.appRdgs = append(p.appRdgs, wits+v)
			}
			p.inAppRdg = false
		}
		p.appDepth--
		if p.appDepth == 0 {
			lem := cleanInline(p.appLem.String())
			parts := []string{}
			if lem != "" {
				parts = append(parts, "底本「"+lem+"」")
			}
			if len(p.appRdgs) > 0 {
				parts = append(parts, "異文："+strings.Join(p.appRdgs, "；"))
			}
			txt := strings.Join(parts, "｜")
			if txt != "" {
				n := strings.TrimPrefix(p.appFrom, "beg")
				key := "p" + n
				// Avoid exact duplicate app keys only within reasonable bounds (keep first 3 variants combined otherwise).
				if p.noteKeys[key] {
					// Append to existing note text not trivial in slice scan; create suffixed code and no marker, still browsable.
					key = key + "~" + strconv.Itoa(len(p.notes)%100000)
				}
				p.notes = append(p.notes, Note{
					N:    n,
					Type: "app",
					Key:  key,
					Text: txt,
				})
				p.noteKeys[key] = true
			}
		}
		return
	}
}

func (p *parser) onBackText(s string) {
	if p.noteDepth > 0 {
		p.noteBuf.WriteString(s)
		return
	}
	if p.appDepth > 0 {
		if p.inAppLem {
			p.appLem.WriteString(s)
		} else if p.inAppRdg {
			p.appRdg.WriteString(s)
		}
	}
}

func (p *parser) witLabels(w string) string {
	if w == "" {
		return ""
	}
	fields := strings.Fields(w)
	var out []string
	for _, f := range fields {
		if lbl, ok := p.witnesses[f]; ok {
			out = append(out, lbl)
		} else {
			out = append(out, f)
		}
	}
	return strings.Join(out, "") + "："
}

func noteKeyForType(t, n string) string {
	switch t {
	case "orig":
		return "o" + n
	case "mod":
		return "m" + n
	case "add":
		return "a" + n
	default:
		if t == "" {
			return "n" + n
		}
		return string([]rune(t)[0]) + n
	}
}

type markerGroup struct {
	pos   int
	codes []string
}

func (p *parser) finalizePassages() []Passage {
	out := make([]Passage, 0, len(p.raws))
	for _, r := range p.raws {
		markersJSON := ""
		if len(r.marks) > 0 {
			// Group codes by position, dedupe, and keep only keys that exist in notes.
			groups := map[int][]string{}
			positions := []int{}
			seen := map[string]bool{}
			for _, m := range r.marks {
				if !p.noteKeys[m.code] || seen[m.code] {
					continue
				}
				seen[m.code] = true
				if _, exists := groups[m.pos]; !exists {
					positions = append(positions, m.pos)
				}
				groups[m.pos] = append(groups[m.pos], m.code)
			}
			if len(positions) > 0 {
				sort.Ints(positions)
				arr := make([][2]interface{}, 0, len(positions))
				for _, pos := range positions {
					arr = append(arr, [2]interface{}{pos, strings.Join(groups[pos], ",")})
				}
				if b, err := json.Marshal(arr); err == nil {
					markersJSON = string(b)
				}
			}
		}
		spansJSON := ""
		if len(r.spans) > 0 {
			// Merge overlapping/adjacent inline spans to reduce JSON size.
			sort.Slice(r.spans, func(i, j int) bool { return r.spans[i].s < r.spans[j].s })
			merged := make([][2]int, 0, len(r.spans))
			for _, s := range r.spans {
				if len(merged) > 0 && s.s <= merged[len(merged)-1][1] {
					if s.e > merged[len(merged)-1][1] {
						merged[len(merged)-1][1] = s.e
					}
				} else {
					merged = append(merged, [2]int{s.s, s.e})
				}
			}
			if b, err := json.Marshal(merged); err == nil {
				spansJSON = string(b)
			}
		}
		out = append(out, Passage{
			JuanNo:  r.juanNo,
			Page:    r.page,
			Line:    r.line,
			EndLine: r.endLine,
			Kind:    r.kind,
			Level:   r.level,
			Section: r.section,
			Text:    r.text,
			Markers: markersJSON,
			Spans:   spansJSON,
		})
	}
	return out
}

func (p *parser) finalizeJuans(passages []Passage) []JuanStat {
	aggs := map[int]*juanAgg{}
	order := []int{}
	for i, ps := range passages {
		a := aggs[ps.JuanNo]
		if a == nil {
			a = &juanAgg{juanNo: ps.JuanNo, startSeq: i}
			aggs[ps.JuanNo] = a
			order = append(order, ps.JuanNo)
		}
		a.endSeq = i + 1
		a.passageCnt++
		a.charCount += int64(utf8.RuneCountInString(ps.Text))
	}
	out := make([]JuanStat, 0, len(order))
	for _, n := range order {
		a := aggs[n]
		lbl := p.juanLabels[n]
		if lbl == "" {
			lbl = "卷第" + cnNum(n)
		}
		out = append(out, JuanStat{
			JuanNo:     n,
			Label:      lbl,
			StartSeq:   a.startSeq,
			EndSeq:     a.endSeq,
			PassageCnt: a.passageCnt,
			CharCount:  a.charCount,
		})
	}
	return out
}

func cleanInline(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return strings.TrimSpace(s)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func parseJuanNum(s string) int {
	s = strings.TrimSpace(s)
	n, err := strconv.Atoi(s)
	if err != nil {
		// Some juan numbers may have Chinese or suffixes; extract leading digits.
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 {
			return 0
		}
		n, _ = strconv.Atoi(s[:i])
	}
	return n
}

var cnDigits = []rune("零一二三四五六七八九")

func cnNum(n int) string {
	if n <= 0 {
		return strconv.Itoa(n)
	}
	if n < 10 {
		return string(cnDigits[n])
	}
	if n < 20 {
		if n%10 == 0 {
			return "十"
		}
		return "十" + string(cnDigits[n%10])
	}
	if n < 100 {
		s := string(cnDigits[n/10]) + "十"
		if n%10 != 0 {
			s += string(cnDigits[n%10])
		}
		return s
	}
	if n < 1000 {
		s := string(cnDigits[n/100]) + "百"
		r := n % 100
		if r == 0 {
			return s
		}
		if r < 10 {
			return s + "零" + string(cnDigits[r])
		}
		return s + cnNum(r)
	}
	return strconv.Itoa(n)
}
