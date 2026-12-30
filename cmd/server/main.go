package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"cbeta-zen/internal/api"
)

func main() {
	exePath, _ := os.Executable()
	exeDir := filepath.Dir(exePath)
	defaultCfgPath := filepath.Join(exeDir, "config.json")

	var (
		cfgFile     = flag.String("config", defaultCfgPath, "配置文件路径（数据库路径优先自动寻找 exe 同目录）")
		dbFlag      = flag.String("db", "", "指定初始 SQLite 数据库路径（最高优先级）")
		hostFlag    = flag.String("host", "", "监听地址：0.0.0.0 局域网可访问（默认）或 127.0.0.1 仅本机")
		portFlag    = flag.Int("port", 0, "监听端口（默认读取配置，首次默认 18680）")
		concFlag    = flag.Int("concurrency", 0, "查询并发数（覆盖配置文件）")
		maxOpenFlag = flag.Int("max-open", 0, "SQLite 连接池上限")
		openFlag    = flag.String("open", "app", "启动后打开方式：app（独立应用窗口）| browser（系统默认浏览器）| none（不自动打开）")
		noBrowser   = flag.Bool("no-browser", false, "不自动打开浏览器（等同 -open=none）")
		desktop     = flag.Bool("desktop", true, "桌面模式：本机应用窗口关闭且无心跳后自动退出")
		repoFlag    = flag.String("repo", "", "xml-p5 源码目录（默认自动寻找同目录/上级目录的 xml-p5）")
		metaFlag    = flag.String("meta", "", "元数据根目录（含 Authority-Databases 与 catalog-data）")
	)
	flag.Parse()

	explicit := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { explicit[f.Name] = true })

	cfg := api.Config{}
	if b, err := os.ReadFile(*cfgFile); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	if cfg.Host == "" {
		cfg.Host = "0.0.0.0"
	}
	if explicit["host"] {
		cfg.Host = *hostFlag
	}
	if cfg.Port == 0 {
		cfg.Port = 18680
	}
	if explicit["port"] {
		cfg.Port = *portFlag
	}
	if *concFlag > 0 {
		cfg.QueryConcurrency = *concFlag
	}
	if *maxOpenFlag > 0 {
		cfg.MaxOpenConns = *maxOpenFlag
	}
	if *repoFlag != "" {
		cfg.RepoRoot = *repoFlag
	}
	if *metaFlag != "" {
		cfg.MetaRoot = *metaFlag
	}
	if *noBrowser {
		*openFlag = "none"
	}

	log.SetFlags(log.Ltime)
	if lf, err := os.OpenFile(filepath.Join(exeDir, "server.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
		defer lf.Close()
		log.SetOutput(io.MultiWriter(os.Stderr, lf))
	}

	// Single-instance convenience: when not given explicit host/port overrides, reuse an already-running local instance.
	if !explicit["port"] && !explicit["host"] && *openFlag != "none" {
		probeURL := fmt.Sprintf("http://127.0.0.1:%d/api/health", cfg.Port)
		client := &http.Client{Timeout: 700 * time.Millisecond}
		if resp, err := client.Get(probeURL); err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if resp.StatusCode == 200 {
				var h struct {
					OK bool `json:"ok"`
				}
				if json.Unmarshal(body, &h) == nil && h.OK {
					log.Printf("检测到本机已有 CBETA-Zen 服务运行于 %s，直接打开界面", probeURL)
					target := fmt.Sprintf("http://127.0.0.1:%d", cfg.Port)
					_ = api.OpenLocalBrowser(target, *openFlag)
					return
				}
			}
		}
	}

	srv := api.NewServer(cfg, *cfgFile, *desktop)
	srv.SetExeDir(exeDir)

	// Auto-discover database: -db flag > exe 同目录 > 配置相对路径 > 上级目录，绝不写死盘符。
	ctxInit, cancelInit := context.WithTimeout(context.Background(), 40*time.Second)
	if err := srv.OpenInitialDatabase(ctxInit, *dbFlag); err != nil {
		log.Printf("初始数据库未自动载入（可在界面「数据库与设置」中选择本地 .db 文件）：%v", err)
	} else {
		log.Printf("已加载数据库：%s", srv.Config().DBPath)
	}
	cancelInit()

	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	lm := api.NewListenerManager(srv, srv.Routes())
	srv.SetListenerManager(lm)

	// Bind configured host/port; on initial startup if port occupied try next few ports.
	if _, err := lm.Apply(cfg.Host, cfg.Port, true); err != nil {
		log.Fatal("无法启动监听：", err)
	}
	curHost, actualPort := lm.Current()

	var closeOnce sync.Once
	shutdown := func() {
		closeOnce.Do(func() {
			log.Println("正在安全关闭服务…")
			lm.ShutdownAll()
			srv.CloseCurrentDB()
			stop()
		})
	}
	srv.SetShutdownFunc(shutdown)

	go func() {
		<-rootCtx.Done()
		shutdown()
	}()
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-rootCtx.Done():
				return
			case <-t.C:
				srv.ShutdownIfIdle()
			}
		}
	}()

	// Compute URLs for log & browser opening.
	statusURLs := networkURLs(curHost, actualPort)
	log.Printf("CBETA-Zen 禅境佛经后端已启动（监听 %s:%d）：本机 %s", curHost, actualPort, statusURLs.local)
	if len(statusURLs.lan) > 0 {
		log.Printf("局域网访问地址：%v", statusURLs.lan)
	} else {
		log.Printf("提示：当前仅监听本机回环地址，局域网设备无法访问；如需局域网共享请将监听地址设为 0.0.0.0")
	}

	if *openFlag != "none" {
		go func() {
			time.Sleep(500 * time.Millisecond)
			if err := api.OpenLocalBrowser(statusURLs.local, *openFlag); err != nil {
				log.Printf("自动打开浏览器失败：%v（请手动访问 %s）", err, statusURLs.local)
			}
		}()
	}

	// Block until graceful shutdown is triggered (signal, /api/shutdown, or desktop idle exit).
	<-rootCtx.Done()
	shutdown()
	log.Println("服务已退出")
}

type netURLs struct {
	local string
	lan   []string
}

func networkURLs(host string, port int) netURLs {
	u := netURLs{local: fmt.Sprintf("http://127.0.0.1:%d", port)}
	if host == "127.0.0.1" || host == "localhost" {
		return u
	}
	if host != "" && host != "0.0.0.0" && host != "::" {
		u.lan = append(u.lan, fmt.Sprintf("http://%s:%d", host, port))
	}
	// Simple discovery of local IPv4 for startup log.
	if ifs, err := netInterfaces(); err == nil {
		for _, ip := range ifs {
			u.lan = appendUnique(u.lan, fmt.Sprintf("http://%s:%d", ip, port))
		}
	}
	return u
}
