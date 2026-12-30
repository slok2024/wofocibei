package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"cbeta-zen/internal/catalog"
	_ "modernc.org/sqlite"
)

// DB wraps a read-only SQLite connection pool and query settings.
type DB struct {
	SQL     *sql.DB
	Path    string
	OpenArg int
}

// OpenReader opens a CBETA-Zen database in strictly read-only mode.
func OpenReader(ctx context.Context, path string, maxOpen int, cacheKB int) (*DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("数据库文件不存在：%w", err)
	}
	if st.IsDir() {
		return nil, errors.New("所选路径是目录，请选择 .db / .sqlite 文件")
	}
	fp := filepath.ToSlash(abs)
	if !strings.HasPrefix(fp, "/") {
		fp = "/" + fp
	}
	u := &url.URL{Scheme: "file", Path: fp}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(15000)")
	q.Add("_pragma", "temp_store(1)")
	if cacheKB <= 0 {
		if strconv.IntSize == 32 {
			cacheKB = 32768 // 32MB per connection on 32-bit processes
		} else {
			cacheKB = 65536
		}
	}
	q.Add("_pragma", fmt.Sprintf("cache_size(-%d)", cacheKB))
	// 1 GiB mmap on 64-bit; disable mmap on 32-bit to avoid exhausting the 2GB user address space across pooled conns.
	if strconv.IntSize == 32 {
		q.Add("_pragma", "mmap_size(0)")
	} else {
		q.Add("_pragma", "mmap_size(1073741824)")
	}
	u.RawQuery = q.Encode()

	if maxOpen <= 0 {
		maxOpen = 8
	}
	sdb, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	sdb.SetMaxOpenConns(maxOpen)
	sdb.SetMaxIdleConns(maxOpen)

	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := sdb.PingContext(cctx); err != nil {
		sdb.Close()
		return nil, err
	}
	// Verify required schema exists.
	var hasPassages int
	err = sdb.QueryRowContext(cctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='passages'`).Scan(&hasPassages)
	if err != nil || hasPassages == 0 {
		sdb.Close()
		return nil, errors.New("所选文件不是有效的 CBETA-Zen 佛经数据库（缺少 passages 表）")
	}
	return &DB{SQL: sdb, Path: abs, OpenArg: maxOpen}, nil
}

func (d *DB) Close() { d.SQL.Close() }

// SetConcurrency adjusts pool and idle limits dynamically.
func (d *DB) SetConcurrency(maxOpen int) {
	if maxOpen < 1 {
		maxOpen = 1
	}
	if maxOpen > 128 {
		maxOpen = 128
	}
	d.SQL.SetMaxOpenConns(maxOpen)
	d.SQL.SetMaxIdleConns(maxOpen)
}

func (d *DB) schemaMeta(ctx context.Context) map[string]string {
	out := map[string]string{}
	rows, err := d.SQL.QueryContext(ctx, `SELECT key,value FROM meta_info`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) == nil {
			out[k] = v
		}
	}
	return out
}

// Overview returns global statistics for the dashboard.
func (d *DB) Overview(ctx context.Context) (map[string]any, error) {
	out := map[string]any{}
	meta := d.schemaMeta(ctx)
	out["meta"] = meta
	var fsize int64
	if st, err := os.Stat(d.Path); err == nil {
		fsize = st.Size()
	}
	out["db_path"] = d.Path
	out["db_size"] = fsize
	var sqliteVer string
	d.SQL.QueryRowContext(ctx, `SELECT sqlite_version()`).Scan(&sqliteVer)
	out["sqlite_version"] = sqliteVer

	// Fast exact totals from small summary tables.
	var worksCnt, docsCnt, juansCnt int64
	d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM works`).Scan(&worksCnt)
	d.SQL.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(juan_count),0) FROM documents`).Scan(&docsCnt, &juansCnt)
	var canonCnt int64
	d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM canons WHERE doc_count>0`).Scan(&canonCnt)
	passCnt := parseInt64(meta["passage_count"])
	if passCnt == 0 {
		d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM passages`).Scan(&passCnt)
	}
	out["totals"] = map[string]any{
		"canons":    canonCnt,
		"works":     worksCnt,
		"documents": docsCnt,
		"juans":     juansCnt,
		"passages":  passCnt,
		"chars":     parseInt64(meta["char_count"]),
	}

	type rowMap map[string]any
	scanRows := func(query string, args ...any) ([]rowMap, error) {
		rows, err := d.SQL.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		cols, _ := rows.Columns()
		res := []rowMap{}
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				return nil, err
			}
			m := rowMap{}
			for i, c := range cols {
				if b, ok := vals[i].([]byte); ok {
					m[c] = string(b)
				} else {
					m[c] = vals[i]
				}
			}
			res = append(res, m)
		}
		return res, rows.Err()
	}

	out["canon_stats"], _ = scanRows(`SELECT code,name_zh,short_zh,abbr,doc_count,work_count,char_count FROM canons WHERE doc_count>0 ORDER BY doc_count DESC`)
	out["category_stats"], _ = scanRows(`SELECT name,doc_count,char_count FROM categories ORDER BY doc_count DESC LIMIT 30`)
	out["dynasty_stats"], _ = scanRows(`SELECT dynasty, COUNT(*) AS work_count FROM works WHERE dynasty<>'' GROUP BY dynasty ORDER BY work_count DESC LIMIT 24`)
	out["timeline_stats"], _ = scanRows(`SELECT (time_from/100)*100 AS century, COUNT(*) AS work_count FROM works WHERE time_from>0 GROUP BY century ORDER BY century`)
	out["top_authors"], _ = scanRows(`SELECT p.name, COUNT(*) AS work_count FROM work_persons wp JOIN persons p ON p.id=wp.person_id GROUP BY wp.person_id ORDER BY work_count DESC LIMIT 20`)
	out["recent_works"], _ = scanRows(`SELECT work_id,title,byline,dynasty,category,juans FROM works WHERE category<>'' ORDER BY work_id LIMIT 18`)
	return out, nil
}

func parseInt64(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// Canons returns canon list ordered by volume/code.
func (d *DB) Canons(ctx context.Context, lang string) ([]map[string]any, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT code,name_zh,short_zh,name_en,abbr,volumes_decl,doc_count,work_count,char_count FROM canons ORDER BY doc_count DESC, code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var code, zh, sh, en, ab string
		var vd, dc, wc, cc int64
		if err := rows.Scan(&code, &zh, &sh, &en, &ab, &vd, &dc, &wc, &cc); err != nil {
			return nil, err
		}
		if lang == "s" {
			zh, sh = catalog.ToSimplified(zh), catalog.ToSimplified(sh)
		}
		out = append(out, map[string]any{
			"code": code, "name_zh": zh, "short_zh": sh, "name_en": en, "abbr": ab,
			"volumes_decl": vd, "doc_count": dc, "work_count": wc, "char_count": cc,
		})
	}
	return out, rows.Err()
}

// Volumes lists volumes inside a canon.
func (d *DB) Volumes(ctx context.Context, canon, lang string) ([]map[string]any, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT vol, vol_code, COUNT(*) AS doc_count, COALESCE(SUM(juan_count),0) AS juan_count FROM documents WHERE canon=? GROUP BY vol, vol_code ORDER BY vol`, canon)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var vol, dc, jc int64
		var vc string
		if err := rows.Scan(&vol, &vc, &dc, &jc); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"vol": vol, "vol_code": vc, "doc_count": dc, "juan_count": jc})
	}
	return out, rows.Err()
}

// Categories lists Authority categories.
func (d *DB) Categories(ctx context.Context, lang string) ([]map[string]any, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT name, doc_count, char_count FROM categories ORDER BY doc_count DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var n string
		var dc, cc int64
		if err := rows.Scan(&n, &dc, &cc); err != nil {
			return nil, err
		}
		if lang == "s" {
			n = catalog.ToSimplified(n)
		}
		out = append(out, map[string]any{"name": n, "doc_count": dc, "char_count": cc})
	}
	return out, rows.Err()
}

// BuleiChildren lists immediate child nodes of the official category tree.
func (d *DB) BuleiChildren(ctx context.Context, parentID int64, lang string) ([]map[string]any, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT id,parent_id,depth,label,COALESCE(work_id,''),doc_count FROM bulei_nodes WHERE parent_id=? ORDER BY ord`, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, pid, depth, dc int64
		var label, wid string
		if err := rows.Scan(&id, &pid, &depth, &label, &wid, &dc); err != nil {
			return nil, err
		}
		if depth == 0 {
			if f := strings.Fields(label); len(f) >= 2 {
				label = f[0] + " " + f[1]
			}
		}
		if lang == "s" {
			label = catalog.ToSimplified(label)
		}
		out = append(out, map[string]any{"id": id, "parent_id": pid, "depth": depth, "label": label, "work_id": wid, "doc_count": dc, "leaf": wid != "" && depth >= 2})
	}
	return out, rows.Err()
}

// BuleiDocs returns documents linked under a bulei node (including children).
func (d *DB) BuleiDocs(ctx context.Context, nodeID int64, page, pageSize int, lang string) (map[string]any, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	var total int64
	d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM bulei_docs WHERE node_id=?`, nodeID).Scan(&total)
	rows, err := d.SQL.QueryContext(ctx, `SELECT d.id,d.file_id,d.work_id,d.title,d.work_title,d.byline,d.dynasty,d.vol_code,d.juan_count,d.char_count,bd.juan_no
		FROM bulei_docs bd CROSS JOIN documents d ON d.id=bd.doc_id WHERE bd.node_id=? ORDER BY d.id LIMIT ? OFFSET ?`, nodeID, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		m, err := scanDocBrief(rows, lang)
		if err != nil {
			return nil, err
		}
		items = append(items, m)
	}
	return map[string]any{"total": total, "page": page, "page_size": pageSize, "items": items}, rows.Err()
}

func scanDocBrief(rows interface{ Scan(...any) error }, lang string) (map[string]any, error) {
	var id, volJ int64
	var fileID, wid, title, wtitle, byline, dynasty, volCode string
	var juanCnt int
	var charCnt int64
	if err := rows.Scan(&id, &fileID, &wid, &title, &wtitle, &byline, &dynasty, &volCode, &juanCnt, &charCnt, &volJ); err != nil {
		return nil, err
	}
	if lang == "s" {
		title, wtitle, byline, dynasty = catalog.ToSimplified(title), catalog.ToSimplified(wtitle), catalog.ToSimplified(byline), catalog.ToSimplified(dynasty)
	}
	return map[string]any{
		"id": id, "file_id": fileID, "work_id": wid, "title": title, "work_title": wtitle,
		"byline": byline, "dynasty": dynasty, "vol_code": volCode, "juan_count": juanCnt, "char_count": charCnt, "juan_hint": volJ,
	}, nil
}

// DocumentListParams holds filter criteria for document browsing.
type DocumentListParams struct {
	Canon    string
	Vol      string
	Category string
	WorkID   string
	Dynasty  string
	Q        string
	Page     int
	PageSize int
	Lang     string
}

// ListDocuments queries documents with optional filters (metadata FTS supported via Q).
func (d *DB) ListDocuments(ctx context.Context, p DocumentListParams) (map[string]any, error) {
	if p.Page < 1 {
		p.Page = 1
	}
	if p.PageSize < 1 || p.PageSize > 200 {
		p.PageSize = 50
	}
	conds := []string{"1=1"}
	args := []any{}
	if p.Canon != "" {
		parts := strings.Split(p.Canon, ",")
		ph := make([]string, len(parts))
		for i, c := range parts {
			ph[i] = "?"
			args = append(args, strings.TrimSpace(c))
		}
		conds = append(conds, "d.canon IN ("+strings.Join(ph, ",")+")")
	}
	if p.Vol != "" {
		if v, err := strconv.Atoi(p.Vol); err == nil {
			conds = append(conds, "d.vol=?")
			args = append(args, v)
		} else {
			conds = append(conds, "d.vol_code=?")
			args = append(args, strings.ToUpper(p.Vol))
		}
	}
	if p.Category != "" {
		catQ := p.Category
		if p.Lang != "s" || true {
			// DB stores traditional category names; convert simplified UI filter to traditional.
			catQ = catalog.ToTraditional(catQ)
		}
		conds = append(conds, "EXISTS (SELECT 1 FROM doc_categories dc WHERE dc.category=? AND dc.doc_id=d.id)")
		args = append(args, catQ)
	}
	if p.WorkID != "" {
		conds = append(conds, "d.work_id=?")
		args = append(args, strings.ToUpper(p.WorkID))
	}
	if p.Dynasty != "" {
		dyn := p.Dynasty
		if p.Lang == "s" {
			dyn = catalog.ToTraditional(dyn)
		}
		conds = append(conds, "d.dynasty=?")
		args = append(args, dyn)
	}

	var fromSQL string
	if q := strings.TrimSpace(p.Q); q != "" {
		qt := catalog.ToTraditional(q)
		phrase := buildFTSQuery(qt, "and")
		fromSQL = ` FROM doc_fts f CROSS JOIN documents d ON d.id=f.rowid WHERE doc_fts MATCH ? AND ` + strings.Join(conds, " AND ")
		args = append([]any{phrase}, args...)
	} else {
		fromSQL = ` FROM documents d WHERE ` + strings.Join(conds, " AND ")
	}
	var total int64
	if err := d.SQL.QueryRowContext(ctx, `SELECT COUNT(*)`+fromSQL, args...).Scan(&total); err != nil {
		return nil, err
	}
	qSQL := `SELECT d.id,d.file_id,d.work_id,d.title,d.work_title,d.byline,d.dynasty,d.vol_code,d.juan_count,d.char_count,0` + fromSQL + ` ORDER BY d.canon, d.vol, d.id LIMIT ? OFFSET ?`
	args = append(args, p.PageSize, (p.Page-1)*p.PageSize)
	rows, err := d.SQL.QueryContext(ctx, qSQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		m, err := scanDocBrief(rows, p.Lang)
		if err != nil {
			return nil, err
		}
		items = append(items, m)
	}
	return map[string]any{"total": total, "page": p.Page, "page_size": p.PageSize, "items": items}, rows.Err()
}

// JuanInfo is a chapter navigation entry.
type JuanInfo struct {
	ID         int64  `json:"id"`
	DocID      int64  `json:"doc_id"`
	JuanNo     int    `json:"juan_no"`
	Label      string `json:"label"`
	StartID    int64  `json:"start_id"`
	EndID      int64  `json:"end_id"`
	PassageCnt int    `json:"passage_count"`
	CharCount  int64  `json:"char_count"`
}

// DocumentDetail returns a document with its juans, sibling volumes, outlines and work info.
func (d *DB) DocumentDetail(ctx context.Context, idOrFile string, lang string) (map[string]any, error) {
	var cond string
	var arg any
	if n, err := strconv.ParseInt(idOrFile, 10, 64); err == nil {
		cond, arg = "id=?", n
	} else {
		cond, arg = "file_id=?", strings.TrimSuffix(idOrFile, ".xml")
	}
	row := d.SQL.QueryRowContext(ctx, `SELECT id,file_id,work_id,canon,vol,vol_code,no_text,title,work_title,byline,dynasty,time_from,time_to,category,orig_category,type,extent,juans_declared,juan_count,passage_count,note_count,char_count,rel_path,pub_date,source_bibl FROM documents WHERE `+cond, arg)
	var (
		id                                                                                                  int64
		fileID, wid, canon, volCode, noText, title, wtitle, byline, dynasty, category, origCat, typ, extent string
		tf, tt, juansDecl, juansCnt, pCnt, nCnt, charCnt                                                    int64
		relPath, pubDate, srcBibl                                                                           string
		vol                                                                                                 int
	)
	err := row.Scan(&id, &fileID, &wid, &canon, &vol, &volCode, &noText, &title, &wtitle, &byline, &dynasty, &tf, &tt, &category, &origCat, &typ, &extent, &juansDecl, &juansCnt, &pCnt, &nCnt, &charCnt, &relPath, &pubDate, &srcBibl)
	if err != nil {
		// Fallback: treat idOrFile as canonical work_id (e.g. T0220) and open its first volume.
		row2 := d.SQL.QueryRowContext(ctx, `SELECT id,file_id,work_id,canon,vol,vol_code,no_text,title,work_title,byline,dynasty,time_from,time_to,category,orig_category,type,extent,juans_declared,juan_count,passage_count,note_count,char_count,rel_path,pub_date,source_bibl FROM documents WHERE work_id=? ORDER BY vol, id LIMIT 1`, strings.ToUpper(idOrFile))
		err = row2.Scan(&id, &fileID, &wid, &canon, &vol, &volCode, &noText, &title, &wtitle, &byline, &dynasty, &tf, &tt, &category, &origCat, &typ, &extent, &juansDecl, &juansCnt, &pCnt, &nCnt, &charCnt, &relPath, &pubDate, &srcBibl)
		if err != nil {
			return nil, err
		}
	}
	origTitle, origWtitle, origByline := title, wtitle, byline
	if lang == "s" {
		vals := toSList(title, wtitle, byline, dynasty, category, origCat, typ, extent)
		title, wtitle, byline, dynasty, category, origCat, typ, extent = vals[0], vals[1], vals[2], vals[3], vals[4], vals[5], vals[6], vals[7]
	}
	docMap := map[string]any{
		"id": id, "file_id": fileID, "work_id": wid, "canon": canon, "vol": vol, "vol_code": volCode, "no_text": noText,
		"title": title, "work_title": wtitle, "orig_title": origTitle, "orig_work_title": origWtitle, "orig_byline": origByline,
		"byline": byline, "dynasty": dynasty, "time_from": tf, "time_to": tt, "category": category, "orig_category": origCat,
		"type": typ, "extent": extent, "juans_declared": juansDecl, "juan_count": juansCnt, "passage_count": pCnt,
		"note_count": nCnt, "char_count": charCnt, "rel_path": relPath, "pub_date": pubDate, "source_bibl": srcBibl,
	}

	jrows, err := d.SQL.QueryContext(ctx, `SELECT id,doc_id,juan_no,label,start_id,end_id,passage_count,char_count FROM juan_index WHERE doc_id=? ORDER BY start_id`, id)
	if err != nil {
		return nil, err
	}
	juans := []JuanInfo{}
	for jrows.Next() {
		var j JuanInfo
		if err := jrows.Scan(&j.ID, &j.DocID, &j.JuanNo, &j.Label, &j.StartID, &j.EndID, &j.PassageCnt, &j.CharCount); err == nil {
			if lang == "s" {
				j.Label = catalog.ToSimplified(j.Label)
			}
			juans = append(juans, j)
		}
	}
	jrows.Close()

	orows, _ := d.SQL.QueryContext(ctx, `SELECT id,juan_no,passage_id,level,title FROM outlines WHERE doc_id=? ORDER BY id LIMIT 3000`, id)
	outlines := []map[string]any{}
	if orows != nil {
		for orows.Next() {
			var oid, pid, jid, lvl int64
			var ot string
			if orows.Scan(&oid, &jid, &pid, &lvl, &ot) == nil {
				if lang == "s" {
					ot = catalog.ToSimplified(ot)
				}
				outlines = append(outlines, map[string]any{"id": oid, "juan_no": jid, "passage_id": pid, "level": lvl, "title": ot})
			}
		}
		orows.Close()
	}

	srows, _ := d.SQL.QueryContext(ctx, `SELECT id,file_id,title,vol_code,juan_min,juan_max FROM documents WHERE work_id=? ORDER BY vol,id`, wid)
	siblings := []map[string]any{}
	if srows != nil {
		for srows.Next() {
			var sid int64
			var sfid, stitle, svc string
			var j0, j1 int
			if srows.Scan(&sid, &sfid, &stitle, &svc, &j0, &j1) == nil {
				if lang == "s" {
					stitle = catalog.ToSimplified(stitle)
				}
				siblings = append(siblings, map[string]any{"id": sid, "file_id": sfid, "title": stitle, "vol_code": svc, "juan_min": j0, "juan_max": j1})
			}
		}
		srows.Close()
	}

	// Work-level authority info (contributors, multi-category).
	var workInfo any
	wrow := d.SQL.QueryRowContext(ctx, `SELECT work_id,title,byline,dynasty,time_from,time_to,juans,category,orig_category,contributors FROM works WHERE work_id=?`, wid)
	var wID, wTitle, wBy, wDyn, wCat, wOrig string
	var wTf, wTt, wJu int64
	var wContrib sql.NullString
	if wrow.Scan(&wID, &wTitle, &wBy, &wDyn, &wTf, &wTt, &wJu, &wCat, &wOrig, &wContrib) == nil {
		if lang == "s" {
			vals := toSList(wTitle, wBy, wDyn, wCat, wOrig)
			wTitle, wBy, wDyn, wCat, wOrig = vals[0], vals[1], vals[2], vals[3], vals[4]
		}
		var contrib any
		if wContrib.Valid && wContrib.String != "" {
			json.Unmarshal([]byte(wContrib.String), &contrib)
			if lang == "s" {
				if arr, ok := contrib.([]any); ok {
					for _, it := range arr {
						if m, ok := it.(map[string]any); ok {
							if nm, ok := m["name"].(string); ok {
								m["name"] = catalog.ToSimplified(nm)
							}
						}
					}
				}
			}
		}
		workInfo = map[string]any{"work_id": wID, "title": wTitle, "byline": wBy, "dynasty": wDyn, "time_from": wTf, "time_to": wTt, "juans": wJu, "category": wCat, "orig_category": wOrig, "contributors": contrib}
	}

	return map[string]any{"document": docMap, "juans": juans, "outlines": outlines, "parts": siblings, "work": workInfo}, nil
}

func toSList(vals ...string) []string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = catalog.ToSimplified(v)
	}
	return out
}

// PassageRow is a single text unit returned to the client.
type PassageRow struct {
	ID      int64  `json:"id"`
	DocID   int64  `json:"doc_id"`
	JuanNo  int    `json:"juan_no"`
	Page    string `json:"page"`
	Line    string `json:"line"`
	EndLine string `json:"end_line"`
	Ref     string `json:"ref"`
	Kind    string `json:"kind"`
	Level   int    `json:"level"`
	Section string `json:"section"`
	Text    string `json:"text"`
	Markers string `json:"markers,omitempty"`
	Spans   string `json:"spans,omitempty"`
}

func fetchPassagesByIDs(ctx context.Context, sdb *sql.DB, ids []int64, lang, fileID string) ([]PassageRow, error) {
	if len(ids) == 0 {
		return []PassageRow{}, nil
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	q := `SELECT p.id,p.doc_id,d.file_id,p.juan_no,p.page,p.line,p.end_line,p.kind,p.level,p.section,p.text,p.markers,p.spans FROM passages p JOIN documents d ON d.id=p.doc_id WHERE p.id IN (` + strings.Join(ph, ",") + `)`
	rows, err := sdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[int64]PassageRow{}
	for rows.Next() {
		var r PassageRow
		var fid string
		var mk, sp sql.NullString
		if err := rows.Scan(&r.ID, &r.DocID, &fid, &r.JuanNo, &r.Page, &r.Line, &r.EndLine, &r.Kind, &r.Level, &r.Section, &r.Text, &mk, &sp); err != nil {
			return nil, err
		}
		r.Ref = fid + "_p" + firstNonEmptyS(r.Line, r.Page)
		r.Markers = mk.String
		r.Spans = sp.String
		if lang == "s" {
			r.Text = catalog.ToSimplified(r.Text)
			r.Section = catalog.ToSimplified(r.Section)
		}
		m[r.ID] = r
	}
	out := make([]PassageRow, 0, len(ids))
	for _, id := range ids {
		if r, ok := m[id]; ok {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

func firstNonEmptyS(vals ...string) string {
	for _, s := range vals {
		if s != "" {
			return s
		}
	}
	return ""
}

// ReadParams configures a reader page fetch.
type ReadParams struct {
	DocID     int64
	FileID    string
	JuanNo    int // -1 or 0 with AllJuans=true means all juans
	AllJuans  bool
	StartID   int64 // jump to specific passage ID
	AfterID   int64
	BeforeID  int64
	Limit     int
	Lang      string
	WithNotes bool
}

// ReadPassages returns a reader page anchored by juan boundaries and primary-key ranges.
func (d *DB) ReadPassages(ctx context.Context, p ReadParams) (map[string]any, error) {
	if p.Limit <= 0 || p.Limit > 200 {
		p.Limit = 80
	}
	if p.DocID == 0 && p.FileID != "" {
		if err := d.SQL.QueryRowContext(ctx, `SELECT id FROM documents WHERE file_id=?`, p.FileID).Scan(&p.DocID); err != nil {
			return nil, errors.New("未找到该文献文件号")
		}
	}

	// Resolve bounds.
	var lowID, highID int64 = 0, 1<<62 - 1
	var curJuan *JuanInfo
	if !p.AllJuans {
		// Find juan by juan_no, or containing StartID.
		jrows, err := d.SQL.QueryContext(ctx, `SELECT id,doc_id,juan_no,label,start_id,end_id,passage_count,char_count FROM juan_index WHERE doc_id=? ORDER BY start_id`, p.DocID)
		if err == nil {
			var allJ []JuanInfo
			for jrows.Next() {
				var j JuanInfo
				if jrows.Scan(&j.ID, &j.DocID, &j.JuanNo, &j.Label, &j.StartID, &j.EndID, &j.PassageCnt, &j.CharCount) == nil {
					allJ = append(allJ, j)
				}
			}
			jrows.Close()
			if len(allJ) > 0 {
				idx := -1
				refID := p.StartID
				if refID == 0 && p.BeforeID > 0 {
					refID = p.BeforeID - 1
				}
				if refID == 0 && p.AfterID > 0 {
					refID = p.AfterID
				}
				if refID > 0 {
					for i, j := range allJ {
						if refID >= j.StartID && refID <= j.EndID {
							idx = i
							break
						}
					}
					// If cursor lies between juan gaps (should not happen), pick the preceding juan.
					if idx < 0 {
						for i, j := range allJ {
							if j.StartID <= refID {
								idx = i
							} else {
								break
							}
						}
					}
				}
				if idx < 0 && p.JuanNo > 0 {
					for i, j := range allJ {
						if j.JuanNo == p.JuanNo {
							idx = i
							break
						}
					}
				}
				if idx < 0 {
					idx = 0
				}
				curJuan = &allJ[idx]
				lowID, highID = curJuan.StartID, curJuan.EndID
				// Find previous/next juan numbers for UI.
				var prevJn, nextJn any
				for i, j := range allJ {
					if i == idx-1 {
						prevJn = j.JuanNo
					}
					if i == idx+1 {
						nextJn = j.JuanNo
					}
				}
				_ = prevJn
				_ = nextJn
				defer func() {}()
			}
		}
	}

	var ids []int64
	if p.BeforeID > 0 {
		q := `SELECT id FROM passages WHERE doc_id=? AND id>=? AND id<=? AND id<? AND kind<>'meta' ORDER BY id DESC LIMIT ?`
		hi := minI64(highID, p.BeforeID-1)
		rows, err := d.SQL.QueryContext(ctx, q, p.DocID, lowID, highID, hi, p.Limit)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		// reverse to ascending
		for i, j := 0, len(ids)-1; i < j; i, j = i+1, j-1 {
			ids[i], ids[j] = ids[j], ids[i]
		}
	} else {
		startAt := lowID
		if p.AfterID > 0 {
			startAt = maxI64(startAt, p.AfterID+1)
		}
		if p.StartID > 0 && p.AfterID == 0 {
			startAt = maxI64(lowID, p.StartID-int64(p.Limit/4))
		}
		rows, err := d.SQL.QueryContext(ctx, `SELECT id FROM passages WHERE id>=? AND id<=? AND doc_id=? AND kind<>'meta' ORDER BY id LIMIT ?`, startAt, highID, p.DocID, p.Limit)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
	}

	passages, err := fetchPassagesByIDs(ctx, d.SQL, ids, p.Lang, "")
	if err != nil {
		return nil, err
	}

	// Compute juan navigation list compactly.
	jlist, _ := d.juansBrief(ctx, p.DocID, p.Lang)
	var curJ any
	var prevJ, nextJ any
	if curJuan != nil {
		cpy := *curJuan
		if p.Lang == "s" {
			cpy.Label = catalog.ToSimplified(cpy.Label)
		}
		curJ = cpy
		for _, j := range jlist {
			jn := int(j["juan_no"].(int))
			if jn < curJuan.JuanNo {
				prevJ = jn
			} else if jn > curJuan.JuanNo {
				nextJ = jn
				break
			}
		}
	}

	var nextAfter, prevBefore any
	if len(ids) > 0 {
		nextAfter = ids[len(ids)-1]
		prevBefore = ids[0]
	}

	notesMap := map[string]any{}
	if p.WithNotes && len(passages) > 0 {
		codes := collectMarkerCodes(passages, 1800)
		if len(codes) > 0 {
			ph := make([]string, len(codes))
			args := make([]any, 0, len(codes)+1)
			args = append(args, p.DocID)
			for i, c := range codes {
				ph[i] = "?"
				args = append(args, c)
			}
			nrows, err := d.SQL.QueryContext(ctx, `SELECT key,type,n,text FROM notes WHERE doc_id=? AND key IN (`+strings.Join(ph, ",")+`)`, args...)
			if err == nil {
				for nrows.Next() {
					var k, typ, n, txt string
					if nrows.Scan(&k, &typ, &n, &txt) == nil {
						if p.Lang == "s" {
							txt = catalog.ToSimplified(txt)
						}
						notesMap[k] = map[string]any{"type": typ, "n": n, "text": txt}
					}
				}
				nrows.Close()
			}
		}
	}

	return map[string]any{
		"doc_id":       p.DocID,
		"passages":     passages,
		"notes":        notesMap,
		"juans":        jlist,
		"current_juan": curJ,
		"prev_juan":    prevJ,
		"next_juan":    nextJ,
		"next_after":   nextAfter,
		"prev_before":  prevBefore,
		"count":        len(passages),
	}, nil
}

func (d *DB) juansBrief(ctx context.Context, docID int64, lang string) ([]map[string]any, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT juan_no,label,start_id,end_id,passage_count,char_count FROM juan_index WHERE doc_id=? ORDER BY start_id`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var jn int
		var lbl string
		var s, e, pc, cc int64
		if rows.Scan(&jn, &lbl, &s, &e, &pc, &cc) == nil {
			if lang == "s" {
				lbl = catalog.ToSimplified(lbl)
			}
			out = append(out, map[string]any{"juan_no": jn, "label": lbl, "start_id": s, "end_id": e, "passage_count": pc, "char_count": cc})
		}
	}
	return out, rows.Err()
}

func collectMarkerCodes(rows []PassageRow, capN int) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, r := range rows {
		if r.Markers == "" {
			continue
		}
		var arr []any
		if json.Unmarshal([]byte(r.Markers), &arr) != nil {
			continue
		}
		for _, item := range arr {
			if a, ok := item.([]any); ok && len(a) >= 2 {
				if s, ok := a[1].(string); ok {
					for _, code := range strings.Split(s, ",") {
						code = strings.TrimSpace(code)
						if code != "" && !seen[code] {
							seen[code] = true
							out = append(out, code)
							if len(out) >= capN {
								return out
							}
						}
					}
				}
			}
		}
	}
	return out
}

// SearchParams configures full-text and metadata search.
type SearchParams struct {
	Q         string
	Scope     string // text | title
	Mode      string // phrase | and | or
	Canon     string
	Category  string
	WorkID    string
	DocID     int64
	FileID    string
	Dynasty   string
	FromYear  int
	ToYear    int
	BodyOnly  bool
	Cursor    int64
	Dir       string // next | prev
	Limit     int
	Lang      string
	S2T       bool
	WantCount bool // 是否计算上限 5001 的总数（默认关闭以保证极速首屏）
}

// Search performs fast FTS5 trigram keyset search with bounded-count statistics.
func (d *DB) Search(ctx context.Context, p SearchParams) (map[string]any, error) {
	start := time.Now()
	if p.Limit <= 0 || p.Limit > 100 {
		p.Limit = 30
	}
	q := strings.TrimSpace(p.Q)
	if q == "" {
		return nil, errors.New("请输入检索关键词")
	}
	if p.S2T || p.Lang == "s" {
		q = catalog.ToTraditional(q)
	}
	q = strings.ReplaceAll(q, `"`, " ")
	q = strings.TrimSpace(q)

	// Fast path: in-book search via doc_id LIKE to avoid corpus-wide FTS scans.
	if (p.DocID > 0 || p.FileID != "") && p.Scope != "title" {
		return d.searchInDoc(ctx, p, q, start)
	}

	mode := p.Mode
	if mode == "" {
		if p.Scope == "title" {
			mode = "and"
		} else {
			mode = "phrase"
		}
	}
	mq := buildFTSQuery(q, mode)
	if mq == "" {
		return nil, errors.New("关键词不能为空或仅包含标点")
	}

	limitFetch := p.Limit + 1
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var idSQL string
	args := []any{mq}

	// Title / author / code scope uses doc_fts.
	if p.Scope == "title" {
		conds := []string{"1=1"}
		if p.Canon != "" {
			conds, args = addInFilter(conds, args, "d.canon", p.Canon)
		}
		if p.Category != "" {
			conds = append(conds, `EXISTS (SELECT 1 FROM doc_categories dc WHERE dc.category=? AND dc.doc_id=d.id)`)
			args = append(args, catalog.ToTraditional(p.Category))
		}
		if p.WorkID != "" {
			conds = append(conds, `d.work_id=?`)
			args = append(args, strings.ToUpper(p.WorkID))
		}
		if p.Dynasty != "" {
			conds = append(conds, `d.dynasty=?`)
			args = append(args, catalog.ToTraditional(p.Dynasty))
		}
		dirOp, ord := ">", "ASC"
		if p.Dir == "prev" {
			dirOp, ord = "<", "DESC"
		}
		conds = append(conds, `f.rowid`+dirOp+`?`)
		args = append(args, p.Cursor)
		idSQL = `SELECT f.rowid FROM doc_fts f CROSS JOIN documents d ON d.id=f.rowid WHERE doc_fts MATCH ? AND ` + strings.Join(conds, " AND ") + ` ORDER BY f.rowid ` + ord + ` LIMIT ?`
		args = append(args, limitFetch)
		rows, err := d.SQL.QueryContext(cctx, idSQL, args...)
		if err != nil {
			return nil, mapSearchErr(err, time.Since(start))
		}
		var ids []int64
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		hasMore := len(ids) > p.Limit
		if hasMore {
			ids = ids[:p.Limit]
		}
		if p.Dir == "prev" {
			reverseI64(ids)
		}
		items, err := d.docRowsByIDs(ctx, ids, p.Lang)
		if err != nil {
			return nil, err
		}
		var tNext, tPrev any
		if len(ids) > 0 {
			tNext, tPrev = ids[len(ids)-1], ids[0]
		}
		return map[string]any{"mode": "title", "items": items, "count": len(items), "has_more": hasMore, "next_cursor": tNext, "prev_cursor": tPrev, "elapsed_ms": time.Since(start).Milliseconds(), "query_traditional": q}, nil
	}

	// Full-text scope: build minimal CROSS JOIN chain and join documents only if filters need them.
	needPassages := p.BodyOnly
	needDocs := p.Canon != "" || p.Category != "" || p.WorkID != "" || p.Dynasty != "" || p.FromYear != 0 || p.ToYear != 0
	conds := []string{"1=1"}

	if needPassages || p.FileID != "" {
		// p needed for filters
	}
	if needPassages {
		conds = append(conds, `p.kind NOT IN ('juan','meta')`)
	} else {
		// Exclude structural juan title wrappers from default full-text results for cleaner relevance.
		needPassages = true
		conds = append(conds, `p.kind NOT IN ('juan','meta')`)
	}
	if p.BodyOnly {
		conds[len(conds)-1] = `p.kind NOT IN ('head','juan','meta','byline')`
	}
	if p.Canon != "" {
		conds, args = addInFilter(conds, args, "d.canon", p.Canon)
	}
	if p.Category != "" {
		conds = append(conds, `EXISTS (SELECT 1 FROM doc_categories dc WHERE dc.category=? AND dc.doc_id=d.id)`)
		args = append(args, catalog.ToTraditional(p.Category))
	}
	if p.WorkID != "" {
		conds = append(conds, `d.work_id=?`)
		args = append(args, strings.ToUpper(p.WorkID))
	}
	if p.Dynasty != "" {
		conds = append(conds, `d.dynasty=?`)
		args = append(args, catalog.ToTraditional(p.Dynasty))
	}
	if p.FromYear != 0 {
		conds = append(conds, `(d.time_to=0 OR d.time_to>=?)`)
		args = append(args, p.FromYear)
	}
	if p.ToYear != 0 {
		conds = append(conds, `(d.time_from=0 OR d.time_from<=?)`)
		args = append(args, p.ToYear)
	}

	dirOp, ord := ">", "ASC"
	if p.Dir == "prev" {
		dirOp, ord = "<", "DESC"
	}
	conds = append(conds, `f.rowid`+dirOp+`?`)
	args = append(args, p.Cursor)

	fromPart := ` FROM passage_fts f`
	if needPassages || needDocs || p.FileID != "" {
		fromPart += ` CROSS JOIN passages p ON p.id=f.rowid`
	}
	if needDocs || p.FileID != "" {
		fromPart += ` CROSS JOIN documents d ON d.id=p.doc_id`
	}
	if p.FileID != "" {
		conds = append(conds, `d.file_id=?`)
		args = append(args, p.FileID)
	}

	idSQL = `SELECT f.rowid` + fromPart + ` WHERE passage_fts MATCH ? AND ` + strings.Join(conds, " AND ") + ` ORDER BY f.rowid ` + ord + ` LIMIT ?`
	args = append(args, limitFetch)

	rows, err := d.SQL.QueryContext(cctx, idSQL, args...)
	if err != nil {
		return nil, mapSearchErr(err, time.Since(start))
	}
	var ids []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()

	hasMore := len(ids) > p.Limit
	if hasMore {
		ids = ids[:p.Limit]
	}
	if p.Dir == "prev" {
		reverseI64(ids)
	}
	// Page hydration runs immediately. Total count is optional (opt-in via count=1) so common terms never stall.
	type countRes struct {
		val    any
		capped bool
	}
	var countCh chan countRes
	var countCancel context.CancelFunc
	if p.Cursor == 0 && p.WantCount {
		countCh = make(chan countRes, 1)
		var cc context.Context
		cc, countCancel = context.WithTimeout(context.Background(), 5*time.Second)
		cArgs := make([]any, 0, len(args)-2)
		cArgs = append(cArgs, mq)
		cArgs = append(cArgs, args[1:len(args)-2]...)
		countSQL := `SELECT COUNT(*) FROM (SELECT f.rowid` + fromPart + ` WHERE passage_fts MATCH ? AND ` + strings.Join(conds[:len(conds)-1], " AND ") + ` LIMIT 5001)`
		go func() {
			defer countCancel()
			var cnt int
			err := d.SQL.QueryRowContext(cc, countSQL, cArgs...).Scan(&cnt)
			if err != nil {
				countCh <- countRes{val: "海量", capped: true}
				return
			}
			if cnt >= 5001 {
				countCh <- countRes{val: "5000+", capped: true}
			} else {
				countCh <- countRes{val: cnt, capped: false}
			}
		}()
	}

	items, err := d.passagesWithContext(ctx, ids, q, p.Lang)
	if err != nil {
		if countCancel != nil {
			countCancel()
		}
		return nil, err
	}
	var total any = nil
	countCapped := false
	countRequested := false
	if p.Cursor == 0 && countCh != nil {
		countRequested = true
		select {
		case cr := <-countCh:
			total, countCapped = cr.val, cr.capped
		case <-time.After(5500 * time.Millisecond):
			if countCancel != nil {
				countCancel()
			}
			total, countCapped = "海量", true
		}
	}

	var nextCursor, prevCursor any
	if len(ids) > 0 {
		nextCursor, prevCursor = ids[len(ids)-1], ids[0]
	}
	return map[string]any{
		"mode":              "text",
		"items":             items,
		"count":             len(items),
		"total":             total,
		"total_capped":      countCapped,
		"count_requested":   countRequested,
		"has_more":          hasMore,
		"next_cursor":       nextCursor,
		"prev_cursor":       prevCursor,
		"elapsed_ms":        time.Since(start).Milliseconds(),
		"query_traditional": q,
	}, nil
}

func addInFilter(conds []string, args []any, col, csv string) ([]string, []any) {
	parts := strings.Split(csv, ",")
	ph := []string{}
	for _, s := range parts {
		s = strings.TrimSpace(s)
		if s != "" {
			ph = append(ph, "?")
			args = append(args, s)
		}
	}
	if len(ph) > 0 {
		conds = append(conds, col+" IN ("+strings.Join(ph, ",")+")")
	}
	return conds, args
}

func mapSearchErr(err error, el time.Duration) error {
	if strings.Contains(err.Error(), "interrupted") || strings.Contains(err.Error(), "context deadline") || errors.Is(err, context.DeadlineExceeded) {
		return errors.New("检索超时：关键词命中范围过大，请增加字数、限定藏经/部类或改用多词 AND 检索")
	}
	return err
}

func (d *DB) searchInDoc(ctx context.Context, p SearchParams, qt string, start time.Time) (map[string]any, error) {
	cond := "d.id=?"
	var arg any
	if p.DocID > 0 {
		arg = p.DocID
	} else {
		cond = "d.file_id=?"
		arg = p.FileID
	}
	pat := "%" + escapeLike(qt) + "%"
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	rows, err := d.SQL.QueryContext(cctx, `SELECT p.id FROM passages p CROSS JOIN documents d ON d.id=p.doc_id WHERE `+cond+` AND p.kind<>'meta' AND p.text LIKE ? ESCAPE '\' ORDER BY p.id LIMIT 5001`, arg, pat)
	if err != nil {
		return nil, err
	}
	var all []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		all = append(all, id)
	}
	rows.Close()
	// Keyset slice
	page := []int64{}
	if p.Dir == "prev" {
		reverseI64(all)
		for _, id := range all {
			if p.Cursor > 0 && id >= p.Cursor {
				continue
			}
			page = append(page, id)
			if len(page) >= p.Limit {
				break
			}
		}
		reverseI64(page)
	} else {
		for _, id := range all {
			if p.Cursor > 0 && id <= p.Cursor {
				continue
			}
			page = append(page, id)
			if len(page) >= p.Limit {
				break
			}
		}
	}
	items, err := d.passagesWithContext(ctx, page, qt, p.Lang)
	if err != nil {
		return nil, err
	}
	var nextC, prevC any
	if len(page) > 0 {
		nextC, prevC = page[len(page)-1], page[0]
	}
	return map[string]any{
		"mode": "inbook", "items": items, "total": len(all), "count": len(items),
		"has_more": len(items) == p.Limit, "next_cursor": nextC, "prev_cursor": prevC,
		"elapsed_ms": time.Since(start).Milliseconds(), "query_traditional": qt,
	}, nil
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func (d *DB) docRowsByIDs(ctx context.Context, ids []int64, lang string) ([]map[string]any, error) {
	out := []map[string]any{}
	if len(ids) == 0 {
		return out, nil
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	rows, err := d.SQL.QueryContext(ctx, `SELECT id,file_id,work_id,title,work_title,byline,dynasty,category,vol_code,juan_count,char_count FROM documents WHERE id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[int64]map[string]any{}
	for rows.Next() {
		var id int64
		var fid, wid, t, wt, b, dyn, cat, vc string
		var jc int64
		var cc int64
		if rows.Scan(&id, &fid, &wid, &t, &wt, &b, &dyn, &cat, &vc, &jc, &cc) == nil {
			if lang == "s" {
				vals := toSList(t, wt, b, dyn, cat)
				t, wt, b, dyn, cat = vals[0], vals[1], vals[2], vals[3], vals[4]
			}
			m[id] = map[string]any{"id": id, "file_id": fid, "work_id": wid, "title": t, "work_title": wt, "byline": b, "dynasty": dyn, "category": cat, "vol_code": vc, "juan_count": jc, "char_count": cc}
		}
	}
	for _, id := range ids {
		if v, ok := m[id]; ok {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

type searchItem struct {
	ID        int64  `json:"id"`
	DocID     int64  `json:"doc_id"`
	FileID    string `json:"file_id"`
	WorkID    string `json:"work_id"`
	DocTitle  string `json:"doc_title"`
	WorkTitle string `json:"work_title"`
	Byline    string `json:"byline"`
	Canon     string `json:"canon"`
	Category  string `json:"category"`
	JuanNo    int    `json:"juan_no"`
	Page      string `json:"page"`
	Line      string `json:"line"`
	Ref       string `json:"ref"`
	Kind      string `json:"kind"`
	Section   string `json:"section"`
	Snippet   string `json:"snippet"`
	HTML      string `json:"html"`
}

func (d *DB) passagesWithContext(ctx context.Context, ids []int64, q, lang string) ([]searchItem, error) {
	out := []searchItem{}
	if len(ids) == 0 {
		return out, nil
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	rows, err := d.SQL.QueryContext(ctx, `SELECT p.id,p.doc_id,d.file_id,d.work_id,d.title,d.work_title,d.byline,d.canon,d.category,p.juan_no,p.page,p.line,p.kind,p.section,p.text FROM passages p JOIN documents d ON d.id=p.doc_id WHERE p.id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[int64]searchItem{}
	terms := splitTermsForHighlight(q)
	if lang == "s" {
		cvt := make([]string, len(terms))
		for i, t := range terms {
			cvt[i] = catalog.ToSimplified(t)
		}
		terms = cvt
	}
	for rows.Next() {
		var it searchItem
		var rawText string
		if rows.Scan(&it.ID, &it.DocID, &it.FileID, &it.WorkID, &it.DocTitle, &it.WorkTitle, &it.Byline, &it.Canon, &it.Category, &it.JuanNo, &it.Page, &it.Line, &it.Kind, &it.Section, &rawText) != nil {
			continue
		}
		it.Ref = it.FileID + "_p" + firstNonEmptyS(it.Line, it.Page)
		displayText := rawText
		if lang == "s" {
			displayText = catalog.ToSimplified(rawText)
			it.DocTitle = catalog.ToSimplified(it.DocTitle)
			it.WorkTitle = catalog.ToSimplified(it.WorkTitle)
			it.Byline = catalog.ToSimplified(it.Byline)
			it.Category = catalog.ToSimplified(it.Category)
			it.Section = catalog.ToSimplified(it.Section)
		}
		snippet, hhtml := makeSnippetHTML(displayText, terms, 48)
		it.Snippet = snippet
		it.HTML = hhtml
		m[it.ID] = it
	}
	for _, id := range ids {
		if v, ok := m[id]; ok {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

func splitTermsForHighlight(q string) []string {
	fields := strings.FieldsFunc(q, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == ',' || r == '，' || r == '；' || r == ';'
	})
	out := []string{}
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f != "" {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		out = append(out, q)
	}
	// Longest first prevents nested short-term swallowing.
	sort.Slice(out, func(i, j int) bool { return len([]rune(out[i])) > len([]rune(out[j])) })
	return out
}

type hSpan struct{ s, e int }

func makeSnippetHTML(text string, terms []string, radius int) (string, string) {
	runes := []rune(text)
	if len(runes) == 0 {
		return "", ""
	}
	// Find first occurrence position (rune index).
	firstPos := -1
	for _, term := range terms {
		if term == "" {
			continue
		}
		idx := strings.Index(text, term)
		if idx >= 0 {
			rp := utf8.RuneCountInString(text[:idx])
			if firstPos < 0 || rp < firstPos {
				firstPos = rp
			}
		}
	}
	s, e := 0, len(runes)
	if firstPos >= 0 {
		s = firstPos - radius
		if s < 0 {
			s = 0
		}
		e = firstPos + radius*2 + 10
		if e > len(runes) {
			e = len(runes)
		}
		// Prefer expanding to nearby punctuation boundaries slightly.
		for k := s; k < minI(len(runes), s+25) && k < e; k++ {
			if strings.ContainsRune("。！？；\n", runes[k]) {
				s = k + 1
				break
			}
		}
	}
	window := string(runes[s:e])
	lowWin := strings.ToLower(window)
	type interval struct{ a, b int }
	var ivs []interval
	for _, term := range terms {
		lt := strings.ToLower(term)
		if lt == "" {
			continue
		}
		off := 0
		for off <= len(lowWin)-len(lt) {
			idx := strings.Index(lowWin[off:], lt)
			if idx < 0 {
				break
			}
			bs := off + idx
			be := bs + len(lt)
			rs := utf8.RuneCountInString(window[:bs])
			re := rs + utf8.RuneCountInString(window[bs:be])
			ivs = append(ivs, interval{rs, re})
			off = be
		}
	}
	sort.Slice(ivs, func(i, j int) bool { return ivs[i].a < ivs[j].a })
	var merged []interval
	for _, iv := range ivs {
		if len(merged) > 0 && iv.a <= merged[len(merged)-1].b {
			if iv.b > merged[len(merged)-1].b {
				merged[len(merged)-1].b = iv.b
			}
		} else {
			merged = append(merged, iv)
		}
	}
	wr := []rune(window)
	var sb strings.Builder
	pos := 0
	for _, iv := range merged {
		if iv.a < pos {
			continue
		}
		if iv.a > pos {
			sb.WriteString(html.EscapeString(string(wr[pos:iv.a])))
		}
		sb.WriteString(`<mark>`)
		sb.WriteString(html.EscapeString(string(wr[iv.a:iv.b])))
		sb.WriteString(`</mark>`)
		pos = iv.b
	}
	if pos < len(wr) {
		sb.WriteString(html.EscapeString(string(wr[pos:])))
	}
	prefix, suffix := "", ""
	if s > 0 {
		prefix = "…"
	}
	if e < len(runes) {
		suffix = "…"
	}
	return prefix + window + suffix, prefix + sb.String() + suffix
}

func minI(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func minI64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
func maxI64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
func reverseI64(s []int64) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}

// buildFTSQuery converts user text into our spaced trigram FTS5 syntax.
func buildFTSQuery(q, mode string) string {
	cleanField := func(s string) string { return strings.TrimSpace(s) }
	switch mode {
	case "and", "or":
		parts := strings.FieldsFunc(q, func(r rune) bool {
			return r == ' ' || r == '\t' || r == '\n' || r == ',' || r == '，' || r == ';' || r == '；'
		})
		phrases := []string{}
		for _, pt := range parts {
			ph := BuildFTSPhrase(cleanField(pt))
			if ph != "" {
				phrases = append(phrases, "("+ph+")")
			}
		}
		if len(phrases) == 0 {
			return BuildFTSPhrase(q)
		}
		op := " AND "
		if mode == "or" {
			op = " OR "
		}
		return strings.Join(phrases, op)
	default:
		// Phrase mode: treat full input (spaces removed) as contiguous phrase.
		return BuildFTSPhrase(q)
	}
}

// BuildQueryForTest exposes query construction for unit tests.
func BuildQueryForTest(q, mode string) string { return buildFTSQuery(q, mode) }

var (
	reLineRef = regexp.MustCompile(`^([A-Za-z]{1,2}\d{2,3}n[A-Za-z0-9]+)[_\.](?:p)?(\d{4}[a-cA-C]\d{2})`)
	reFileID  = regexp.MustCompile(`^[A-Za-z]{1,2}\d{2,3}n[A-Za-z0-9]+$`)
	reWorkID  = regexp.MustCompile(`^([A-Za-z]{1,2})0*(\d{1,4})([A-Za-z]?)$`)
)

// Locate resolves CBETA reference strings (T08n0251_p0848c06, T08n0251, T0251, T251) to a passage.
func (d *DB) Locate(ctx context.Context, ref, lang string) (map[string]any, error) {
	ref = strings.TrimSpace(ref)
	ref = strings.TrimSuffix(ref, ".xml")
	var directDocID int64
	if err := d.SQL.QueryRowContext(ctx, `SELECT id FROM documents WHERE file_id=?`, ref).Scan(&directDocID); err == nil {
		return map[string]any{"doc_id": directDocID, "kind": "file_id", "ref": ref}, nil
	}
	if m := reLineRef.FindStringSubmatch(ref); m != nil {
		fid := strings.ToUpper(m[1][:1]) + m[1][1:]
		// Rebuild canonical case (prefix canon uppercase, rest as-is).
		fid = m[1]
		line := strings.ToLower(m[2])
		var docID int64
		if err := d.SQL.QueryRowContext(ctx, `SELECT id FROM documents WHERE file_id=?`, fid).Scan(&docID); err != nil {
			return nil, errors.New("未找到卷册文件号：" + fid)
		}
		var pid int64
		err := d.SQL.QueryRowContext(ctx, `SELECT id FROM passages WHERE doc_id=? AND line IS NOT NULL AND line<>'' AND line>=? ORDER BY id LIMIT 1`, docID, line).Scan(&pid)
		if err != nil {
			// Fallback to page prefix
			page := line[:5]
			err = d.SQL.QueryRowContext(ctx, `SELECT id FROM passages WHERE doc_id=? AND page=? ORDER BY id LIMIT 1`, docID, page).Scan(&pid)
		}
		if err != nil {
			err = d.SQL.QueryRowContext(ctx, `SELECT id FROM passages WHERE doc_id=? ORDER BY id LIMIT 1`, docID).Scan(&pid)
		}
		if err != nil {
			return nil, errors.New("该文献暂无可定位正文段落")
		}
		return map[string]any{"doc_id": docID, "passage_id": pid, "kind": "line_ref", "ref": ref}, nil
	}
	upper := strings.ToUpper(ref)
	if reFileID.MatchString(upper) || reFileID.MatchString(ref) {
		fid := ref
		if !reFileID.MatchString(fid) {
			fid = upper
		}
		var docID int64
		if err := d.SQL.QueryRowContext(ctx, `SELECT id FROM documents WHERE file_id=?`, fid).Scan(&docID); err != nil {
			return nil, errors.New("未找到文件号：" + ref)
		}
		return map[string]any{"doc_id": docID, "kind": "file_id", "ref": ref}, nil
	}
	if m := reWorkID.FindStringSubmatch(ref); m != nil {
		wid := strings.ToUpper(m[1]) + fmt.Sprintf("%04d", atoiSafe(m[2])) + m[3]
		var docID int64
		err := d.SQL.QueryRowContext(ctx, `SELECT id FROM documents WHERE work_id=? ORDER BY vol,id LIMIT 1`, wid).Scan(&docID)
		if err != nil {
			return nil, errors.New("未找到经号：" + wid)
		}
		return map[string]any{"doc_id": docID, "kind": "work_id", "work_id": wid, "ref": ref}, nil
	}
	return nil, errors.New("无法识别的定位格式，示例：T0251、T08n0251、T08n0251_p0848c06")
}

func atoiSafe(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

var famousWorks = []string{
	"T0251", "T0235", "T0262", "T0278", "T0279", "T0001", "T0026", "T0099", "T0125",
	"X1425", "T2005", "T1998", "T2016", "T2008", "T0210", "T0374", "T0310", "T0366", "T0367",
}

// RandomQuote returns a serendipitous passage (favoring famous sutras 65% of the time).
func (d *DB) RandomQuote(ctx context.Context, lang, canon string) (map[string]any, error) {
	// Get a random work from candidate pool.
	var wid string
	if canon == "" && rand.Intn(100) < 65 {
		wid = famousWorks[rand.Intn(len(famousWorks))]
	}
	var docID int64
	var title, workID, byline, fileID string
	var err error
	if wid != "" {
		err = d.SQL.QueryRowContext(ctx, `SELECT d.id,d.title,d.work_id,d.byline,d.file_id FROM documents d WHERE d.work_id=? ORDER BY d.vol LIMIT 1`, wid).Scan(&docID, &title, &workID, &byline, &fileID)
	}
	if err != nil || docID == 0 {
		ccond := ""
		var args []any
		if canon != "" {
			ccond = " WHERE canon=?"
			args = append(args, canon)
		}
		rows, qerr := d.SQL.QueryContext(ctx, `SELECT id FROM documents`+ccond+` ORDER BY id`, args...)
		if qerr != nil {
			return nil, qerr
		}
		var dids []int64
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			dids = append(dids, id)
		}
		rows.Close()
		if len(dids) == 0 {
			return nil, errors.New("没有可选文献")
		}
		docID = dids[rand.Intn(len(dids))]
		d.SQL.QueryRowContext(ctx, `SELECT title,work_id,byline,file_id FROM documents WHERE id=?`, docID).Scan(&title, &workID, &byline, &fileID)
	}
	// Pick a random offset inside the document by row count sampling via PK window.
	var minID, maxID int64
	d.SQL.QueryRowContext(ctx, `SELECT MIN(id),MAX(id) FROM passages WHERE doc_id=?`, docID).Scan(&minID, &maxID)
	var p PassageRow
	for tries := 0; tries < 15; tries++ {
		cand := minID
		if maxID > minID {
			cand = minID + rand.Int63n(maxID-minID+1)
		}
		err = d.SQL.QueryRowContext(ctx, `SELECT id,juan_no,page,line,section,text,kind FROM passages WHERE doc_id=? AND id>=? AND kind IN ('p','verse') AND length(text) BETWEEN 18 AND 180 ORDER BY id LIMIT 1`, docID, cand).
			Scan(&p.ID, &p.JuanNo, &p.Page, &p.Line, &p.Section, &p.Text, &p.Kind)
		if err == nil {
			break
		}
	}
	if p.ID == 0 {
		d.SQL.QueryRowContext(ctx, `SELECT id,juan_no,page,line,section,text,kind FROM passages WHERE doc_id=? ORDER BY id LIMIT 1`, docID).
			Scan(&p.ID, &p.JuanNo, &p.Page, &p.Line, &p.Section, &p.Text, &p.Kind)
	}
	p.DocID = docID
	p.Ref = fileID + "_p" + firstNonEmptyS(p.Line, p.Page)
	if lang == "s" {
		p.Text = catalog.ToSimplified(p.Text)
		title = catalog.ToSimplified(title)
		byline = catalog.ToSimplified(byline)
	}
	return map[string]any{"passage": p, "title": title, "work_id": workID, "byline": byline, "file_id": fileID}, nil
}

// NotesForKeys fetches specific note keys for a document.
func (d *DB) NotesForKeys(ctx context.Context, docID int64, keys []string, lang string) (map[string]any, error) {
	out := map[string]any{}
	if len(keys) == 0 || len(keys) > 2000 {
		return out, nil
	}
	ph := make([]string, len(keys))
	args := make([]any, 0, len(keys)+1)
	args = append(args, docID)
	for i, k := range keys {
		ph[i] = "?"
		args[i] = k
	}
	rows, err := d.SQL.QueryContext(ctx, `SELECT key,type,n,text FROM notes WHERE doc_id=? AND key IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, typ, n, txt string
		if rows.Scan(&k, &typ, &n, &txt) == nil {
			if lang == "s" {
				txt = catalog.ToSimplified(txt)
			}
			out[k] = map[string]any{"type": typ, "n": n, "text": txt}
		}
	}
	return out, nil
}
