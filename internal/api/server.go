package api

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cbeta-zen/internal/catalog"
	"cbeta-zen/internal/db"
	"cbeta-zen/internal/webui"
)

// Config is persisted alongside the executable.
type Config struct {
	DBPath           string `json:"db_path"`
	Host             string `json:"host"`
	Port             int    `json:"port"`
	MaxOpenConns     int    `json:"max_open_conns"`
	QueryConcurrency int    `json:"query_concurrency"`
	CacheMB          int    `json:"cache_mb"`
	TimeoutSec       int    `json:"timeout_sec"`
	RepoRoot         string `json:"repo_root"`
	MetaRoot         string `json:"meta_root"`
}

// Server provides REST APIs, native dialogs, concurrency control and static frontend hosting.
type Server struct {
	mu           sync.RWMutex
	db           *db.DB
	cfg          Config
	cfgPath      string
	exeDir       string
	lm           *ListenerManager
	listenerHost string
	listenerPort int

	semMu sync.RWMutex
	sem   chan struct{}

	activeQ    atomic.Int64
	totalQ     atomic.Int64
	totalDurNS atomic.Int64

	started    time.Time
	lastBeatNS atomic.Int64
	byeNS      atomic.Int64
	sawBeat    atomic.Bool
	shutdownFn func()
	desktop    bool
	bm         *BuildManager
}

func NewServer(cfg Config, cfgPath string, desktop bool) *Server {
	cfg = normalizeConfig(cfg)
	exePath, _ := os.Executable()
	s := &Server{
		cfg:     cfg,
		cfgPath: cfgPath,
		exeDir:  filepath.Dir(exePath),
		started: time.Now(),
		sem:     make(chan struct{}, cfg.QueryConcurrency),
		desktop: desktop,
		bm:      NewBuildManager(),
	}
	return s
}

func normalizeConfig(c Config) Config {
	if c.MaxOpenConns < 1 {
		c.MaxOpenConns = 12
	}
	if c.MaxOpenConns > 128 {
		c.MaxOpenConns = 128
	}
	if c.QueryConcurrency < 1 {
		c.QueryConcurrency = 4
	}
	if c.QueryConcurrency > 64 {
		c.QueryConcurrency = 64
	}
	if c.CacheMB < 8 {
		c.CacheMB = 64
	}
	if c.CacheMB > 4096 {
		c.CacheMB = 4096
	}
	if c.TimeoutSec < 3 {
		c.TimeoutSec = 35
	}
	if c.TimeoutSec > 300 {
		c.TimeoutSec = 300
	}
	if c.Host == "" {
		c.Host = "0.0.0.0"
	}
	if c.Port == 0 {
		c.Port = 18680
	}
	return c
}

func (s *Server) LoadConfigFromDisk() {
	b, err := os.ReadFile(s.cfgPath)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var loaded Config
	if json.Unmarshal(b, &loaded) == nil {
		s.cfg = normalizeConfig(loaded)
		s.semMu.Lock()
		s.sem = make(chan struct{}, s.cfg.QueryConcurrency)
		s.semMu.Unlock()
	}
}

func (s *Server) SaveConfig() error {
	s.mu.RLock()
	cfg := s.cfg
	exeDir := s.exeDir
	s.mu.RUnlock()
	// Persist relative paths for portable folder copies; runtime keeps absolute paths.
	cfg.DBPath = ToPortablePath(exeDir, cfg.DBPath)
	cfg.RepoRoot = ToPortablePath(exeDir, cfg.RepoRoot)
	cfg.MetaRoot = ToPortablePath(exeDir, cfg.MetaRoot)
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.cfgPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return err
	}
	_ = os.Remove(s.cfgPath)
	return os.Rename(tmp, s.cfgPath)
}

func (s *Server) SetExeDir(dir string) {
	s.mu.Lock()
	s.exeDir = dir
	s.mu.Unlock()
}

func (s *Server) SetListenerManager(lm *ListenerManager) {
	s.mu.Lock()
	s.lm = lm
	s.mu.Unlock()
}

// OpenInitialDatabase opens CLI-specified DB or auto-discovers by priority: exe 同目录 > 配置相对路径 > 上级目录.
func (s *Server) OpenInitialDatabase(ctx context.Context, cliDB string) error {
	if strings.TrimSpace(cliDB) != "" {
		p := ResolveRelToExe(s.exeDir, cliDB)
		return s.OpenDatabase(ctx, p, 0, 0)
	}
	s.mu.RLock()
	cfgDB := s.cfg.DBPath
	exeDir := s.exeDir
	s.mu.RUnlock()
	cands := CandidateDatabasePaths(exeDir, cfgDB)
	var lastErr error
	for _, c := range cands {
		if err := s.OpenDatabase(ctx, c, 0, 0); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return errors.New("未在同目录或上级目录找到佛经数据库，请在设置中选择 .db 文件")
}

func (s *Server) Config() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Server) SetInitialDB(p string) {
	s.mu.Lock()
	s.cfg.DBPath = p
	s.mu.Unlock()
}

func (s *Server) SetPort(p int) {
	s.mu.Lock()
	s.cfg.Port = p
	s.mu.Unlock()
}

func (s *Server) SetShutdownFunc(fn func()) { s.shutdownFn = fn }

func (s *Server) CloseCurrentDB() {
	s.mu.Lock()
	d := s.db
	s.db = nil
	s.mu.Unlock()
	if d != nil {
		d.Close()
	}
}

// OpenDatabase opens a new DB before atomically replacing the current handle.
func (s *Server) OpenDatabase(ctx context.Context, path string, maxOpen, cacheKB int) error {
	s.mu.RLock()
	exeDir := s.exeDir
	s.mu.RUnlock()
	path = ResolveRelToExe(exeDir, path)
	if maxOpen <= 0 {
		s.mu.RLock()
		maxOpen = s.cfg.MaxOpenConns
		cacheKB = s.cfg.CacheMB * 1024
		s.mu.RUnlock()
	}
	if cacheKB <= 0 {
		cacheKB = 64 * 1024
	}
	nd, err := db.OpenReader(ctx, path, maxOpen, cacheKB)
	if err != nil {
		return err
	}
	s.mu.Lock()
	old := s.db
	s.db = nd
	s.cfg.DBPath = nd.Path
	s.mu.Unlock()
	s.SaveConfig()

	if old != nil {
		// Allow in-flight queries on the old handle a grace window to finish.
		time.AfterFunc(5*time.Second, func() { old.Close() })
	}
	return nil
}

func (s *Server) getDB() *db.DB {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.db
}

func (s *Server) ShutdownIfIdle() {
	if !s.desktop {
		return
	}
	now := time.Now().UnixNano()
	saw := s.sawBeat.Load()
	if !saw {
		return
	}
	last := s.lastBeatNS.Load()
	bye := s.byeNS.Load()
	// Explicit page close beacon -> 20s grace; heartbeat silence -> 180s fallback (background timer throttling safe).
	if bye > 0 && now-bye > int64(20*time.Second) && now-last > int64(20*time.Second) {
		if s.shutdownFn != nil {
			s.shutdownFn()
		}
		return
	}
	if last > 0 && now-last > int64(180*time.Second) {
		if s.shutdownFn != nil {
			s.shutdownFn()
		}
	}
}

// Routes builds the HTTP handler tree.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	loc := func(fn http.HandlerFunc) http.HandlerFunc { return s.localOnly(fn) }

	// Public LAN-safe endpoints (heartbeat only for local desktop auto-lifecycle).
	mux.HandleFunc("GET /api/health", s.hHealth)
	mux.HandleFunc("POST /api/heartbeat", loc(s.hHeartbeat))
	mux.HandleFunc("POST /api/bye", loc(s.hBye))
	mux.HandleFunc("GET /api/status", s.hStatus)
	mux.HandleFunc("POST /api/convert", s.hConvert)

	// Local-only management endpoints (safe when listening on 0.0.0.0 for LAN sharing).
	mux.HandleFunc("POST /api/shutdown", loc(s.hShutdown))
	mux.HandleFunc("GET /api/config", loc(s.hGetConfig))
	mux.HandleFunc("POST /api/config", loc(s.hSetConfig))
	mux.HandleFunc("POST /api/db/open", loc(s.hDBOpen))
	mux.HandleFunc("GET /api/db/discover", loc(s.hDBDiscover))
	mux.HandleFunc("POST /api/dialog/pick-db", loc(s.hPickDB))
	mux.HandleFunc("POST /api/dialog/pick-dir", loc(s.hPickDir))
	mux.HandleFunc("POST /api/build/start", loc(s.hBuildStart))
	mux.HandleFunc("GET /api/build/status", loc(s.hBuildStatus))
	mux.HandleFunc("POST /api/build/cancel", loc(s.hBuildCancel))
	mux.HandleFunc("POST /api/listen/apply", loc(s.hListenApply))
	mux.HandleFunc("POST /api/open-browser", loc(s.hOpenBrowser))

	// DB query endpoints wrapped by configurable concurrency limiter.
	qh := func(fn http.HandlerFunc) http.HandlerFunc { return s.withQueryLimit(fn) }
	mux.HandleFunc("GET /api/overview", qh(s.hOverview))
	mux.HandleFunc("GET /api/canons", qh(s.hCanons))
	mux.HandleFunc("GET /api/volumes", qh(s.hVolumes))
	mux.HandleFunc("GET /api/categories", qh(s.hCategories))
	mux.HandleFunc("GET /api/documents", qh(s.hDocuments))
	mux.HandleFunc("GET /api/document", qh(s.hDocumentDetail))
	mux.HandleFunc("GET /api/bulei/tree", qh(s.hBuleiTree))
	mux.HandleFunc("GET /api/bulei/docs", qh(s.hBuleiDocs))
	mux.HandleFunc("GET /api/passages", qh(s.hPassages))
	mux.HandleFunc("GET /api/search", qh(s.hSearch))
	mux.HandleFunc("GET /api/notes", qh(s.hNotes))
	mux.HandleFunc("GET /api/locate", qh(s.hLocate))
	mux.HandleFunc("GET /api/random", qh(s.hRandom))
	mux.HandleFunc("GET /api/export/document.txt", s.hExportDoc)
	mux.HandleFunc("GET /api/export/search.csv", s.hExportSearch)

	// Embedded static frontend.
	sub, err := fs.Sub(webui.FS, "static")
	if err != nil {
		panic(err)
	}
	mux.Handle("/", s.staticHandler(sub))

	return s.securityHeaders(mux)
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) staticHandler(sub fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		b, err := fs.ReadFile(sub, p)
		if err != nil {
			// SPA fallback
			b, _ = fs.ReadFile(sub, "index.html")
			p = "index.html"
		}
		switch filepath.Ext(p) {
		case ".html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
		case ".css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			w.Header().Set("Cache-Control", "max-age=60")
		case ".js":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "max-age=60")
		case ".svg":
			w.Header().Set("Content-Type", "image/svg+xml")
		}
		w.Write(b)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]any{"error": err.Error()})
}

func decodeJSON(r *http.Request, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, dst)
}

func (s *Server) localOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackRequest(r) {
			writeErr(w, http.StatusForbidden, errors.New("为保护服务器安全，局域网客户端仅开放检索与阅读；切换数据库、修改端口或关闭服务等管理操作请在服务器本机执行。"))
			return
		}
		next(w, r)
	}
}

func (s *Server) withQueryLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d := s.getDB()
		if d == nil {
			writeErr(w, http.StatusServiceUnavailable, errors.New("尚未加载佛经数据库，请点击右上角「数据库与设置」选择本地数据库文件"))
			return
		}
		s.semMu.RLock()
		sem := s.sem
		s.semMu.RUnlock()

		ctx := r.Context()
		s.mu.RLock()
		to := s.cfg.TimeoutSec
		s.mu.RUnlock()
		ctx, cancel := context.WithTimeout(ctx, time.Duration(to)*time.Second)
		defer cancel()

		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			writeErr(w, http.StatusGatewayTimeout, errors.New("等待查询并发许可超时"))
			return
		}
		defer func() { <-sem }()

		s.activeQ.Add(1)
		start := time.Now()
		r = r.WithContext(ctx)
		defer func() {
			s.activeQ.Add(-1)
			s.totalQ.Add(1)
			s.totalDurNS.Add(int64(time.Since(start)))
		}()
		next(w, r)
	}
}

func langOf(r *http.Request) string {
	if r.URL.Query().Get("lang") == "s" {
		return "s"
	}
	return "t"
}

func atoiDefault(s string, def int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}
func atoi64Default(s string, def int64) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return def
	}
	return n
}

// ---- Lifecycle / Config ----

func (s *Server) hHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "db_loaded": s.getDB() != nil})
}

func (s *Server) hHeartbeat(w http.ResponseWriter, r *http.Request) {
	s.lastBeatNS.Store(time.Now().UnixNano())
	s.byeNS.Store(0)
	s.sawBeat.Store(true)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) hBye(w http.ResponseWriter, r *http.Request) {
	s.byeNS.Store(time.Now().UnixNano())
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) hShutdown(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "message": "服务正在安全关闭"})
	if s.shutdownFn != nil {
		go func() {
			time.Sleep(400 * time.Millisecond)
			s.shutdownFn()
		}()
	}
}

func (s *Server) hStatus(w http.ResponseWriter, r *http.Request) {
	isLocal := isLoopbackRequest(r)
	s.mu.RLock()
	cfg := s.cfg
	d := s.db
	host, port := s.listenerHost, s.listenerPort
	s.mu.RUnlock()
	if host == "" {
		host = cfg.Host
	}
	if port == 0 {
		port = cfg.Port
	}
	var total, avgMS, active int64
	total = s.totalQ.Load()
	active = s.activeQ.Load()
	if total > 0 {
		avgMS = s.totalDurNS.Load() / total / int64(time.Millisecond)
	}
	var dbSize int64
	if d != nil {
		if st, err := os.Stat(d.Path); err == nil {
			dbSize = st.Size()
		}
	}
	netInfo := s.networkInfoLocked(host, port)
	dispCfg := cfg
	if !isLocal {
		// Do not disclose server filesystem paths or build logs to LAN visitors.
		dispCfg.DBPath = ""
		dispCfg.RepoRoot = ""
		dispCfg.MetaRoot = ""
	}
	var buildInfo any = map[string]any{"restricted": !isLocal, "running": s.bm.Status()["running"]}
	if isLocal {
		buildInfo = s.bm.Status()
	}
	writeJSON(w, 200, map[string]any{
		"ok":                true,
		"config":            dispCfg,
		"network":           netInfo,
		"is_local":          isLocal,
		"db_loaded":         d != nil,
		"db_size":           dbSize,
		"active_queries":    active,
		"total_queries":     total,
		"avg_latency_ms":    avgMS,
		"uptime_sec":        int64(time.Since(s.started).Seconds()),
		"query_concurrency": cfg.QueryConcurrency,
		"max_open_conns":    cfg.MaxOpenConns,
		"build":             buildInfo,
	})
}

func (s *Server) hListenApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Host string `json:"host"`
		Port int    `json:"port"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	if body.Port < 1 || body.Port > 65535 {
		writeErr(w, 400, errors.New("端口范围应为 1–65535"))
		return
	}
	s.mu.RLock()
	lm := s.lm
	s.mu.RUnlock()
	if lm == nil {
		writeErr(w, 500, errors.New("监听管理器未初始化"))
		return
	}
	info, err := lm.Apply(body.Host, body.Port, false)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "network": info})
}

func (s *Server) hOpenBrowser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"` // browser | app
	}
	decodeJSON(r, &body)
	s.mu.RLock()
	host, port := s.listenerHost, s.listenerPort
	if port == 0 {
		port = s.cfg.Port
	}
	if host == "" {
		host = s.cfg.Host
	}
	s.mu.RUnlock()
	target := localDisplayURL(host, port)
	if !safeOpenBrowserTarget(target) {
		writeErr(w, 500, errors.New("无效的本地访问地址"))
		return
	}
	if err := OpenLocalBrowser(target, body.Mode); err != nil {
		writeErr(w, 500, fmt.Errorf("打开本地浏览器失败：%w", err))
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "url": target})
}

func (s *Server) hGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	exeDir := s.exeDir
	cfg.DBPath = ResolveRelToExe(exeDir, cfg.DBPath)
	repo, meta := DiscoverRepoAndMeta(exeDir, cfg.RepoRoot, cfg.MetaRoot)
	cfg.RepoRoot = repo
	cfg.MetaRoot = meta
	writeJSON(w, 200, cfg)
}

func (s *Server) hSetConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DBPath           *string `json:"db_path"`
		MaxOpenConns     *int    `json:"max_open_conns"`
		QueryConcurrency *int    `json:"query_concurrency"`
		CacheMB          *int    `json:"cache_mb"`
		TimeoutSec       *int    `json:"timeout_sec"`
		RepoRoot         *string `json:"repo_root"`
		MetaRoot         *string `json:"meta_root"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	s.mu.Lock()
	oldCfg := s.cfg
	if body.MaxOpenConns != nil {
		s.cfg.MaxOpenConns = *body.MaxOpenConns
	}
	if body.QueryConcurrency != nil {
		s.cfg.QueryConcurrency = *body.QueryConcurrency
	}
	if body.CacheMB != nil {
		s.cfg.CacheMB = *body.CacheMB
	}
	if body.TimeoutSec != nil {
		s.cfg.TimeoutSec = *body.TimeoutSec
	}
	if body.RepoRoot != nil {
		s.cfg.RepoRoot = *body.RepoRoot
	}
	if body.MetaRoot != nil {
		s.cfg.MetaRoot = *body.MetaRoot
	}
	s.cfg = normalizeConfig(s.cfg)
	newCfg := s.cfg
	d := s.db
	s.mu.Unlock()

	// Apply live without dropping active work.
	if body.QueryConcurrency != nil || body.MaxOpenConns != nil {
		s.semMu.Lock()
		s.sem = make(chan struct{}, newCfg.QueryConcurrency)
		s.semMu.Unlock()
	}
	if d != nil && body.MaxOpenConns != nil {
		d.SetConcurrency(newCfg.MaxOpenConns)
	}

	cacheChanged := body.CacheMB != nil && newCfg.CacheMB != oldCfg.CacheMB
	if body.DBPath != nil && strings.TrimSpace(*body.DBPath) != "" && strings.TrimSpace(*body.DBPath) != oldCfg.DBPath {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := s.OpenDatabase(ctx, strings.TrimSpace(*body.DBPath), newCfg.MaxOpenConns, newCfg.CacheMB*1024); err != nil {
			writeErr(w, 400, err)
			return
		}
	} else if cacheChanged && d != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := s.OpenDatabase(ctx, d.Path, newCfg.MaxOpenConns, newCfg.CacheMB*1024); err != nil {
			writeErr(w, 400, err)
			return
		}
	}
	s.SaveConfig()
	writeJSON(w, 200, map[string]any{"ok": true, "config": s.Config()})
}

func (s *Server) hDBOpen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path    string `json:"path"`
		MaxOpen int    `json:"max_open"`
		CacheKB int    `json:"cache_kb"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	if strings.TrimSpace(body.Path) == "" {
		writeErr(w, 400, errors.New("请填写数据库文件路径"))
		return
	}
	if err := s.OpenDatabase(r.Context(), strings.TrimSpace(body.Path), body.MaxOpen, body.CacheKB); err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": s.Config().DBPath})
}

func (s *Server) hDBDiscover(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	dirs := []string{s.exeDir, filepath.Dir(s.exeDir)}
	if cfg.MetaRoot != "" {
		dirs = append(dirs, ResolveRelToExe(s.exeDir, cfg.MetaRoot))
	}
	if cfg.DBPath != "" {
		dirs = append(dirs, filepath.Dir(cfg.DBPath))
	}
	if exe, err := os.Executable(); err == nil {
		d := filepath.Dir(exe)
		dirs = append(dirs, d, filepath.Dir(d))
	}
	seenDir := map[string]bool{}
	seenFile := map[string]bool{}
	var out []map[string]any
	addFile := func(p string) {
		ext := strings.ToLower(filepath.Ext(p))
		if ext != ".db" && ext != ".sqlite" && ext != ".sqlite3" {
			return
		}
		if strings.HasSuffix(p, ".building") {
			return
		}
		abs, _ := filepath.Abs(p)
		if seenFile[abs] {
			return
		}
		st, err := os.Stat(abs)
		if err != nil || st.IsDir() || st.Size() < 4096 {
			return
		}
		seenFile[abs] = true
		out = append(out, map[string]any{"path": abs, "size": st.Size(), "modified": st.ModTime().Format("2006-01-02 15:04")})
	}
	for _, dir := range dirs {
		abs, _ := filepath.Abs(dir)
		if seenDir[abs] {
			continue
		}
		seenDir[abs] = true
		entries, err := os.ReadDir(abs)
		if err != nil {
			continue
		}
		for _, e := range entries {
			p := filepath.Join(abs, e.Name())
			if e.IsDir() {
				// one level subdirectories (CBETA-Zen etc.)
				subs, _ := os.ReadDir(p)
				for _, se := range subs {
					if !se.IsDir() {
						addFile(filepath.Join(p, se.Name()))
					}
				}
			} else {
				addFile(p)
			}
		}
	}
	writeJSON(w, 200, map[string]any{"items": out, "current": cfg.DBPath})
}

func (s *Server) hPickDB(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	dir := cfg.MetaRoot
	if cfg.DBPath != "" {
		dir = filepath.Dir(cfg.DBPath)
	}
	p, err := nativePickDB(dir)
	if err != nil {
		writeErr(w, 500, fmt.Errorf("打开系统文件对话框失败：%w", err))
		return
	}
	writeJSON(w, 200, map[string]any{"path": p, "cancelled": p == ""})
}

func (s *Server) hPickDir(w http.ResponseWriter, r *http.Request) {
	var body struct {
		InitialDir string `json:"initial_dir"`
	}
	decodeJSON(r, &body)
	p, err := nativePickDir(body.InitialDir)
	if err != nil {
		writeErr(w, 500, fmt.Errorf("打开目录选择对话框失败：%w", err))
		return
	}
	writeJSON(w, 200, map[string]any{"path": p, "cancelled": p == ""})
}

func (s *Server) hBuildStart(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	var body struct {
		RepoRoot string `json:"repo_root"`
		MetaRoot string `json:"meta_root"`
		OutPath  string `json:"out_path"`
		Workers  int    `json:"workers"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	dRepo, dMeta := DiscoverRepoAndMeta(s.exeDir, cfg.RepoRoot, cfg.MetaRoot)
	if body.RepoRoot == "" {
		body.RepoRoot = dRepo
	} else {
		body.RepoRoot = ResolveRelToExe(s.exeDir, body.RepoRoot)
	}
	if body.MetaRoot == "" {
		body.MetaRoot = dMeta
	} else {
		body.MetaRoot = ResolveRelToExe(s.exeDir, body.MetaRoot)
	}
	if body.RepoRoot == "" {
		writeErr(w, 400, errors.New("未找到 xml-p5 源码目录，请填写或浏览选择 xml-p5 路径"))
		return
	}
	if body.OutPath == "" {
		if d := s.getDB(); d != nil {
			body.OutPath = d.Path
		} else {
			body.OutPath = filepath.Join(s.exeDir, "cbeta-zen.db")
		}
	} else {
		body.OutPath = ResolveRelToExe(s.exeDir, body.OutPath)
	}
	if body.Workers <= 0 {
		body.Workers = runtime.NumCPU()
	}
	err := s.bm.Start(db.BuildOptions{
		RepoRoot:      body.RepoRoot,
		MetaRoot:      body.MetaRoot,
		OutPath:       body.OutPath,
		Workers:       body.Workers,
		BatchPassages: 20000,
		FtsOptimize:   false,
	})
	if err != nil {
		writeErr(w, 409, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) hBuildStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.bm.Status())
}

func (s *Server) hBuildCancel(w http.ResponseWriter, r *http.Request) {
	s.bm.Cancel()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) hConvert(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
		Dir  string `json:"dir"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	runes := []rune(body.Text)
	if len(runes) > 200000 {
		runes = runes[:200000]
	}
	out := string(runes)
	if body.Dir == "s2t" {
		out = catalog.ToTraditional(out)
	} else {
		out = catalog.ToSimplified(out)
	}
	writeJSON(w, 200, map[string]any{"text": out})
}

// ---- Data queries ----

func (s *Server) hOverview(w http.ResponseWriter, r *http.Request) {
	v, err := s.getDB().Overview(r.Context())
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) hCanons(w http.ResponseWriter, r *http.Request) {
	v, err := s.getDB().Canons(r.Context(), langOf(r))
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) hVolumes(w http.ResponseWriter, r *http.Request) {
	v, err := s.getDB().Volumes(r.Context(), r.URL.Query().Get("canon"), langOf(r))
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) hCategories(w http.ResponseWriter, r *http.Request) {
	v, err := s.getDB().Categories(r.Context(), langOf(r))
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) hDocuments(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := db.DocumentListParams{
		Canon:    q.Get("canon"),
		Vol:      q.Get("vol"),
		Category: q.Get("category"),
		WorkID:   q.Get("work_id"),
		Dynasty:  q.Get("dynasty"),
		Q:        q.Get("q"),
		Page:     atoiDefault(q.Get("page"), 1),
		PageSize: atoiDefault(q.Get("page_size"), 50),
		Lang:     langOf(r),
	}
	v, err := s.getDB().ListDocuments(r.Context(), p)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) hDocumentDetail(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeErr(w, 400, errors.New("缺少 id 参数"))
		return
	}
	v, err := s.getDB().DocumentDetail(r.Context(), id, langOf(r))
	if err != nil {
		writeErr(w, 404, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) hBuleiTree(w http.ResponseWriter, r *http.Request) {
	pid := atoi64Default(r.URL.Query().Get("parent_id"), 0)
	v, err := s.getDB().BuleiChildren(r.Context(), pid, langOf(r))
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) hBuleiDocs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	v, err := s.getDB().BuleiDocs(r.Context(), atoi64Default(q.Get("node_id"), 0), atoiDefault(q.Get("page"), 1), atoiDefault(q.Get("page_size"), 50), langOf(r))
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) hPassages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	juanNo := atoiDefault(q.Get("juan_no"), -1)
	p := db.ReadParams{
		DocID:     atoi64Default(q.Get("doc_id"), 0),
		FileID:    q.Get("file_id"),
		JuanNo:    juanNo,
		AllJuans:  q.Get("all_juans") == "1",
		StartID:   atoi64Default(q.Get("start_id"), 0),
		AfterID:   atoi64Default(q.Get("after_id"), 0),
		BeforeID:  atoi64Default(q.Get("before_id"), 0),
		Limit:     atoiDefault(q.Get("limit"), 80),
		Lang:      langOf(r),
		WithNotes: q.Get("notes") != "0",
	}
	v, err := s.getDB().ReadPassages(r.Context(), p)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) searchParamsFromQuery(r *http.Request) db.SearchParams {
	q := r.URL.Query()
	return db.SearchParams{
		Q:         q.Get("q"),
		Scope:     q.Get("scope"),
		Mode:      q.Get("mode"),
		Canon:     q.Get("canon"),
		Category:  q.Get("category"),
		WorkID:    q.Get("work_id"),
		DocID:     atoi64Default(q.Get("doc_id"), 0),
		FileID:    q.Get("file_id"),
		Dynasty:   q.Get("dynasty"),
		FromYear:  atoiDefault(q.Get("from_year"), 0),
		ToYear:    atoiDefault(q.Get("to_year"), 0),
		BodyOnly:  q.Get("body_only") == "1",
		Cursor:    atoi64Default(q.Get("cursor"), 0),
		Dir:       q.Get("dir"),
		Limit:     atoiDefault(q.Get("limit"), 30),
		Lang:      langOf(r),
		S2T:       q.Get("s2t") == "1",
		WantCount: q.Get("count") == "1",
	}
}

func (s *Server) hSearch(w http.ResponseWriter, r *http.Request) {
	v, err := s.getDB().Search(r.Context(), s.searchParamsFromQuery(r))
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) hNotes(w http.ResponseWriter, r *http.Request) {
	docID := atoi64Default(r.URL.Query().Get("doc_id"), 0)
	keys := strings.Split(r.URL.Query().Get("keys"), ",")
	v, err := s.getDB().NotesForKeys(r.Context(), docID, keys, langOf(r))
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) hLocate(w http.ResponseWriter, r *http.Request) {
	v, err := s.getDB().Locate(r.Context(), r.URL.Query().Get("ref"), langOf(r))
	if err != nil {
		writeErr(w, 404, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) hRandom(w http.ResponseWriter, r *http.Request) {
	v, err := s.getDB().RandomQuote(r.Context(), langOf(r), r.URL.Query().Get("canon"))
	if err != nil {
		writeErr(w, 404, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) hExportDoc(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("id")
	if id == "" {
		writeErr(w, 400, errors.New("缺少 id"))
		return
	}
	d := s.getDB()
	det, err := d.DocumentDetail(r.Context(), id, langOf(r))
	if err != nil {
		writeErr(w, 404, err)
		return
	}
	docMap := det["document"].(map[string]any)
	docID := docMap["id"].(int64)
	title := docMap["title"].(string)
	fid := docMap["file_id"].(string)
	filename := url.PathEscape(fid + "_" + title + ".txt")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+filename)
	w.Write([]byte("\ufeff" + title + "\n" + fmt.Sprint(docMap["byline"]) + "\n文献编号：" + fid + "（CBETA 电子佛典，仅供非商业使用）\n\n"))

	var lastID int64
	lang := langOf(r)
	showLine := q.Get("line_refs") == "1"
	for {
		rows, err := d.SQL.QueryContext(r.Context(), `SELECT id,line,page,kind,text FROM passages WHERE doc_id=? AND id>? AND kind<>'meta' ORDER BY id LIMIT 1000`, docID, lastID)
		if err != nil {
			return
		}
		type item struct {
			id         int64
			line, page sql.NullString
			kind, text string
		}
		var batch []item
		for rows.Next() {
			var it item
			if rows.Scan(&it.id, &it.line, &it.page, &it.kind, &it.text) == nil {
				lastID = it.id
				batch = append(batch, it)
			}
		}
		rows.Close()
		if len(batch) == 0 {
			break
		}
		for _, it := range batch {
			txt := it.text
			if lang == "s" {
				txt = catalog.ToSimplified(txt)
			}
			prefix := ""
			if showLine && it.line.Valid && it.line.String != "" {
				prefix = "[" + it.line.String + "] "
			}
			io.WriteString(w, prefix+txt+"\n\n")
		}
		if len(batch) < 1000 {
			break
		}
	}
}

func (s *Server) hExportSearch(w http.ResponseWriter, r *http.Request) {
	d := s.getDB()
	p := s.searchParamsFromQuery(r)
	p.Limit = 100
	p.Cursor = 0
	filename := url.PathEscape("CBETA检索_" + p.Q + ".csv")
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+filename)
	w.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(w)
	cw.Write([]string{"序号", "经名", "经号", "文件号", "部类", "卷次", "行号", "行首引用", "命中摘要"})

	n := 0
	for page := 0; page < 50 && n < 5000; page++ {
		res, err := d.Search(r.Context(), p)
		if err != nil {
			break
		}
		b, _ := json.Marshal(res["items"])
		var arr []map[string]any
		if json.Unmarshal(b, &arr) != nil {
			break
		}
		for _, m := range arr {
			n++
			cw.Write([]string{
				strconv.Itoa(n), strVal(m["doc_title"]), strVal(m["work_id"]), strVal(m["file_id"]),
				strVal(m["category"]), strVal(m["juan_no"]), strVal(m["line"]), strVal(m["ref"]), strVal(m["snippet"]),
			})
		}
		cw.Flush()
		if len(arr) == 0 {
			break
		}
		nc, ok := res["next_cursor"]
		if !ok || nc == nil {
			break
		}
		ncID := atoi64Default(fmt.Sprint(nc), 0)
		if ncID == 0 || ncID == p.Cursor {
			break
		}
		p.Cursor = ncID
	}
	cw.Flush()
}

func strVal(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
