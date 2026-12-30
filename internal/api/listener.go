package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ListenerManager manages the live HTTP listener so host/port can be changed at runtime
// without killing the process, and safely keeps the old listener if a new bind fails.
type ListenerManager struct {
	mu      sync.Mutex
	srv     *Server
	handler http.Handler

	ln     net.Listener
	active *http.Server
	host   string
	port   int
}

func NewListenerManager(s *Server, handler http.Handler) *ListenerManager {
	return &ListenerManager{srv: s, handler: handler}
}

func normalizeHost(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "0.0.0.0", nil
	}
	if strings.ContainsAny(host, " \t\r\n/\\?#") {
		return "", errors.New("监听地址格式不正确（应为 0.0.0.0、127.0.0.1 或具体 IP）")
	}
	if host == "localhost" {
		return "127.0.0.1", nil
	}
	if ip := net.ParseIP(host); ip != nil {
		return host, nil
	}
	return "", errors.New("监听地址必须是有效的 IP（局域网用 0.0.0.0，仅本机用 127.0.0.1）")
}

// Apply binds a new listener first, then switches traffic and gracefully shuts down the old listener.
// allowFallback: on initial startup, if port is busy try next ports (up to +20); on GUI changes keep false to report conflicts.
func (m *ListenerManager) Apply(host string, port int, allowFallback bool) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	h, err := normalizeHost(host)
	if err != nil {
		return nil, err
	}
	if port < 0 || port > 65535 {
		return nil, errors.New("端口范围应为 1–65535（0 表示随机分配）")
	}

	var ln net.Listener
	actualPort := port
	tryCount := 1
	if allowFallback {
		tryCount = 21
	}
	for i := 0; i < tryCount; i++ {
		p := port
		if port != 0 {
			p = port + i
			if p > 65535 {
				break
			}
		}
		ln, err = net.Listen("tcp", net.JoinHostPort(h, strconv.Itoa(p)))
		if err == nil {
			actualPort = p
			break
		}
	}
	if ln == nil {
		return nil, fmt.Errorf("端口 %d 无法绑定（可能被其他程序占用或需要管理员权限）：%v", port, err)
	}
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
		actualPort = tcpAddr.Port
	}

	newSrv := &http.Server{
		Handler:           m.handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		if err := newSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			log.Printf("HTTP 监听服务结束：%v", err)
		}
	}()

	oldSrv, oldLn := m.active, m.ln
	m.ln, m.active, m.host, m.port = ln, newSrv, h, actualPort

	// Update config and persist portable paths.
	m.srv.mu.Lock()
	m.srv.cfg.Host = h
	m.srv.cfg.Port = actualPort
	m.srv.mu.Unlock()
	m.srv.SaveConfig()

	if oldLn != nil {
		_ = oldLn.Close()
	}
	if oldSrv != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = oldSrv.Shutdown(ctx)
		}()
	}

	m.srv.mu.Lock()
	m.srv.listenerHost = h
	m.srv.listenerPort = actualPort
	m.srv.mu.Unlock()

	info := m.srv.networkInfoLocked(h, actualPort)
	return info, nil
}

func (m *ListenerManager) ShutdownAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ln != nil {
		_ = m.ln.Close()
		m.ln = nil
	}
	if m.active != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		_ = m.active.Shutdown(ctx)
		cancel()
		m.active = nil
	}
}

func (m *ListenerManager) Current() (string, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.host, m.port
}

// networkInfoLocked computes local and LAN URLs for a bound host/port.
func (s *Server) networkInfoLocked(host string, port int) map[string]any {
	if host == "" {
		host = s.cfg.Host
	}
	if port == 0 {
		port = s.cfg.Port
	}
	localURL := localDisplayURL(host, port)
	lanURLs := []string{}
	ip := net.ParseIP(host)
	isLoopbackOnly := ip != nil && ip.IsLoopback()

	if !isLoopbackOnly {
		// Enumerate non-loopback IPv4 addresses for LAN sharing links.
		seen := map[string]bool{}
		if addrs, err := net.InterfaceAddrs(); err == nil {
			for _, a := range addrs {
				ipNet, ok := a.(*net.IPNet)
				if !ok || ipNet.IP.IsLoopback() {
					continue
				}
				v4 := ipNet.IP.To4()
				if v4 == nil {
					continue
				}
				// If bound to a specific non-wildcard IP, only list that one.
				if ip != nil && !ip.IsUnspecified() && !ip.Equal(v4) {
					continue
				}
				str := v4.String()
				if !seen[str] {
					seen[str] = true
					lanURLs = append(lanURLs, "http://"+net.JoinHostPort(str, strconv.Itoa(port)))
				}
			}
		}
		if host != "" && host != "0.0.0.0" && host != "::" {
			u := "http://" + net.JoinHostPort(host, strconv.Itoa(port))
			if !containsStr(lanURLs, u) {
				lanURLs = append([]string{u}, lanURLs...)
			}
		}
	}
	return map[string]any{
		"host":          host,
		"port":          port,
		"bound_addr":    net.JoinHostPort(host, strconv.Itoa(port)),
		"local_url":     localURL,
		"lan_urls":      lanURLs,
		"lan_enabled":   len(lanURLs) > 0 && !isLoopbackOnly,
		"lan_only_hint": isLoopbackOnly,
	}
}

func localDisplayURL(host string, port int) string {
	ip := net.ParseIP(host)
	if host == "" || host == "0.0.0.0" || host == "::" || (ip != nil && ip.IsLoopback()) {
		return "http://127.0.0.1:" + strconv.Itoa(port)
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func containsStr(a []string, target string) bool {
	for _, x := range a {
		if x == target {
			return true
		}
	}
	return false
}

func isLoopbackRequest(r *http.Request) bool {
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip != nil {
		return ip.IsLoopback()
	}
	return host == "localhost"
}

func safeOpenBrowserTarget(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
