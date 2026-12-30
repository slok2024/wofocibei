package api

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ResolveRelToExe resolves a relative path stored in config.json against the executable directory.
func ResolveRelToExe(exeDir, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if filepath.IsAbs(p) || filepath.VolumeName(p) != "" {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(exeDir, p))
}

// ToPortablePath converts an absolute path to a path relative to exeDir whenever possible,
// so config.json can be copied together with the folder to another machine.
func ToPortablePath(exeDir, abs string) string {
	if strings.TrimSpace(abs) == "" {
		return ""
	}
	full := ResolveRelToExe(exeDir, abs)
	a, err1 := filepath.Abs(full)
	e, err2 := filepath.Abs(exeDir)
	if err1 != nil || err2 != nil {
		return full
	}
	if filepath.VolumeName(a) != filepath.VolumeName(e) {
		return a
	}
	rel, err := filepath.Rel(e, a)
	if err != nil {
		return a
	}
	up := 0
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == ".." {
			up++
		}
	}
	if up > 3 {
		return a
	}
	return rel
}

func isDBFileName(name string) bool {
	low := strings.ToLower(name)
	if strings.HasSuffix(low, ".building") || strings.HasSuffix(low, ".building.tmp") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(low))
	return ext == ".db" || ext == ".sqlite" || ext == ".sqlite3"
}

func listDirDBs(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type item struct {
		path string
		size int64
		prio int
	}
	var list []item
	for _, e := range entries {
		if e.IsDir() || !isDBFileName(e.Name()) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		st, err := e.Info()
		if err != nil || st.Size() < 4096 {
			continue
		}
		prio := 2
		if strings.EqualFold(e.Name(), "cbeta-zen.db") {
			prio = 0
		} else if strings.Contains(strings.ToLower(e.Name()), "cbeta") {
			prio = 1
		}
		list = append(list, item{path: p, size: st.Size(), prio: prio})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].prio != list[j].prio {
			return list[i].prio < list[j].prio
		}
		return list[i].size > list[j].size
	})
	out := make([]string, len(list))
	for i, it := range list {
		out[i] = it.path
	}
	return out
}

// CandidateDatabasePaths returns ordered DB candidates for initial startup.
// Priority: exe 同目录 > 配置 db_path（相对路径相对 exe 解析）> exe 上级目录 / data 子目录 > 工作目录.
func CandidateDatabasePaths(exeDir, cfgDBPath string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p == "" {
			return
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return
		}
		key := strings.ToLower(abs)
		if seen[key] {
			return
		}
		if st, err := os.Stat(abs); err != nil || st.IsDir() {
			return
		}
		seen[key] = true
		out = append(out, abs)
	}

	// 1. Same directory as exe (highest automatic priority for portable copies).
	for _, p := range listDirDBs(exeDir) {
		add(p)
	}
	// 2. Configured db_path (relative paths resolved relative to exeDir).
	if cfgDBPath != "" {
		add(ResolveRelToExe(exeDir, cfgDBPath))
	}
	// 3. Parent directory and data subdirectory beside exe.
	parent := filepath.Dir(exeDir)
	for _, p := range listDirDBs(parent) {
		add(p)
	}
	for _, p := range listDirDBs(filepath.Join(exeDir, "data")) {
		add(p)
	}
	// 4. Current working directory fallback.
	if wd, err := os.Getwd(); err == nil {
		for _, p := range listDirDBs(wd) {
			add(p)
		}
	}
	return out
}

// DiscoverRepoAndMeta locates xml-p5 and metadata root near exeDir without hardcoding drive letters.
func DiscoverRepoAndMeta(exeDir, cfgRepo, cfgMeta string) (string, string) {
	repo := ResolveRelToExe(exeDir, cfgRepo)
	if repo != "" {
		if st, err := os.Stat(filepath.Join(repo, "canons.json")); err == nil && !st.IsDir() {
			return repo, resolveMeta(exeDir, cfgMeta, repo)
		}
	}
	candidatesRepo := []string{
		filepath.Join(exeDir, "xml-p5"),
		filepath.Join(filepath.Dir(exeDir), "xml-p5"),
		filepath.Join(exeDir, "..", "xml-p5"),
	}
	for _, c := range candidatesRepo {
		abs := filepath.Clean(c)
		if st, err := os.Stat(filepath.Join(abs, "canons.json")); err == nil && !st.IsDir() {
			return abs, resolveMeta(exeDir, cfgMeta, abs)
		}
	}
	return "", resolveMeta(exeDir, cfgMeta, "")
}

func resolveMeta(exeDir, cfgMeta, repo string) string {
	candidates := []string{}
	if cfgMeta != "" {
		candidates = append(candidates, ResolveRelToExe(exeDir, cfgMeta))
	}
	if repo != "" {
		candidates = append(candidates, filepath.Dir(repo))
	}
	candidates = append(candidates, exeDir, filepath.Dir(exeDir))
	for _, c := range candidates {
		if c == "" {
			continue
		}
		// Metadata root should contain Authority-Databases or catalog-data.
		if _, err := os.Stat(filepath.Join(c, "Authority-Databases")); err == nil {
			return c
		}
		if _, err := os.Stat(filepath.Join(c, "catalog-data")); err == nil {
			return c
		}
	}
	return exeDir
}
