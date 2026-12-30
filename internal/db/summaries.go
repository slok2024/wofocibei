package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"cbeta-zen/internal/catalog"
)

// populateSummaries fills logical works, persons, canons, categories, bulei trees and gaiji tables.
func populateSummaries(ctx context.Context, sdb *sql.DB, meta *catalog.Metadata, summaries []docSummary) error {
	tx, err := sdb.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Group documents by logical work_id and canon.
	type workAgg struct {
		id      string
		docIDs  []int64
		charCnt int64
		title   string
		byline  string
	}
	worksMap := map[string]*workAgg{}
	canonDocs := map[string][]int64{}
	canonChars := map[string]int64{}
	catDocs := map[string]map[int64]bool{}
	catChars := map[string]int64{}
	docCatsOverride := map[int64][]string{}

	for _, s := range summaries {
		wa := worksMap[s.workID]
		if wa == nil {
			wa = &workAgg{id: s.workID}
			worksMap[s.workID] = wa
		}
		wa.docIDs = append(wa.docIDs, s.id)
		wa.charCnt += s.charCount
		if s.title != "" {
			if aw := meta.Authority[s.workID]; aw != nil && aw.Title != "" {
				wa.title = aw.Title
			} else {
				wa.title = s.title
			}
		}
		canonDocs[s.canon] = append(canonDocs[s.canon], s.id)
		canonChars[s.canon] += s.charCount

		cats := s.cats
		// Enrich docs lacking Authority category using CBETA bulei root category later.
		seenCat := map[string]bool{}
		for _, c := range cats {
			if !seenCat[c] {
				seenCat[c] = true
				if catDocs[c] == nil {
					catDocs[c] = map[int64]bool{}
				}
				catDocs[c][s.id] = true
				catChars[c] += s.charCount
			}
		}
		docCatsOverride[s.id] = cats
	}

	// Build bulei node -> document mapping and category enrichment from root nodes.
	workToDocs := map[string][]int64{}
	docJuanRange := map[int64][2]int{}
	{
		rows, err := tx.QueryContext(ctx, `SELECT id, work_id, juan_min, juan_max FROM documents`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			var wid string
			var j0, j1 int
			if rows.Scan(&id, &wid, &j0, &j1) == nil {
				workToDocs[wid] = append(workToDocs[wid], id)
				docJuanRange[id] = [2]int{j0, j1}
			}
		}
		rows.Close()
	}

	nodeDocs := map[int64]map[int64]int{} // nodeID -> (docID -> best juan hint)
	nodeByID := map[int64]catalog.BuleiNode{}
	children := map[int64][]int64{}
	rootOrder := []int64{}
	for _, n := range meta.Bulei {
		nodeByID[n.ID] = n
		children[n.ParentID] = append(children[n.ParentID], n.ID)
		if n.Depth == 0 || n.ParentID == 0 {
			rootOrder = append(rootOrder, n.ID)
		}
	}

	var computeSet func(id int64) map[int64]int
	computeSet = func(id int64) map[int64]int {
		if m, ok := nodeDocs[id]; ok {
			return m
		}
		n := nodeByID[id]
		out := map[int64]int{}
		if n.WorkID != "" {
			for _, did := range workToDocs[n.WorkID] {
				juanHint := n.JuanFrom
				if juanHint > 0 {
					r := docJuanRange[did]
					// Only map juan range to overlapping documents; skip non-overlapping parts.
					if jt := n.JuanTo; jt > 0 && (juanHint > r[1] || jt < r[0]) {
						continue
					}
					if r[0] > juanHint {
						juanHint = r[0]
					}
				}
				out[did] = juanHint
			}
		}
		for _, cid := range children[id] {
			sub := computeSet(cid)
			for did, jh := range sub {
				if old, exists := out[did]; !exists || (old == 0 && jh > 0) {
					out[did] = jh
				}
			}
		}
		nodeDocs[id] = out
		return out
	}
	for _, rid := range rootOrder {
		computeSet(rid)
	}

	// Fill fallback categories from root bulei nodes for docs currently only holding generic fallback.
	for _, rid := range rootOrder {
		n := nodeByID[rid]
		label := strings.TrimSpace(n.Label)
		if f := strings.Fields(label); len(f) >= 2 && len(f[0]) == 2 && f[0][0] >= '0' && f[0][0] <= '9' {
			label = f[1]
		}
		if !strings.HasSuffix(label, "部類") {
			continue
		}
		for did := range nodeDocs[rid] {
			cur := docCatsOverride[did]
			isFallback := len(cur) == 0
			if isFallback {
				docCatsOverride[did] = []string{label}
				summariesIdxUpdate(summaries, did, label)
				if catDocs[label] == nil {
					catDocs[label] = map[int64]bool{}
				}
				catDocs[label][did] = true
			}
		}
	}

	// Any still-unassigned categories get canon-aware fallback.
	canonByDoc := map[int64]string{}
	for _, s := range summaries {
		canonByDoc[s.id] = s.canon
	}
	for did, cur := range docCatsOverride {
		if len(cur) == 0 {
			c := canonDefaultCategory(canonByDoc[did])
			docCatsOverride[did] = []string{c}
			if catDocs[c] == nil {
				catDocs[c] = map[int64]bool{}
			}
			catDocs[c][did] = true
		}
	}

	// Insert works + contributors.
	insWork, _ := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO works(work_id,authority_id,title,byline,dynasty,time_from,time_to,juans,cjk_chars,category,orig_category,type,contributors,doc_count,char_count) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	insPerson, _ := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO persons(id,name) VALUES(?,?)`)
	insWP, _ := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO work_persons(work_id,person_id) VALUES(?,?)`)
	for wid, wa := range worksMap {
		aw := meta.Authority[wid]
		title, byline, dynasty, cat, origCat, typ, cid := wa.title, "", "", "", "", "", ""
		tf, tt, juans, cjk := 0, 0, 0, 0
		contribJSON := ""
		if aw != nil {
			cid = aw.AuthorityID
			title = firstNonEmptyStr(aw.Title, wa.title)
			byline = aw.Byline
			dynasty = aw.Dynasty
			cat = aw.Category
			origCat = aw.OrigCategory
			typ = aw.Type
			tf, tt, juans, cjk = aw.TimeFrom, aw.TimeTo, aw.Juans, aw.CJKChars
			if len(aw.Contributors) > 0 {
				if b, e := json.Marshal(aw.Contributors); e == nil {
					contribJSON = string(b)
				}
				for _, c := range aw.Contributors {
					pid := c.ID
					if pid == "" {
						pid = "NAME:" + c.Name
					}
					insPerson.ExecContext(ctx, pid, c.Name)
					insWP.ExecContext(ctx, wid, pid)
				}
			}
		} else {
			// Fallback metadata from first document row of this work.
			var dBy, dDyn string
			tx.QueryRowContext(ctx, `SELECT byline, dynasty FROM documents WHERE work_id=? ORDER BY id LIMIT 1`, wid).Scan(&dBy, &dDyn)
			byline, dynasty = dBy, dDyn
		}
		insWork.ExecContext(ctx, wid, cid, title, byline, dynasty, tf, tt, juans, cjk, cat, origCat, typ, contribJSON, len(wa.docIDs), wa.charCnt)
	}
	insWork.Close()
	insPerson.Close()
	insWP.Close()

	// Canons.
	insCanon, _ := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO canons(code,name_zh,short_zh,name_en,abbr,volumes_decl,doc_count,work_count,char_count) VALUES(?,?,?,?,?,?,?,?,?)`)
	for code, c := range meta.Canons {
		wset := map[string]bool{}
		for _, did := range canonDocs[code] {
			var wid string
			tx.QueryRowContext(ctx, `SELECT work_id FROM documents WHERE id=?`, did).Scan(&wid)
			wset[wid] = true
		}
		insCanon.ExecContext(ctx, code, c.TitleZh, c.ShortZh, c.TitleEn, c.Abbrev, c.VolumesDecl, len(canonDocs[code]), len(wset), canonChars[code])
	}
	insCanon.Close()

	// Categories & doc_categories (rebuild overrides cleanly).
	tx.ExecContext(ctx, `DELETE FROM doc_categories`)
	insCat, _ := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO categories(name,doc_count,char_count) VALUES(?,?,?)`)
	for name, set := range catDocs {
		var ch int64
		for did := range set {
			var c int64
			tx.QueryRowContext(ctx, `SELECT char_count FROM documents WHERE id=?`, did).Scan(&c)
			ch += c
			tx.ExecContext(ctx, `INSERT OR IGNORE INTO doc_categories(category,doc_id) VALUES(?,?)`, name, did)
		}
		insCat.ExecContext(ctx, name, len(set), ch)
	}
	insCat.Close()
	for did, cats := range docCatsOverride {
		tx.ExecContext(ctx, `UPDATE documents SET category=? WHERE id=?`, firstCat(cats), did)
	}

	// Bulei nodes & links.
	insBN, _ := tx.PrepareContext(ctx, `INSERT INTO bulei_nodes(id,parent_id,depth,label,work_id,ord,doc_count) VALUES(?,?,?,?,?,?,?)`)
	insBD, _ := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO bulei_docs(node_id,doc_id,juan_no) VALUES(?,?,?)`)
	usedDocs := map[int64]bool{}
	for _, n := range meta.Bulei {
		set := nodeDocs[n.ID]
		insBN.ExecContext(ctx, n.ID, n.ParentID, n.Depth, n.Label, nullStr(n.WorkID), n.Order, len(set))
		if n.WorkID != "" || len(children[n.ID]) == 0 {
			for did, jh := range set {
				insBD.ExecContext(ctx, n.ID, did, jh)
				usedDocs[did] = true
			}
		}
	}
	insBN.Close()
	insBD.Close()

	// Collect unlinked documents into a supplemental node so tree browsing covers 100% XML files.
	unlinked := []int64{}
	for _, s := range summaries {
		if !usedDocs[s.id] {
			unlinked = append(unlinked, s.id)
		}
	}
	if len(unlinked) > 0 {
		maxID := int64(0)
		tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM bulei_nodes`).Scan(&maxID)
		suppID := maxID + 1
		tx.ExecContext(ctx, `INSERT INTO bulei_nodes(id,parent_id,depth,label,work_id,ord,doc_count) VALUES(?,0,0,'補遺（部類樹外文獻）',NULL,99999,?)`, suppID, len(unlinked))
		insBD2, _ := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO bulei_docs(node_id,doc_id,juan_no) VALUES(?,?,0)`)
		for _, did := range unlinked {
			insBD2.ExecContext(ctx, suppID, did)
		}
		insBD2.Close()
	}

	// Gaiji reference table.
	insG, _ := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO gaiji(ref,char,composition,pua) VALUES(?,?,?,?)`)
	for ref, ch := range meta.Gaiji {
		comp := ""
		if ch == "" {
			comp = ch
		}
		insG.ExecContext(ctx, ref, ch, comp, "")
	}
	insG.Close()

	return tx.Commit()
}

func summariesIdxUpdate(summaries []docSummary, docID int64, cat string) {
	for i := range summaries {
		if summaries[i].id == docID {
			summaries[i].category = cat
			summaries[i].cats = []string{cat}
			return
		}
	}
}

func firstNonEmptyStr(vals ...string) string {
	for _, s := range vals {
		if s != "" {
			return s
		}
	}
	return ""
}
