package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"cbeta-zen/internal/db"
)

func main() {
	var (
		repo      = flag.String("repo", `F:\佛经\xml-p5`, "xml-p5 仓库根目录")
		metaRoot  = flag.String("meta", `F:\佛经`, "元数据根目录（含 Authority-Databases 与 catalog-data）")
		out       = flag.String("out", `F:\佛经\cbeta-zen.db`, "输出 SQLite 数据库路径")
		workers   = flag.Int("workers", runtime.NumCPU(), "并行解析 worker 数")
		batch     = flag.Int("batch", 20000, "每个事务写入的最大段落数")
		limit     = flag.Int("limit", 0, "仅导入前 N 个文件（测试用，0 为全量）")
		optimize  = flag.Bool("fts-optimize", true, "导入后执行 FTS5 索引段合并")
		fullCheck = flag.Bool("full-check", false, "执行完整 quick_check（大库较慢）")
	)
	flag.Parse()

	log.SetFlags(log.Ltime)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	repoDir, metaDir, outFile := resolveBuildPaths(*repo, *metaRoot, *out)
	start := time.Now()
	err := db.Build(ctx, db.BuildOptions{
		RepoRoot:      repoDir,
		MetaRoot:      metaDir,
		OutPath:       outFile,
		Workers:       *workers,
		BatchPassages: *batch,
		Limit:         *limit,
		FtsOptimize:   *optimize,
		FullCheck:     *fullCheck,
		Logf:          func(format string, args ...any) { log.Printf(format, args...) },
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "构建失败：", err)
		os.Exit(1)
	}
	log.Printf("全部完成，耗时 %s", time.Since(start).Round(time.Second))
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func resolveBuildPaths(repoFlag, metaFlag, outFlag string) (string, string, string) {
	exeDir := "."
	if ex, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(ex)
	}
	cwd, _ := os.Getwd()
	bases := []string{cwd, exeDir, filepath.Dir(exeDir), filepath.Dir(cwd)}

	repo := repoFlag
	if repo == "" {
		for _, b := range bases {
			for _, sub := range []string{"xml-p5", filepath.Join("..", "xml-p5")} {
				cand := filepath.Clean(filepath.Join(b, sub))
				if fileExists(filepath.Join(cand, "canons.json")) {
					repo = cand
					break
				}
			}
			if repo != "" {
				break
			}
		}
	}
	meta := metaFlag
	if meta == "" {
		for _, b := range bases {
			cands := []string{filepath.Join(b, "metadata"), b, filepath.Dir(b)}
			if repo != "" {
				cands = append([]string{filepath.Dir(repo)}, cands...)
			}
			for _, c := range cands {
				if st, err := os.Stat(filepath.Join(c, "catalog-data")); err == nil && st.IsDir() {
					meta = c
					break
				}
				if st, err := os.Stat(filepath.Join(c, "Authority-Databases")); err == nil && st.IsDir() {
					meta = c
					break
				}
			}
			if meta != "" {
				break
			}
		}
	}
	out := outFlag
	if out == "" {
		out = filepath.Join(cwd, "cbeta-zen.db")
	}
	return repo, meta, out
}
