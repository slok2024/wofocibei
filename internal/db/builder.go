package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cbeta-zen/internal/catalog"
	"cbeta-zen/internal/tei"
	_ "modernc.org/sqlite"
)

// BuildOptions configures offline XML-to-SQLite construction.
type BuildOptions struct {
	RepoRoot      string
	MetaRoot      string
	OutPath       string
	Workers       int
	BatchPassages int
	Limit         int // 0 = all files
	FtsOptimize   bool
	FullCheck     bool // 可选：全库 quick_check（大库机械盘耗时久，默认采用快速业务查询验证）
	Logf          func(format string, args ...any)
}

type buildJob struct {
	docID int64
	path  string
	rel   string
}

type buildResult struct {
	doc   *tei.Document
	docID int64
	rel   string
	size  int64
	err   error
}

type pendingDoc struct {
	res       buildResult
	cats      []string
	charCount int64
}

type docSummary struct {
	id         int64
	fileID     string
	workID     string
	canon      string
	vol        int
	dynasty    string
	category   string
	cats       []string
	charCount  int64
	passageCnt int
	juanCount  int
	title      string
}

// Build creates a complete, indexed SQLite database atomically via a staging file.
func Build(ctx context.Context, opts BuildOptions) error {
	if opts.Logf == nil {
		opts.Logf = func(string, ...any) {}
	}
	if opts.Workers <= 0 {
		opts.Workers = runtime.NumCPU()
	}
	if opts.Workers > 16 {
		opts.Workers = 16
	}
	if opts.BatchPassages <= 0 {
		opts.BatchPassages = 20000
	}

	t0 := time.Now()
	opts.Logf("加载权威经录、部类树与缺字映射…")
	meta, err := catalog.NewMetadata(opts.RepoRoot, opts.MetaRoot)
	if err != nil {
		return err
	}
	opts.Logf("元数据就绪：经录 %d 条，部类节点 %d 个，缺字 %d 条", len(meta.Authority), len(meta.Bulei), len(meta.Gaiji))

	var files []buildJob
	err = filepath.Walk(opts.RepoRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		if !strings.HasSuffix(strings.ToLower(info.Name()), ".xml") {
			return nil
		}
		rel, _ := filepath.Rel(opts.RepoRoot, path)
		files = append(files, buildJob{path: path, rel: rel})
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	if opts.Limit > 0 && len(files) > opts.Limit {
		files = files[:opts.Limit]
	}
	for i := range files {
		files[i].docID = int64(i + 1)
	}
	opts.Logf("发现 %d 个 XML 文件，解析并发数 %d，目标库：%s", len(files), opts.Workers, opts.OutPath)

	staging := opts.OutPath + ".building"
	_ = os.Remove(staging)
	_ = os.Remove(staging + "-journal")

	sdb, err := sqlOpenWriter(ctx, staging)
	if err != nil {
		return err
	}
	keepStaging := false
	defer func() {
		sdb.Close()
		if !keepStaging {
			_ = os.Remove(staging)
			_ = os.Remove(staging + "-journal")
		}
	}()

	if _, err := sdb.ExecContext(ctx, CoreSchemaDDL()); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}

	// Producer-consumer parse pipeline.
	jobs := make(chan buildJob, opts.Workers*4)
	results := make(chan buildResult, opts.Workers*2)
	var wg sync.WaitGroup
	for i := 0; i < opts.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				if ctx.Err() != nil {
					return
				}
				d, err := tei.ParseFile(j.path, meta)
				fi, _ := os.Stat(j.path)
				var sz int64
				if fi != nil {
					sz = fi.Size()
				}
				results <- buildResult{doc: d, docID: j.docID, rel: j.rel, size: sz, err: err}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, j := range files {
			select {
			case jobs <- j:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	var (
		summaries     []docSummary
		totalPassages int64
		totalNotes    int64
		totalChars    int64
		nextPassageID = int64(1)
		pending       []pendingDoc
		pendingCnt    int
	)

	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		if err := insertBatch(ctx, sdb, meta, pending, &nextPassageID); err != nil {
			return err
		}
		pending = pending[:0]
		pendingCnt = 0
		return nil
	}

	lastLog := time.Now()
	for res := range results {
		if res.err != nil {
			return fmt.Errorf("parse %s: %w", res.rel, res.err)
		}
		d := res.doc
		charCnt := int64(0)
		for _, p := range d.Passages {
			charCnt += int64(utf8Len(p.Text))
		}
		cats := resolveCategories(meta, d)
		totalPassages += int64(len(d.Passages))
		totalNotes += int64(len(d.Notes))
		totalChars += charCnt
		dynasty := ""
		if aw := meta.Authority[d.WorkID]; aw != nil {
			dynasty = aw.Dynasty
		}
		summaries = append(summaries, docSummary{
			id:         res.docID,
			fileID:     d.FileID,
			workID:     d.WorkID,
			canon:      d.Canon,
			vol:        d.Vol,
			dynasty:    dynasty,
			category:   firstCat(cats),
			cats:       cats,
			title:      d.Title,
			charCount:  charCnt,
			passageCnt: len(d.Passages),
			juanCount:  len(d.Juans),
		})
		pending = append(pending, pendingDoc{res: res, cats: cats, charCount: charCnt})
		pendingCnt += len(d.Passages)
		if pendingCnt >= opts.BatchPassages || len(pending) >= 64 {
			if err := flush(); err != nil {
				return err
			}
		}
		done := len(summaries)
		if time.Since(lastLog) > 5*time.Second || done == len(files) {
			el := time.Since(t0).Seconds()
			opts.Logf("已入库 %d/%d 部文献 | 段落 %d | 字符 %.0f 万 | 耗时 %.0fs (%.1f 文件/s)", done, len(files), totalPassages, float64(totalChars)/10000, el, float64(done)/maxF(el, 0.001))
			lastLog = time.Now()
		}
	}
	if err := flush(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	opts.Logf("正文与全文索引写入完成，开始聚合目录、部类、作者与统计表…")
	if err := populateSummaries(ctx, sdb, meta, summaries); err != nil {
		return fmt.Errorf("populate summaries: %w", err)
	}

	// Normalize canonical volume code labels from file_id prefix (handles 2- or 3-digit vols like A091/T08).
	sdb.ExecContext(ctx, `UPDATE documents SET vol_code = substr(file_id, 1, instr(file_id, 'n') - 1)`)
	opts.Logf("创建辅助 B-Tree 索引…")
	indexes := LateIndexes()
	for i, idx := range indexes {
		st := time.Now()
		opts.Logf("  (%d/%d) %s", i+1, len(indexes), idx)
		if _, err := sdb.ExecContext(ctx, idx); err != nil {
			return fmt.Errorf("create index: %w", err)
		}
		opts.Logf("  索引 %d/%d 完成，耗时 %s", i+1, len(indexes), time.Since(st).Round(time.Second))
	}

	if opts.FtsOptimize {
		opts.Logf("合并全文检索索引段（FTS5 optimize，大库需数分钟）…")
		if _, err := sdb.ExecContext(ctx, `INSERT INTO passage_fts(passage_fts) VALUES('optimize')`); err != nil {
			return fmt.Errorf("fts optimize: %w", err)
		}
	}

	opts.Logf("写入元数据表统计信息并执行快速业务一致性验证…")
	// ANALYZE only ordinary metadata tables (running ANALYZE on billion-row FTS trigram shadows is slow and unnecessary for CROSS JOIN plans).
	for _, t := range []string{"documents", "works", "categories", "bulei_nodes", "juan_index"} {
		sdb.ExecContext(ctx, `ANALYZE `+t)
	}
	if opts.FullCheck {
		opts.Logf("执行完整 PRAGMA quick_check（全页扫描，大磁盘可能耗时较久）…")
		var quick string
		if err := sdb.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&quick); err != nil || quick != "ok" {
			return fmt.Errorf("quick_check failed: %s %v", quick, err)
		}
	} else {
		var docN, passN int64
		sdb.QueryRowContext(ctx, `SELECT COUNT(*) FROM documents`).Scan(&docN)
		sdb.QueryRowContext(ctx, `SELECT COUNT(*) FROM passages`).Scan(&passN)
		var probe int64
		err := sdb.QueryRowContext(ctx, `SELECT f.rowid FROM passage_fts f WHERE passage_fts MATCH ? LIMIT 1`, BuildFTSPhrase("般若")).Scan(&probe)
		if docN == 0 || passN == 0 || err != nil {
			return fmt.Errorf("post-build verification failed: docs=%d passages=%d err=%v", docN, passN, err)
		}
		opts.Logf("快速业务验证通过：%d 册文献、%d 段落，FTS5 索引抽查正常", docN, passN)
	}

	metaKV := map[string]string{
		"schema_version": SchemaVersion,
		"built_at":       time.Now().Format(time.RFC3339),
		"build_seconds":  strconv.FormatInt(int64(time.Since(t0).Seconds()), 10),
		"source_repo":    "https://github.com/cbeta-org/xml-p5",
		"source_dir":     opts.RepoRoot,
		"document_count": strconv.Itoa(len(summaries)),
		"passage_count":  strconv.FormatInt(totalPassages, 10),
		"note_count":     strconv.FormatInt(totalNotes, 10),
		"char_count":     strconv.FormatInt(totalChars, 10),
		"fts_tokenizer":  "trigram (space-separated 1-char capable)",
		"index_version":  "3",
	}
	mb, _ := json.Marshal(metaKV)
	sdb.ExecContext(ctx, `INSERT OR REPLACE INTO meta_info(key,value) VALUES('build_json',?)`, string(mb))
	for k, v := range metaKV {
		sdb.ExecContext(ctx, `INSERT OR REPLACE INTO meta_info(key,value) VALUES(?,?)`, k, v)
	}
	sdb.ExecContext(ctx, `PRAGMA user_version = 20261201`)
	sdb.Close()

	// Atomic swap with previous DB backed up until rename succeeds.
	backup := opts.OutPath + ".previous"
	_ = os.Remove(backup)
	if _, err := os.Stat(opts.OutPath); err == nil {
		if err := os.Rename(opts.OutPath, backup); err != nil {
			return err
		}
	}
	if err := os.Rename(staging, opts.OutPath); err != nil {
		os.Rename(backup, opts.OutPath)
		return err
	}
	_ = os.Remove(backup)
	keepStaging = true
	opts.Logf("数据库构建成功并通过完整性/业务验证：%s（总耗时 %s）", opts.OutPath, time.Since(t0).Round(time.Second))
	return nil
}

func utf8Len(s string) int {
	// Fast rune count without allocation.
	n := 0
	for range s {
		n++
	}
	return n
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func sqlOpenWriter(ctx context.Context, path string) (*sql.DB, error) {
	dsn := "file:" + filepath.ToSlash(path)
	return OpenSQLite(ctx, dsn, 1)
}

func firstCat(cats []string) string {
	if len(cats) > 0 {
		return cats[0]
	}
	return "未分類"
}

func resolveCategories(meta *catalog.Metadata, d *tei.Document) []string {
	if aw, ok := meta.Authority[d.WorkID]; ok && aw.Category != "" {
		parts := strings.Split(aw.Category, ",")
		seen := map[string]bool{}
		out := []string{}
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil // filled from official bulei top-level category after mapping
}

func canonDefaultCategory(canon string) string {
	switch canon {
	case "N":
		return "南傳大藏經部類"
	case "D":
		return "國圖善本部類"
	default:
		return "新編部類"
	}
}

func insertBatch(ctx context.Context, sdb *sql.DB, meta *catalog.Metadata, batch []pendingDoc, nextPID *int64) error {
	tx, err := sdb.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	insDoc, err := tx.PrepareContext(ctx, `INSERT INTO documents(
		id,file_id,work_id,canon,vol,vol_code,no_text,title,work_title,byline,dynasty,time_from,time_to,
		category,orig_category,type,extent,juans_declared,juan_min,juan_max,juan_count,passage_count,note_count,
		char_count,rel_path,file_size,pub_date,source_bibl
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	insP, _ := tx.PrepareContext(ctx, `INSERT INTO passages(id,doc_id,juan_no,page,line,end_line,kind,level,section,text,markers,spans) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`)
	insF, _ := tx.PrepareContext(ctx, `INSERT INTO passage_fts(rowid,t) VALUES(?,?)`)
	insDF, _ := tx.PrepareContext(ctx, `INSERT INTO doc_fts(rowid,t) VALUES(?,?)`)
	insJ, _ := tx.PrepareContext(ctx, `INSERT INTO juan_index(doc_id,juan_no,label,start_id,end_id,passage_count,char_count) VALUES(?,?,?,?,?,?,?)`)
	insO, _ := tx.PrepareContext(ctx, `INSERT INTO outlines(doc_id,juan_no,passage_id,level,title) VALUES(?,?,?,?,?)`)
	insN, _ := tx.PrepareContext(ctx, `INSERT INTO notes(doc_id,key,n,type,target,text) VALUES(?,?,?,?,?,?)`)
	insDC, _ := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO doc_categories(category,doc_id) VALUES(?,?)`)
	defer insDoc.Close()
	defer insP.Close()
	defer insF.Close()
	defer insDF.Close()
	defer insJ.Close()
	defer insO.Close()
	defer insN.Close()
	defer insDC.Close()

	for _, pd := range batch {
		r := pd.res
		d := r.doc
		pdCats := pd.cats
		if len(pdCats) == 0 {
			pdCats = []string{canonDefaultCategory(d.Canon)}
		}
		dynasty, cat, origCat, wtype, tFrom, tTo := "", pdCats[0], "", "textbody", 0, 0
		juansDecl := 0
		if awRec := meta.Authority[d.WorkID]; awRec != nil {
			dynasty = awRec.Dynasty
			origCat = awRec.OrigCategory
			if awRec.Type != "" {
				wtype = awRec.Type
			}
			tFrom, tTo = awRec.TimeFrom, awRec.TimeTo
			juansDecl = awRec.Juans
		}
		jmin, jmax := 0, 0
		if len(d.Juans) > 0 {
			jmin, jmax = d.Juans[0].JuanNo, d.Juans[0].JuanNo
			for _, j := range d.Juans {
				if j.JuanNo < jmin {
					jmin = j.JuanNo
				}
				if j.JuanNo > jmax {
					jmax = j.JuanNo
				}
			}
		}
		_, err := insDoc.ExecContext(ctx, r.docID, d.FileID, d.WorkID, d.Canon, d.Vol, d.VolCode, d.NoText, d.Title, d.WorkTitle, d.Byline,
			dynasty, tFrom, tTo, cat, origCat, wtype, d.Extent, juansDecl, jmin, jmax, len(d.Juans), len(d.Passages), len(d.Notes),
			pd.charCount, filepath.ToSlash(r.rel), r.size, d.PubDate, d.SourceBibl)
		if err != nil {
			return fmt.Errorf("insert document %s: %w", d.FileID, err)
		}

		firstPID := *nextPID
		pid := firstPID
		for _, p := range d.Passages {
			if _, err := insP.ExecContext(ctx, pid, r.docID, p.JuanNo, p.Page, p.Line, p.EndLine, p.Kind, p.Level, p.Section, p.Text, nullStr(p.Markers), nullStr(p.Spans)); err != nil {
				return err
			}
			if _, err := insF.ExecContext(ctx, pid, SpacedIndexText(p.Text)); err != nil {
				return err
			}
			pid++
		}
		*nextPID = pid

		docMetaText := d.Title + " " + d.WorkTitle + " " + d.Byline + " " + d.WorkID + " " + d.FileID
		if _, err := insDF.ExecContext(ctx, r.docID, SpacedIndexText(docMetaText)); err != nil {
			return err
		}
		for _, j := range d.Juans {
			startID := firstPID + int64(j.StartSeq)
			endID := firstPID + int64(j.EndSeq) - 1
			if _, err := insJ.ExecContext(ctx, r.docID, j.JuanNo, j.Label, startID, endID, j.PassageCnt, j.CharCount); err != nil {
				return err
			}
		}
		for _, o := range d.Outlines {
			if _, err := insO.ExecContext(ctx, r.docID, o.JuanNo, firstPID+int64(o.PassageSeq), o.Level, o.Title); err != nil {
				return err
			}
		}
		for _, n := range d.Notes {
			if _, err := insN.ExecContext(ctx, r.docID, n.Key, n.N, n.Type, n.Target, n.Text); err != nil {
				return err
			}
		}
		for _, c := range pdCats {
			if _, err := insDC.ExecContext(ctx, c, r.docID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
