/* ==========================================================================
   卍境 · CBETA 电子佛藏 — 前端应用逻辑（纯原生 JS，零外部依赖）
   ========================================================================== */
'use strict';

const $ = (id) => document.getElementById(id);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

const store = {
  get(key, fallback) {
    try {
      const v = localStorage.getItem(key);
      return v === null ? fallback : JSON.parse(v);
    } catch (_) { return fallback; }
  },
  set(key, val) {
    try { localStorage.setItem(key, JSON.stringify(val)); } catch (_) {}
  }
};

const state = {
  lang: store.get('cz_lang', 's'),
  theme: store.get('cz_theme', 'dark'),
  sound: store.get('cz_sound', false),
  nav: 'home',
  canons: [],
  categories: [],
  dbLoaded: false,
  isLocal: true,
  heroScope: 'text',
  overviewLoaded: false,
  currentQuote: null,
  search: {
    scope: 'text', mode: 'phrase',
    selectedCanons: new Set(), dynasty: '',
    cursors: [0], pageIndex: 0, lastQ: ''
  },
  lib: {
    tab: 'canon', canon: '', vol: '', category: '', page: 1, pageSize: 48,
    buleiNode: 0, buleiPage: 1, buleiLabels: [], catPage: 1, catPageSize: 36
  },
  reader: {
    detail: null, docId: 0, currentJuan: null, nextJuan: null, prevJuan: null,
    passages: [], notes: {}, hl: '', loading: false, vertical: store.get('cz_vert', false),
    continuous: false, continuousBusy: false, rfont: store.get('cz_rfont', 21),
    noteFilter: 'all', rtab: 'juan', lastBeforeId: 0, showLineRef: store.get('cz_lineref', false)
  },
  bmTab: 'marks',
  serverConfig: null,
  lastBuildRunning: false
};

// ---------- Utilities ----------
function esc(s) {
  if (s === null || s === undefined) return '';
  return String(s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
}

function safeMarkHtml(html) {
  // Defense in depth: only allow <mark> and </mark> tags (server already HTML-escaped text).
  return String(html || '').replace(/<(?!\/?mark\b)[^>]*>/gi, '');
}

function fmtNum(n) {
  n = Number(n || 0);
  return n.toLocaleString('zh-CN');
}
function fmtCompact(n) {
  n = Number(n || 0);
  if (n >= 1e8) return (n / 1e8).toFixed(2) + '亿';
  if (n >= 1e6) return (n / 1e4).toFixed(1) + '万';
  return n.toLocaleString('zh-CN');
}
function fmtBytes(b) {
  b = Number(b || 0);
  if (b >= 1 << 30) return (b / (1 << 30)).toFixed(2) + ' GB';
  if (b >= 1 << 20) return (b / (1 << 20)).toFixed(1) + ' MB';
  return (b / 1024).toFixed(1) + ' KB';
}
function fmtDur(sec) {
  sec = Number(sec || 0);
  if (sec < 60) return sec + ' 秒';
  if (sec < 3600) return Math.floor(sec / 60) + ' 分 ' + (sec % 60) + ' 秒';
  return Math.floor(sec / 3600) + ' 时 ' + Math.floor((sec % 3600) / 60) + ' 分';
}

let loadingDepth = 0;
function showLoading(text) {
  loadingDepth++;
  if (text) $('loading-text').textContent = text;
  $('loading-overlay').classList.remove('hidden');
}
function hideLoading() {
  loadingDepth = Math.max(0, loadingDepth - 1);
  if (loadingDepth === 0) $('loading-overlay').classList.add('hidden');
}

function toast(msg, kind = 'ok', ms = 3400) {
  const el = document.createElement('div');
  el.className = 'toast ' + (kind === 'error' ? 'error' : kind === 'ok' ? 'ok' : '');
  const sp = document.createElement('span');
  sp.textContent = msg;
  el.appendChild(sp);
  $('toast-root').appendChild(el);
  setTimeout(() => {
    el.style.opacity = '0';
    el.style.transition = 'opacity .3s';
    setTimeout(() => el.remove(), 320);
  }, ms);
}

async function api(path, options = {}) {
  const opts = Object.assign({ headers: {} }, options);
  const u = new URL(path, window.location.origin);
  if (!u.searchParams.has('lang')) u.searchParams.set('lang', state.lang);
  opts.headers = Object.assign({ 'Content-Type': 'application/json' }, opts.headers || {});
  const res = await fetch(u.toString(), opts);
  let data = null;
  const ct = res.headers.get('content-type') || '';
  if (ct.includes('application/json')) data = await res.json();
  else data = { text: await res.text() };
  if (!res.ok) {
    throw new Error((data && data.error) ? data.error : `HTTP ${res.status}`);
  }
  return data;
}

// ---------- Zen Sound Synthesis (磬 / 木鱼) ----------
let audioCtx = null;
function ensureAudio() {
  if (!audioCtx) {
    const AC = window.AudioContext || window.webkitAudioContext;
    if (AC) audioCtx = new AC();
  }
  if (audioCtx && audioCtx.state === 'suspended') audioCtx.resume();
}
function playBell() {
  if (!state.sound) return;
  ensureAudio();
  if (!audioCtx) return;
  const t = audioCtx.currentTime;
  const partials = [523.25, 1046.5, 1568, 2093, 2785];
  const gains = [0.16, 0.08, 0.04, 0.02, 0.012];
  partials.forEach((f, i) => {
    const o = audioCtx.createOscillator();
    const g = audioCtx.createGain();
    o.type = 'sine';
    o.frequency.setValueAtTime(f, t);
    g.gain.setValueAtTime(0.0001, t);
    g.gain.exponentialRampToValueAtTime(gains[i], t + 0.012);
    g.gain.exponentialRampToValueAtTime(0.0001, t + 3.4 - i * 0.45);
    o.connect(g).connect(audioCtx.destination);
    o.start(t); o.stop(t + 3.6);
  });
}
function playWoodFish() {
  if (!state.sound) return;
  ensureAudio();
  if (!audioCtx) return;
  const t = audioCtx.currentTime;
  const o = audioCtx.createOscillator();
  const g = audioCtx.createGain();
  o.type = 'triangle';
  o.frequency.setValueAtTime(420, t);
  o.frequency.exponentialRampToValueAtTime(180, t + 0.08);
  g.gain.setValueAtTime(0.22, t);
  g.gain.exponentialRampToValueAtTime(0.001, t + 0.22);
  o.connect(g).connect(audioCtx.destination);
  o.start(t); o.stop(t + 0.25);
}

// ---------- Decorative Generators ----------
function buildMandalaSVG() {
  const svg = $('hero-mandala-svg');
  if (!svg) return;
  let inner = `<circle cx="300" cy="300" r="290" fill="none" stroke="currentColor" stroke-width="0.8"/>
  <circle cx="300" cy="300" r="272" fill="none" stroke="currentColor" stroke-width="1.2" stroke-dasharray="2 7"/>
  <circle cx="300" cy="300" r="238" fill="none" stroke="currentColor" stroke-width="0.7"/>
  <circle cx="300" cy="300" r="196" fill="none" stroke="currentColor" stroke-width="1" stroke-dasharray="10 6"/>
  <circle cx="300" cy="300" r="150" fill="none" stroke="currentColor" stroke-width="0.8"/>`;
  for (let i = 0; i < 24; i++) {
    const a = (i * 15 * Math.PI) / 180;
    const r1 = 238, r2 = 272;
    const x1 = 300 + Math.cos(a) * r1, y1 = 300 + Math.sin(a) * r1;
    const x2 = 300 + Math.cos(a) * r2, y2 = 300 + Math.sin(a) * r2;
    inner += `<line x1="${x1.toFixed(1)}" y1="${y1.toFixed(1)}" x2="${x2.toFixed(1)}" y2="${y2.toFixed(1)}" stroke="currentColor" stroke-width="1"/>`;
    const deg = i * 15;
    inner += `<g transform="rotate(${deg} 300 300)"><path d="M300 64 C286 88 286 104 300 118 C314 104 314 88 300 64Z" fill="none" stroke="currentColor" stroke-width="0.8"/></g>`;
  }
  for (let i = 0; i < 8; i++) {
    inner += `<g transform="rotate(${i * 45} 300 300)"><line x1="300" y1="150" x2="300" y2="190" stroke="currentColor" stroke-width="2"/></g>`;
  }
  svg.innerHTML = inner;
}

function initDustCanvas() {
  const canvas = $('dust-canvas');
  const ctx = canvas.getContext('2d');
  let w = 0, h = 0;
  const parts = Array.from({ length: 48 }, () => ({
    x: Math.random(), y: Math.random(), r: 0.7 + Math.random() * 1.8,
    vx: (Math.random() - 0.5) * 0.00018, vy: -0.00012 - Math.random() * 0.00022,
    alpha: 0.15 + Math.random() * 0.35, phase: Math.random() * Math.PI * 2
  }));
  function resize() {
    w = canvas.width = window.innerWidth;
    h = canvas.height = window.innerHeight;
  }
  window.addEventListener('resize', resize);
  resize();
  function frame(ts) {
    requestAnimationFrame(frame);
    if (document.hidden) return;
    ctx.clearRect(0, 0, w, h);
    const isDark = state.theme === 'dark';
    for (const p of parts) {
      p.x += p.vx; p.y += p.vy;
      if (p.y < -0.05) { p.y = 1.05; p.x = Math.random(); }
      if (p.x < -0.05) p.x = 1.05; if (p.x > 1.05) p.x = -0.05;
      const tw = 0.65 + 0.35 * Math.sin(ts * 0.0012 + p.phase);
      ctx.beginPath();
      ctx.arc(p.x * w, p.y * h, p.r, 0, Math.PI * 2);
      ctx.fillStyle = isDark ? `rgba(232, 203, 134, ${(p.alpha * tw).toFixed(3)})` : `rgba(156, 119, 45, ${(p.alpha * 0.45 * tw).toFixed(3)})`;
      ctx.fill();
    }
  }
  requestAnimationFrame(frame);
}

// ---------- Navigation & Theme ----------
function nav(view) {
  state.nav = view;
  $$('.view').forEach(v => v.classList.remove('active'));
  const sec = $('view-' + view);
  if (sec) sec.classList.add('active');
  $$('#main-nav .nav-item').forEach(b => b.classList.toggle('active', b.dataset.nav === view));
  document.body.classList.toggle('reading', view === 'reader');
  if (view !== 'reader') $('note-popover').classList.add('hidden');

  if (view === 'home' && state.dbLoaded && !state.overviewLoaded) loadOverview();
  if (view === 'library' && state.dbLoaded) ensureLibraryInit();
  if (view === 'bookmarks') renderBookmarks();
  if (view === 'reader' && !state.reader.detail && state.dbLoaded) {
    // Default to Heart Sutra T0251 via locate for immediate reading experience.
    locateRef('T0251').catch(() => {});
  }
}
window.nav = nav;

function applyThemeAndLangUI() {
  document.body.dataset.theme = state.theme;
  $('btn-theme').textContent = state.theme === 'dark' ? '墨' : '宣';
  $('btn-lang').textContent = state.lang === 's' ? '简体' : '繁體';
  $('btn-sound').style.color = state.sound ? 'var(--gold-bright)' : '';
  $('btn-sound').style.borderColor = state.sound ? 'var(--gold)' : '';
  applyReaderPrefsUI();
}

function applyLineRefUI() {
  const on = !!state.reader.showLineRef;
  document.body.classList.toggle('show-lineref', on);
  $('btn-toggle-lineref').classList.toggle('active', on);
  if (state.reader.detail) {
    $('btn-export-txt').href = `/api/export/document.txt?id=${state.reader.docId}&line_refs=${on ? 1 : 0}&lang=${state.lang}`;
  }
}

function applyReaderPrefsUI() {
  const r = state.reader;
  $('passage-list').classList.toggle('vertical-mode', r.vertical);
  $('btn-vertical').classList.toggle('active', r.vertical);
  $('btn-vertical').textContent = r.vertical ? '直排中' : '直排';
  $('passage-list').style.setProperty('--rfont', r.rfont + 'px');
  $('btn-reader-continuous').classList.toggle('active', r.continuous);
  store.set('cz_vert', r.vertical);
  store.set('cz_rfont', r.rfont);
}

async function switchLang() {
  state.lang = state.lang === 's' ? 't' : 's';
  store.set('cz_lang', state.lang);
  applyThemeAndLangUI();
  toast(state.lang === 's' ? '已切换为简体显示（检索与原文底层均为繁体安全转换）' : '已切换为繁体原典显示');
  // Reload active data with new display language
  try {
    state.canons = await api('/api/canons');
    state.categories = await api('/api/categories');
    renderCanonFilterChips();
    renderCategorySelect();
    renderLibraryCanons();
    renderCategoryCards();
  } catch (_) {}
  if (state.nav === 'home') loadOverview(true);
  if (state.nav === 'reader' && state.reader.detail) {
    const docId = state.reader.docId;
    const startId = state.reader.passages.length ? state.reader.passages[0].id : 0;
    openReader({ doc_id: docId, start_id: startId });
  }
  if (state.nav === 'search' && $('search-input').value.trim()) {
    runSearch({ resetPage: true });
  }
}

// ---------- Database & Settings ----------
async function refreshStatus(silent = true) {
  try {
    const st = await api('/api/status');
    state.dbLoaded = !!st.db_loaded;
    state.isLocal = st.is_local !== false;
    state.serverConfig = st.config || {};
    if (st.network) updateNetPill(st.network);
    applyLanPermissions();
    if (!$('settings-modal').classList.contains('hidden') && !$('spane-net').classList.contains('hidden')) {
      renderNetworkPanel(st);
    }
    $('pill-conc').textContent = st.config.query_concurrency;
    $('pill-active').textContent = st.active_queries;
    $('db-status-dot').className = 'status-dot ' + (st.db_loaded ? 'online' : 'offline');
    $('db-banner').classList.toggle('hidden', !!st.db_loaded);
    if ($('settings-modal') && !$('settings-modal').classList.contains('hidden')) {
      renderRuntimeStats(st);
      if (!$('spane-build').classList.contains('hidden')) renderBuildStatus(st.build, false);
    }
    return st;
  } catch (e) {
    $('db-status-dot').className = 'status-dot offline';
    if (!silent) toast('后端连接中断：' + e.message, 'error');
    return null;
  }
}

function renderRuntimeStats(st) {
  const cfg = st.config || {};
  const items = [
    [st.active_queries + ' / ' + cfg.query_concurrency, '当前活跃 / 查询并发上限'],
    [fmtNum(st.total_queries), '累计处理请求'],
    [st.avg_latency_ms + ' ms', '平均接口耗时'],
    [fmtDur(st.uptime_sec), '服务已运行时长'],
    [fmtBytes(st.db_size), st.db_loaded ? '当前数据库大小' : '未加载数据库'],
    ['127.0.0.1 本地回环', '安全监听地址']
  ];
  $('runtime-stats-grid').innerHTML = items.map(([v, l]) =>
    `<div class="rs-box"><div class="rs-val">${esc(v)}</div><div class="rs-lbl">${esc(l)}</div></div>`).join('');
}

function updateNetPill(net) {
  const pill = $('net-pill');
  if (!pill || !net) return;
  pill.innerHTML = `<span>端口 <b>${net.port}</b></span>`;
  pill.title = `本机地址：${net.local_url}` + (net.lan_urls && net.lan_urls.length ? `\n局域网地址：${net.lan_urls.join('、')}` : '\n当前仅监听本机回环');
  if (net.lan_enabled) pill.classList.add('lan-on'); else pill.classList.remove('lan-on');
}

function applyLanPermissions() {
  $('settings-lan-banner').classList.toggle('hidden', state.isLocal);
  // Disable management action buttons for LAN visitors (backend also enforces HTTP 403).
  const ids = ['btn-load-db', 'btn-pick-db', 'btn-save-conc', 'btn-bld-start', 'btn-bld-cancel', 'btn-shutdown-server', 'btn-apply-listen'];
  ids.forEach(id => { if ($(id)) $(id).disabled = !state.isLocal; });
}

function renderNetworkPanel(st) {
  if (!st || !st.network) return;
  const net = st.network;
  $('cfg-host').value = net.host || '0.0.0.0';
  if (document.activeElement !== $('cfg-port')) $('cfg-port').value = net.port;
  const link = $('net-local-link');
  link.href = net.local_url;
  link.textContent = net.local_url;
  if (net.lan_urls && net.lan_urls.length) {
    $('net-lan-list').innerHTML = net.lan_urls.map(u =>
      `<div style="display:flex;align-items:center;gap:10px;margin-bottom:8px">
        <a href="${esc(u)}" target="_blank" style="color:var(--jade);font-family:var(--font-mono);font-size:14px">${esc(u)}</a>
        <button class="btn btn-outline btn-xs" data-lanurl="${esc(u)}">复制链接</button>
      </div>`).join('') + '<div class="hint-text">同一局域网（同一 Wi-Fi / 交换机网段）内的电脑或手机浏览器直接打开上述任一地址即可阅读。</div>';
    $('net-lan-list').querySelectorAll('[data-lanurl]').forEach(b => {
      b.onclick = () => copyText(b.dataset.lanurl);
    });
  } else {
    $('net-lan-list').innerHTML = '<span class="muted">当前仅绑定 127.0.0.1（仅本机可访问）。如需局域网共享，请将上方监听地址改为 <code>0.0.0.0</code> 并点击「保存并应用监听」。</span>';
  }
}

async function applyListenSettings() {
  if (!state.isLocal) { toast('端口与监听地址修改仅可在服务器本机操作', 'error'); return; }
  const host = $('cfg-host').value.trim() || '0.0.0.0';
  const port = parseInt($('cfg-port').value, 10);
  if (!port || port < 1 || port > 65535) { toast('端口应为 1–65535 的整数', 'error'); return; }
  showLoading('正在切换监听地址与端口…');
  try {
    const r = await api('/api/listen/apply', { method: 'POST', body: JSON.stringify({ host, port }) });
    const net = r.network;
    updateNetPill(net);
    renderNetworkPanel(r);
    toast(`监听已更新：${net.local_url}`, 'ok', 4500);
    refreshStatus(true);
    if (String(window.location.port) !== String(net.port)) {
      toast('正在跳转到新端口界面…', 'ok', 2000);
      setTimeout(() => { window.location.href = net.local_url; }, 1200);
    }
  } catch (e) {
    toast('监听切换失败（原端口服务保持正常）：' + e.message, 'error', 6000);
  } finally { hideLoading(); }
}

async function openLocalBrowserAction(mode) {
  try {
    const r = await api('/api/open-browser', { method: 'POST', body: JSON.stringify({ mode: mode || 'browser' }) });
    toast('已在服务器本机打开：' + r.url, 'ok');
  } catch (e) { toast('打开本地浏览器失败：' + e.message, 'error'); }
}

function openSettings(tab = 'db') {
  $('settings-modal').classList.remove('hidden');
  switchSettingsTab(tab);
  refreshStatus(true).then(st => {
    if (!st) return;
    const cfg = st.config || {};
    if (document.activeElement !== $('cfg-db-path')) $('cfg-db-path').value = cfg.db_path || '';
    $('cfg-query-conc').value = cfg.query_concurrency || 4;
    $('val-query-conc').textContent = cfg.query_concurrency || 4;
    $('cfg-max-open').value = cfg.max_open_conns || 12;
    $('val-max-open').textContent = cfg.max_open_conns || 12;
    $('cfg-cache-mb').value = cfg.cache_mb || 64;
    $('val-cache-mb').textContent = cfg.cache_mb || 64;
    $('cfg-timeout').value = cfg.timeout_sec || 35;
    $('bld-repo').value = cfg.repo_root || '';
    $('bld-meta').value = cfg.meta_root || '';
    renderDBDetailBox(st);
    if (st.network) renderNetworkPanel(st);
  });
  discoverDatabases();
}
window.openSettings = openSettings;

function closeSettings() {
  $('settings-modal').classList.add('hidden');
  refreshDBLoadedRefreshIfNeeded();
}
window.closeSettings = closeSettings;

let wasDBLoadedInModal = false;
function refreshDBLoadedRefreshIfNeeded() {
  if (state.dbLoaded && !state.overviewLoaded) loadInitialData();
}

function renderDBDetailBox(st) {
  $('settings-db-state').textContent = st.db_loaded ? '已连接 · 只读保护' : '未加载';
  $('settings-db-state').className = 'badge ' + (st.db_loaded ? 'jade' : '');
  if (!st.db_loaded) {
    $('settings-db-detail').innerHTML = '<span class="muted">尚未打开数据库文件。请选择上方本地数据库并点击「载入数据库」，或扫描候选文件。</span>';
    return;
  }
  const c = st.config || {};
  $('settings-db-detail').innerHTML = `
    <div class="db-detail-grid">
      <div><div class="k">文件路径</div><div class="v">${esc(c.db_path)}</div></div>
      <div><div class="k">文件体积</div><div class="v">${esc(fmtBytes(st.db_size))}</div></div>
      <div><div class="k">连接池上限</div><div class="v">${c.max_open_conns}</div></div>
      <div><div class="k">查询并发数</div><div class="v">${c.query_concurrency}</div></div>
    </div>`;
}

function switchSettingsTab(tab) {
  $$('#settings-tabs button').forEach(b => b.classList.toggle('active', b.dataset.stab === tab));
  ['db', 'net', 'conc', 'build', 'about'].forEach(k => $('spane-' + k).classList.toggle('hidden', k !== tab));
  if (tab === 'conc') refreshStatus(true).then(s => s && renderRuntimeStats(s));
  if (tab === 'net') refreshStatus(true).then(s => s && renderNetworkPanel(s));
  if (tab === 'build') refreshStatus(true).then(s => s && renderBuildStatus(s.build, true));
}

async function discoverDatabases() {
  try {
    const r = await api('/api/db/discover');
    const sel = $('discover-select');
    const cur = sel.value;
    sel.innerHTML = '<option value="">— 从候选数据库中选择 —</option>';
    (r.items || []).forEach(it => {
      const o = document.createElement('option');
      o.value = it.path;
      o.textContent = `${it.path}  （${fmtBytes(it.size)}，${it.modified}）`;
      sel.appendChild(o);
    });
    if (r.current && !(r.items || []).some(i => i.path === r.current)) {
      const o = document.createElement('option');
      o.value = r.current;
      o.textContent = r.current + ' （当前路径）';
      sel.appendChild(o);
    }
    sel.value = cur || r.current || '';
  } catch (e) { toast('扫描候选数据库失败：' + e.message, 'error'); }
}

async function loadDatabase(path) {
  path = (path || '').trim();
  if (!path) { toast('请填写或选择数据库文件路径', 'error'); return; }
  showLoading('正在以只读模式打开数据库…');
  try {
    const r = await api('/api/db/open', { method: 'POST', body: JSON.stringify({ path }) });
    toast('数据库已成功载入：' + r.path, 'ok');
    state.dbLoaded = true;
    state.overviewLoaded = false;
    $('cfg-db-path').value = r.path;
    await refreshStatus(true);
    await loadInitialData();
    renderDBDetailBox(await refreshStatus(true));
  } catch (e) {
    toast('载入失败：' + e.message, 'error', 6000);
  } finally { hideLoading(); }
}

async function saveConcurrencySettings() {
  const payload = {
    query_concurrency: parseInt($('cfg-query-conc').value, 10),
    max_open_conns: parseInt($('cfg-max-open').value, 10),
    cache_mb: parseInt($('cfg-cache-mb').value, 10),
    timeout_sec: parseInt($('cfg-timeout').value, 10)
  };
  try {
    const r = await api('/api/config', { method: 'POST', body: JSON.stringify(payload) });
    state.serverConfig = r.config;
    $('pill-conc').textContent = r.config.query_concurrency;
    toast(`已应用：查询并发 ${r.config.query_concurrency}，连接池 ${r.config.max_open_conns}，缓存 ${r.config.cache_mb} MB`);
    refreshStatus(true);
  } catch (e) { toast('保存配置失败：' + e.message, 'error'); }
}

// Build manager UI
let buildTimer = null;
async function renderBuildStatus(b, forceLog) {
  if (!b) return;
  const lines = b.lines || [];
  const logEl = $('bld-log');
  if (forceLog || lines.length !== logEl.dataset.lc) {
    logEl.textContent = lines.join('\n') || '暂无构建任务。';
    logEl.scrollTop = logEl.scrollHeight;
    logEl.dataset.lc = String(lines.length);
  }
  $('bld-state-label').textContent = b.running ? '正在构建中…' : (b.error ? '构建中止或失败' : (b.finished_at && b.finished_at !== '0001-01-01T00:00:00Z' ? '上次构建已完成' : ''));
  $('btn-bld-start').disabled = b.running;
  // Progress parse from log
  let pct = b.running ? 4 : 0;
  for (let i = lines.length - 1; i >= 0; i--) {
    const m = lines[i].match(/已入库 (\d+)\/(\d+)/);
    if (m) { pct = Math.min(92, Math.round(parseInt(m[1], 10) / parseInt(m[2], 10) * 92)); break; }
  }
  if (!b.running && !b.error && b.finished_at && b.finished_at !== '0001-01-01T00:00:00Z') pct = 100;
  $('bld-progress-bar').style.width = pct + '%';

  if (b.running && !buildTimer) {
    buildTimer = setInterval(async () => {
      try {
        const bs = await api('/api/build/status');
        renderBuildStatus(bs, false);
        if (!bs.running && buildTimer) { clearInterval(buildTimer); buildTimer = null; }
      } catch (_) {}
    }, 2000);
  }
  if (!b.running && state.lastBuildRunning) {
    if (!b.error) {
      toast('全量数据库构建完成！', 'ok', 6000);
      $('btn-bld-open').disabled = false;
      $('btn-bld-open').dataset.out = b.out_path;
    } else {
      toast('构建未完成：' + b.error, 'error', 6000);
    }
  }
  state.lastBuildRunning = b.running;
}

// ---------- Home Overview ----------
async function loadInitialData() {
  try {
    const [canons, cats] = await Promise.all([api('/api/canons'), api('/api/categories')]);
    state.canons = canons || [];
    state.categories = cats || [];
    renderCanonFilterChips();
    renderCategorySelect();
    renderLibraryCanons();
    renderCategoryCards();
    await loadOverview(true);
    await loadQuote();
    state.overviewLoaded = true;
  } catch (e) {
    toast('加载目录元数据失败：' + e.message, 'error');
  }
}

function animateNum(el, target) {
  const dur = 800;
  const start = performance.now();
  const isBig = target >= 1e5;
  function step(now) {
    const t = Math.min(1, (now - start) / dur);
    const ease = 1 - Math.pow(1 - t, 3);
    const val = Math.round(target * ease);
    el.textContent = isBig ? fmtCompact(val) : fmtNum(val);
    el.title = fmtNum(target);
    if (t < 1) requestAnimationFrame(step);
  }
  requestAnimationFrame(step);
}

async function loadOverview(force) {
  if (!state.dbLoaded) return;
  if (state.overviewLoaded && !force) return;
  try {
    const ov = await api('/api/overview');
    const t = ov.totals || {};
    $$('#home-stats-ribbon .stat-num').forEach(el => {
      const k = el.dataset.key;
      if (t[k] !== undefined) animateNum(el, Number(t[k]));
    });
    // Canon bars
    const cs = ov.canon_stats || [];
    const maxDC = Math.max(1, ...cs.map(x => Number(x.doc_count || 0)));
    $('home-canon-chart').innerHTML = cs.slice(0, 18).map(c => `
      <div class="canon-bar-row" data-canon="${esc(c.code)}" title="${esc(c.name_zh)}：${fmtNum(c.doc_count)} 册文献，${fmtNum(c.work_count)} 部佛典，点击进入书库">
        <span class="cb-name">${esc(c.short_zh || c.name_zh)} (${esc(c.code)})</span>
        <div class="cb-track"><div class="cb-fill" style="width:${Math.max(2, Number(c.doc_count) / maxDC * 100).toFixed(1)}%"></div></div>
        <span class="cb-val">${fmtCompact(c.doc_count)}</span>
      </div>`).join('');

    // Categories
    const cats = (ov.category_stats || []).slice(0, 20);
    $('home-category-bars').innerHTML = cats.map(c =>
      `<div class="cat-pill" data-cat="${esc(c.name)}" title="文献 ${fmtNum(c.doc_count)} 册 · 点击浏览该部类"><span class="cp-name">${esc(c.name)}</span><span class="cp-cnt">${fmtCompact(c.doc_count)}</span></div>`).join('');

    // Timeline SVG
    renderTimelineSVG(ov.timeline_stats || []);

    // Authors
    $('home-authors').innerHTML = (ov.top_authors || []).map(a =>
      `<button class="author-tag" data-author="${esc(a.name)}" title="检索与「${esc(a.name)}」相关的佛典">${esc(a.name)}<span>${a.work_count}</span></button>`).join('');

    state.overviewLoaded = true;
  } catch (e) {
    if (String(e.message).includes('尚未加载')) {
      state.dbLoaded = false;
      $('db-banner').classList.remove('hidden');
    } else toast('统计面板加载失败：' + e.message, 'error');
  }
}

function renderTimelineSVG(data) {
  if (!data.length) { $('home-timeline').innerHTML = ''; return; }
  const W = 540, H = 150, padL = 34, padB = 24, padT = 14;
  const maxV = Math.max(1, ...data.map(d => Number(d.work_count)));
  const minC = Number(data[0].century), maxC = Number(data[data.length - 1].century);
  const span = Math.max(100, maxC - minC);
  const pts = data.map(d => {
    const x = padL + ((Number(d.century) - minC) / span) * (W - padL - 12);
    const y = H - padB - (Number(d.work_count) / maxV) * (H - padB - padT);
    return { x, y, d };
  });
  const line = pts.map((p, i) => (i === 0 ? 'M' : 'L') + p.x.toFixed(1) + ',' + p.y.toFixed(1)).join(' ');
  const area = line + ` L${pts[pts.length - 1].x.toFixed(1)},${H - padB} L${pts[0].x.toFixed(1)},${H - padB} Z`;
  const ticks = pts.filter((_, i) => i % Math.max(1, Math.floor(pts.length / 8)) === 0 || i === pts.length - 1);
  $('home-timeline').innerHTML = `
    <svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none">
      <defs><linearGradient id="tlgrad" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="rgba(215,181,109,0.42)"/><stop offset="1" stop-color="rgba(215,181,109,0.01)"/></linearGradient></defs>
      <path d="${area}" fill="url(#tlgrad)"/>
      <path d="${line}" fill="none" stroke="var(--gold)" stroke-width="2"/>
      ${pts.map(p => `<circle cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="3" fill="var(--gold-bright)"><title>${p.d.century} 年附近：${p.d.work_count} 部佛典</title></circle>`).join('')}
      ${ticks.map(p => `<text x="${p.x.toFixed(1)}" y="${H - 5}" text-anchor="middle" fill="var(--muted)" font-size="10" font-family="monospace">${p.d.century}</text>`).join('')}
    </svg>`;
}

async function loadQuote() {
  if (!state.dbLoaded) return;
  try {
    const q = await api('/api/random');
    state.currentQuote = q;
    const body = $('home-quote-body');
    body.style.opacity = '0';
    setTimeout(() => {
      $('home-quote-body').querySelector('.quote-text').textContent = q.passage.text.replace(/\n/g, ' ');
      $('home-quote-body').querySelector('.quote-source').textContent = `《${q.title}》 · ${q.byline || ''}`;
      $('home-quote-ref').textContent = `${q.passage.ref}  ·  卷 ${q.passage.juan_no}  ·  点击「入经阅读」直达原书行首`;
      body.style.transition = 'opacity .4s';
      body.style.opacity = '1';
    }, 180);
  } catch (e) { toast('抽签失败：' + e.message, 'error'); }
}

// ---------- Search ----------
function renderCanonFilterChips() {
  const box = $('filter-canons');
  box.innerHTML = state.canons.map(c =>
    `<button class="canon-chip ${state.search.selectedCanons.has(c.code) ? 'active' : ''}" data-code="${esc(c.code)}" title="${esc(c.name_zh)}">${esc(c.code)} ${esc(c.short_zh)}</button>`).join('');
}

function renderCategorySelect() {
  const sel = $('filter-category');
  const cur = sel.value;
  sel.innerHTML = '<option value="">全部部类</option>' + state.categories.map(c =>
    `<option value="${esc(c.name)}">${esc(c.name)}（${fmtCompact(c.doc_count)}）</option>`).join('');
  sel.value = cur;
}

function collectSearchParams(extra = {}) {
  const canons = [...state.search.selectedCanons].join(',');
  const cat = $('filter-category').value;
  return Object.assign({
    q: $('search-input').value.trim(),
    scope: state.search.scope,
    mode: state.search.mode,
    canon: canons,
    category: cat,
    dynasty: state.search.dynasty || '',
    work_id: $('filter-work').value.trim(),
    doc_id: $('filter-doc').value || '',
    from_year: $('filter-year-from').value || '',
    to_year: $('filter-year-to').value || '',
    body_only: $('filter-body-only').checked ? 1 : '',
    s2t: $('filter-s2t').checked ? 1 : '',
    limit: 30
  }, extra);
}

async function runSearch(opts = {}) {
  const q = ($('search-input').value || '').trim();
  if (!q) { toast('请输入检索关键词或经号', 'error'); $('search-input').focus(); return; }
  if (!state.dbLoaded) { toast('请先选择并载入本地佛经数据库文件', 'error'); openSettings('db'); return; }

  if (opts.resetPage !== false) {
    state.search.cursors = [0];
    state.search.pageIndex = 0;
  }
  if (opts.cursor !== undefined) {
    state.search.cursors[state.search.pageIndex] = opts.cursor;
  }
  const cursor = state.search.cursors[state.search.pageIndex] || 0;
  const params = collectSearchParams({ cursor, dir: 'next' });
  if (opts.wantCount) params.count = '1';
  if (params.scope === 'title' && !params.mode) params.mode = 'and';

  state.search.lastQ = q;
  $('search-results').innerHTML = `<div class="empty-state"><div class="es-sym">卍</div><h3>覓法尋章中，請稍候…</h3></div>`;
  $('search-summary').textContent = '正在检索…';

  try {
    const usp = new URLSearchParams();
    Object.entries(params).forEach(([k, v]) => { if (v !== '' && v !== null && v !== undefined) usp.set(k, v); });
    const res = await api('/api/search?' + usp.toString());
    renderSearchResults(res, params);
    saveSearchHistory(q, params);
  } catch (e) {
    $('search-results').innerHTML = `<div class="empty-state"><div class="es-sym">※</div><h3>检索未能完成</h3><p>${esc(e.message)}</p></div>`;
    $('search-summary').textContent = '检索出错';
  }
}

function renderSearchResults(res, params) {
  const items = res.items || [];
  const list = $('search-results');
  list.classList.toggle('compact', $('chk-compact').checked);

  if (!items.length) {
    list.innerHTML = `<div class="empty-state"><div class="es-sym">空</div><h3>未寻得相应文句</h3><p class="muted">可尝试减少字数、切换「多词全含 / 任一出现」模式，或放宽左侧藏经与朝代限制。</p></div>`;
    $('search-summary').textContent = `关键词「${res.query_traditional || params.q}」 · 0 条命中 · 耗时 ${res.elapsed_ms || 0} ms`;
    $('search-pager').classList.add('hidden');
    return;
  }

  const totalLabel = res.total !== undefined && res.total !== null ? `共 ${typeof res.total === 'number' ? fmtNum(res.total) : res.total} 条` : `本页 ${items.length} 条`;
  const cur = state.search.pageIndex + 1;
  const countBtn = (res.mode !== 'title' && res.total === undefined || res.total === null)
    ? ` <button class="link-btn" id="btn-want-count" title="精确统计前 5000 条命中（大词扫描可能需要几秒）">统计命中数</button>` : '';
  $('search-summary').innerHTML = `<span>「<b style="color:var(--gold-bright)">${esc(res.query_traditional || params.q)}</b>」${res.mode === 'title' ? '（经名/作者）' : ''} · ${totalLabel} · 耗时 <b style="color:var(--jade)">${res.elapsed_ms}</b> ms</span>${countBtn}`;
  const wcb = $('btn-want-count');
  if (wcb) wcb.onclick = () => runSearch({ resetPage: true, wantCount: true });

  list.innerHTML = items.map((it, idx) => {
    const title = it.doc_title || it.title || '';
    const snippetHtml = it.html ? safeMarkHtml(it.html) : esc(it.snippet || '');
    const metaLine = res.mode === 'title'
      ? `<div class="rc-snippet">${esc(it.byline || '佚名 / 未署名')}</div>`
      : `<div class="rc-snippet">${snippetHtml}</div>`;
    const sectionLine = it.section ? `<div class="rc-section">◈ ${esc(it.section)}</div>` : '';
    return `<article class="result-card" data-id="${it.id}" data-doc="${it.doc_id || it.id}">
      <div class="rc-head">
        <div class="rc-title-wrap">
          <span class="rc-title" data-act="open" data-idx="${idx}" title="打开经卷并定位到此处">${esc(title)}</span>
          <span class="rc-code" data-copy="${esc(it.file_id)}" title="点击复制文件号 ${esc(it.file_id)}">${esc(it.file_id || '')}</span>
          <span class="rc-code" style="color:var(--gold);background:rgba(215,181,109,0.08)" data-copy="${esc(it.work_id)}" title="点击复制经号">${esc(it.work_id || '')}</span>
        </div>
        <div class="rc-badges">
          ${it.canon ? `<span class="badge dim">${esc(it.canon)}藏</span>` : ''}
          ${it.category ? `<span class="badge jade">${esc(String(it.category).split(',')[0])}</span>` : ''}
          ${it.juan_no ? `<span class="badge">卷 ${it.juan_no}</span>` : ''}
          ${it.line ? `<span class="badge" data-copy="${esc(it.ref)}" title="点击复制标准行首引用">${esc(it.line)}</span>` : ''}
        </div>
      </div>
      ${sectionLine}
      ${metaLine}
      <div class="rc-actions">
        <button class="btn btn-ghost btn-xs" data-act="copyref" data-ref="${esc(it.ref)}">复制引用</button>
        ${it.work_id ? `<button class="btn btn-outline btn-xs" data-act="inwork" data-work="${esc(it.work_id)}" data-name="${esc(title)}" title="限定本经（含跨册）检索当前关键词">限定本经</button>` : ''}
        <button class="btn btn-outline btn-xs" data-act="meta" data-docid="${it.doc_id || it.id}">典籍著录</button>
        <button class="btn btn-gold btn-xs" data-act="open" data-idx="${idx}">阅读上下文 →</button>
      </div>
    </article>`;
  }).join('');

  list.querySelectorAll('[data-act]').forEach(el => {
    el.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const act = el.dataset.act;
      const card = el.closest('.result-card');
      const idx = card ? items.findIndex(x => String(x.id) === String(card.dataset.id)) : -1;
      const it = idx >= 0 ? items[idx] : null;
      if (act === 'open' && it) {
        openReader({ doc_id: it.doc_id, start_id: res.mode === 'title' ? 0 : it.id, hl: res.mode === 'title' ? '' : params.q });
      } else if (act === 'inwork') {
        $('filter-work').value = el.dataset.work;
        toast(`已限定在「${el.dataset.name}」（${el.dataset.work}）范围内检索`);
        runSearch({ resetPage: true });
      } else if (act === 'copyref') {
        copyText(el.dataset.ref);
      } else if (act === 'meta' && it) {
        openDocDetailModal(it.doc_id || it.id);
      }
    });
  });

  // Keyset pagination via cursor stack (always forward fetch from cursor for deterministic pages)
  const hasPrev = state.search.pageIndex > 0;
  const hasNext = res.mode === 'title' ? res.has_more : res.has_more;
  const nextC = res.next_cursor;
  if (hasNext && nextC) {
    const ni = state.search.pageIndex + 1;
    state.search.cursors[ni] = nextC;
  }
  $('search-pager').classList.remove('hidden');
  $('btn-search-prev').disabled = !hasPrev;
  $('btn-search-next').disabled = !hasNext;
  $('search-page-info').textContent = `第 ${cur} 页 · 游标分页（主键直达，无深翻页损耗）`;
}

function saveSearchHistory(q, params) {
  if (!q) return;
  let arr = store.get('cz_searches', []);
  arr = arr.filter(x => x.q !== q);
  arr.unshift({ q, scope: params.scope, mode: params.mode, ts: Date.now() });
  store.set('cz_searches', arr.slice(0, 50));
}

function showSearchHistoryPop() {
  const arr = store.get('cz_searches', []);
  if (!arr.length || document.activeElement !== $('search-input') || $('search-input').value.trim()) return;
  const pop = $('search-history-pop');
  const rect = $('search-input').getBoundingClientRect();
  pop.style.left = Math.max(16, rect.left) + 'px';
  pop.style.top = (rect.bottom + 6) + 'px';
  pop.innerHTML = `<div class="hp-head"><span>最近检索</span><button class="link-btn" id="hp-clear">清空</button></div>` +
    arr.slice(0, 10).map(x => `<div class="hp-item" data-q="${esc(x.q)}" data-scope="${esc(x.scope || 'text')}"><span>${esc(x.q)}</span><span class="muted small">${x.scope === 'title' ? '经名' : '全文'}</span></div>`).join('');
  pop.classList.remove('hidden');
  pop.querySelectorAll('.hp-item').forEach(el => {
    el.addEventListener('mousedown', (e) => {
      e.preventDefault();
      $('search-input').value = el.dataset.q;
      setSearchScope(el.dataset.scope || 'text');
      pop.classList.add('hidden');
      runSearch({ resetPage: true });
    });
  });
  $('hp-clear').onclick = (e) => { e.preventDefault(); store.set('cz_searches', []); pop.classList.add('hidden'); };
}

function setSearchScope(scope) {
  state.search.scope = scope;
  $$('#search-scope-seg button').forEach(b => b.classList.toggle('active', b.dataset.scope === scope));
}
function setSearchMode(mode) {
  state.search.mode = mode;
  $$('#search-mode-seg button').forEach(b => b.classList.toggle('active', b.dataset.mode === mode));
}

async function locateRef(ref) {
  if (!state.dbLoaded) { openSettings('db'); toast('请先载入数据库', 'error'); return; }
  ref = (ref || '').trim();
  if (!ref) { toast('请输入经号、文件号或行首引用', 'error'); return; }
  try {
    const r = await api('/api/locate?ref=' + encodeURIComponent(ref));
    openReader({ doc_id: r.doc_id, start_id: r.passage_id || 0 });
  } catch (e) { toast('定位失败：' + e.message, 'error'); }
}

// ---------- Library ----------
async function ensureLibraryInit() {
  renderLibraryCanons();
  if (!state.lib.canon && state.canons.length) {
    selectLibraryCanon(state.canons[0].code);
  }
  if (!$('bulei-tree').dataset.loaded) loadBuleiChildren(0, $('bulei-tree'));
  renderCategoryCards();
}

function switchLibraryTab(tab) {
  state.lib.tab = tab;
  $$('#lib-tabs button').forEach(b => b.classList.toggle('active', b.dataset.libtab === tab));
  ['canon', 'bulei', 'category', 'jump'].forEach(k => $('lib-pane-' + k).classList.toggle('hidden', k !== tab));
  if (tab === 'bulei' && state.dbLoaded && !$('bulei-tree').dataset.loaded) loadBuleiChildren(0, $('bulei-tree'));
  if (tab === 'category' && state.dbLoaded && !$('lib-cat-docs-summary').textContent) {
    const first = state.categories[0];
    if (first) selectCategoryTag(first.name);
  }
}
window.switchLibraryTab = switchLibraryTab;

function renderLibraryCanons() {
  if (!state.canons.length) return;
  $('lib-canon-cards').innerHTML = state.canons.filter(c => Number(c.doc_count) > 0).map(c => `
    <div class="canon-card ${state.lib.canon === c.code ? 'active' : ''}" data-code="${esc(c.code)}">
      <div class="cc-top"><span class="cc-code">${esc(c.code)}</span><span class="cc-count">${fmtNum(c.doc_count)} 册</span></div>
      <div class="cc-name" title="${esc(c.name_zh)}">${esc(c.short_zh || c.name_zh)}</div>
    </div>`).join('');
}

async function selectLibraryCanon(code) {
  state.lib.canon = code;
  state.lib.vol = '';
  state.lib.page = 1;
  renderLibraryCanons();
  try {
    const vols = await api('/api/volumes?canon=' + encodeURIComponent(code));
    $('lib-volume-pills').innerHTML = `<button class="vol-pill active" data-vol="">全部册</button>` + (vols || []).map(v =>
      `<button class="vol-pill" data-vol="${v.vol}">${esc(v.vol_code)}<span>${v.doc_count}</span></button>`).join('');
  } catch (e) { toast('加载册次失败：' + e.message, 'error'); }
  loadLibraryDocs();
}

async function loadLibraryDocs() {
  if (!state.lib.canon) return;
  const p = new URLSearchParams({
    canon: state.lib.canon, vol: state.lib.vol || '', q: $('lib-doc-q').value.trim(),
    dynasty: $('lib-dynasty-filter').value || '', page: state.lib.page, page_size: state.lib.pageSize
  });
  try {
    const r = await api('/api/documents?' + p.toString());
    $('lib-doc-summary').textContent = `共 ${fmtNum(r.total)} 册文献 · 第 ${r.page} 页（显示 ${r.items.length} 册）`;
    renderDocCards($('lib-doc-list'), r.items);
    $('lib-pager').classList.remove('hidden');
    $('btn-lib-prev').disabled = r.page <= 1;
    $('btn-lib-next').disabled = r.page * r.page_size >= r.total;
    $('lib-page-info').textContent = `第 ${r.page} / ${Math.max(1, Math.ceil(r.total / r.page_size))} 页`;
  } catch (e) { toast('书库加载失败：' + e.message, 'error'); }
}

function renderDocCards(container, items) {
  if (!items || !items.length) {
    container.innerHTML = `<div class="empty-state" style="grid-column:1/-1"><div class="es-sym">藏</div><h3>此分类下暂无收录文献</h3></div>`;
    return;
  }
  container.innerHTML = items.map((d, i) => `
    <div class="doc-card" data-idx="${i}" tabindex="0">
      <div class="dc-top">
        <div class="dc-title">${esc(d.title)}</div>
        <span class="badge dim">${esc(d.vol_code)}</span>
      </div>
      <div class="dc-meta"><span>${esc(d.byline || '未署作者')}</span>${d.dynasty ? `<span class="badge jade">${esc(d.dynasty)}</span>` : ''}</div>
      <div class="dc-foot">
        <span>${esc(d.work_id)} · ${esc(d.file_id)} · ${d.juan_count || 0}卷</span>
        <span>入藏阅读 →</span>
      </div>
    </div>`).join('');
  container.querySelectorAll('.doc-card').forEach(el => {
    el.addEventListener('click', () => {
      const d = items[parseInt(el.dataset.idx, 10)];
      const jn = d.juan_hint && d.juan_hint > 0 ? d.juan_hint : -1;
      openReader({ doc_id: d.id, juan_no: jn });
    });
  });
}

// Bulei tree
async function loadBuleiChildren(parentID, containerEl) {
  try {
    const nodes = await api('/api/bulei/tree?parent_id=' + parentID);
    if (parentID === 0) {
      containerEl.innerHTML = '';
      containerEl.dataset.loaded = '1';
    }
    (nodes || []).forEach(n => {
      const wrap = document.createElement('div');
      wrap.className = 'bt-wrap';
      wrap.dataset.nodeId = n.id;
      wrap.dataset.label = n.label;
      const row = document.createElement('div');
      row.className = 'bt-node';
      row.dataset.nodeId = n.id;
      row.dataset.label = n.label;
      row.style.paddingLeft = Math.min(14, n.depth) * 4 + 4 + 'px';
      row.innerHTML = `
        <span class="bt-arrow">${n.leaf && n.depth > 2 ? '·' : '▸'}</span>
        <span class="bt-label" title="${esc(n.label)}">${esc(n.label)}</span>
        <span class="bt-count">${fmtCompact(n.doc_count)}</span>`;
      const childBox = document.createElement('div');
      childBox.className = 'bt-children hidden';

      let loadedChildren = false;
      row.querySelector('.bt-arrow').addEventListener('click', async (e) => {
        e.stopPropagation();
        if (n.leaf && n.depth > 2) { selectBuleiNode(n, row); return; }
        const arrow = row.querySelector('.bt-arrow');
        if (childBox.classList.contains('hidden')) {
          childBox.classList.remove('hidden');
          arrow.textContent = '▾';
          if (!loadedChildren) { loadedChildren = true; await loadBuleiChildren(n.id, childBox); }
        } else {
          childBox.classList.add('hidden');
          arrow.textContent = '▸';
        }
      });
      row.querySelector('.bt-label').addEventListener('click', (e) => { e.stopPropagation(); selectBuleiNode(n, row); });
      row.querySelector('.bt-count').addEventListener('click', (e) => { e.stopPropagation(); selectBuleiNode(n, row); });

      wrap.appendChild(row);
      wrap.appendChild(childBox);
      containerEl.appendChild(wrap);
    });
    if (parentID === 0 && !state.lib.buleiNode) {
      const firstLabel = containerEl.querySelector('.bt-node .bt-label');
      if (firstLabel) firstLabel.click();
    }
  } catch (e) { toast('部类目录加载失败：' + e.message, 'error'); }
}

async function selectBuleiNode(node, rowEl) {
  $$('#bulei-tree .bt-node').forEach(el => el.classList.remove('selected'));
  if (rowEl) rowEl.classList.add('selected');
  state.lib.buleiNode = node.id;
  state.lib.buleiPage = 1;
  // Build breadcrumb by walking parent elements
  const crumbs = [];
  let el = rowEl;
  while (el) {
    if (el.classList && el.classList.contains('bt-node')) crumbs.unshift(el.dataset.label);
    el = el.parentElement;
  }
  $('bulei-breadcrumb').innerHTML = crumbs.map(c => `<span>${esc(c)}</span>`).join('<span class="crumb-sep">›</span>');
  loadBuleiDocs();
}

async function loadBuleiDocs() {
  const nid = state.lib.buleiNode;
  if (!nid) return;
  try {
    const r = await api(`/api/bulei/docs?node_id=${nid}&page=${state.lib.buleiPage}&page_size=48`);
    $('bulei-doc-summary').textContent = `该部类节点下共收录 ${fmtNum(r.total)} 册文献（含下级分类）`;
    renderDocCards($('bulei-doc-list'), r.items);
    $('bulei-pager').classList.remove('hidden');
    $('btn-bulei-prev').disabled = r.page <= 1;
    $('btn-bulei-next').disabled = r.page * r.page_size >= r.total;
    $('bulei-page-info').textContent = `第 ${r.page} / ${Math.max(1, Math.ceil(r.total / r.page_size))} 页`;
  } catch (e) { toast('部类文献加载失败：' + e.message, 'error'); }
}

function renderCategoryCards() {
  if (!state.categories.length) return;
  $('lib-cat-cards').innerHTML = state.categories.map(c => `
    <div class="category-card ${state.lib.category === c.name ? 'active' : ''}" data-cat="${esc(c.name)}">
      <div class="catc-name">${esc(c.name)}</div>
      <div class="catc-cnt">${fmtNum(c.doc_count)} 册文献 · ${fmtCompact(c.char_count)} 字</div>
    </div>`).join('');
}

async function selectCategoryTag(catName) {
  state.lib.category = catName;
  state.lib.catPage = 1;
  renderCategoryCards();
  loadCategoryDocs();
}

async function loadCategoryDocs() {
  if (!state.lib.category) return;
  try {
    const r = await api(`/api/documents?category=${encodeURIComponent(state.lib.category)}&page=${state.lib.catPage}&page_size=${state.lib.catPageSize}`);
    $('lib-cat-docs-summary').textContent = `「${state.lib.category}」共 ${fmtNum(r.total)} 册文献`;
    renderDocCards($('lib-cat-doc-list'), r.items);
    $('lib-cat-pager').classList.remove('hidden');
    $('btn-cat-prev').disabled = r.page <= 1;
    $('btn-cat-next').disabled = r.page * r.page_size >= r.total;
    $('lib-cat-page-info').textContent = `第 ${r.page} / ${Math.max(1, Math.ceil(r.total / r.page_size))} 页`;
  } catch (e) { toast('分类文献加载失败：' + e.message, 'error'); }
}

// ---------- Document Detail Modal ----------
async function openDocDetailModal(idOrFile) {
  showLoading('读取典籍著录…');
  try {
    const d = await api('/api/document?id=' + encodeURIComponent(idOrFile));
    const doc = d.document;
    $('detail-modal-title').textContent = doc.title;
    const w = d.work || {};
    $('detail-modal-body').innerHTML = `
      <div class="detail-kv">
        <div class="dk">经名（繁体原题）</div><div class="dv">${esc(doc.orig_title)}</div>
        <div class="dk">CBETA 经号</div><div class="dv">${esc(doc.work_id)} · 文件号 ${esc(doc.file_id)}</div>
        <div class="dk">藏经与册次</div><div class="dv">${esc(doc.vol_code)}（${esc(doc.canon)} 藏第 ${doc.vol} 册）</div>
        <div class="dk">作译者行</div><div class="dv">${esc(doc.orig_byline)}</div>
        <div class="dk">朝代与年代</div><div class="dv">${esc(doc.dynasty || w.dynasty || '不详')} ${doc.time_from ? `（${doc.time_from}–${doc.time_to || '?'} 年）` : ''}</div>
        <div class="dk">CBETA 部类</div><div class="dv">${esc(w.category || doc.category || '')}</div>
        <div class="dk">原书部别</div><div class="dv">${esc(doc.orig_category || w.orig_category || '')}</div>
        <div class="dk">卷数与字数</div><div class="dv">本册 ${doc.juan_count} 卷，${fmtNum(doc.char_count)} 字符（全书著录 ${w.juans || doc.juans_declared || '-'} 卷）</div>
        <div class="dk">底本说明</div><div class="dv">${esc(doc.source_bibl || doc.extent || '')}</div>
        <div class="dk">源文件路径</div><div class="dv"><code>${esc(doc.rel_path)}</code></div>
      </div>
      <div class="modal-foot-actions">
        <button class="btn btn-gold" id="btn-modal-read-doc">开始阅读此册 →</button>
      </div>`;
    $('detail-modal').classList.remove('hidden');
    $('btn-modal-read-doc').onclick = () => {
      $('detail-modal').classList.add('hidden');
      openReader({ doc_id: doc.id });
    };
  } catch (e) { toast('读取著录失败：' + e.message, 'error'); }
  finally { hideLoading(); }
}

// ---------- Reader ----------
async function openReader({ doc_id, file_id, start_id = 0, juan_no = -1, hl = '' }) {
  if (!state.dbLoaded) { openSettings('db'); return; }
  const idParam = doc_id ? String(doc_id) : String(file_id || '');
  if (!idParam) return;
  nav('reader');
  showLoading('展开经卷…');
  try {
    const det = await api('/api/document?id=' + encodeURIComponent(idParam));
    state.reader.detail = det;
    const doc = det.document;
    state.reader.docId = doc.id;
    state.reader.hl = hl || '';

    // Left header and lists
    $('rl-short-title').textContent = doc.work_title || doc.title;
    $('rl-short-title').title = doc.title;
    $('btn-export-txt').href = `/api/export/document.txt?id=${doc.id}&line_refs=${state.reader.showLineRef ? 1 : 0}&lang=${state.lang}`;

    // Juan select
    const jsel = $('reader-juan-select');
    jsel.innerHTML = (det.juans || []).map(j => `<option value="${j.juan_no}">卷 ${j.juan_no} · ${esc(j.label)}</option>`).join('');
    renderReaderJuans();
    renderReaderOutlines();
    renderReaderParts();

    // Notes panel visibility default on wide screen
    if (window.innerWidth >= 1360) {
      $('reader-notes').classList.remove('hidden');
      $('view-reader').classList.add('with-notes');
    }

    recordHistory(doc);

    // Initial batch within appropriate juan
    await loadReaderBatch({
      start_id: start_id || 0,
      juan_no: (start_id ? -1 : juan_no),
      replace: true, scrollMode: start_id ? 'target' : 'top'
    });
  } catch (e) {
    toast('打开经卷失败：' + e.message, 'error');
  } finally { hideLoading(); }
}

function renderReaderJuans() {
  const det = state.reader.detail;
  if (!det) return;
  const filter = $('reader-nav-filter').value.trim().toLowerCase();
  const curJn = state.reader.currentJuan ? state.reader.currentJuan.juan_no : null;
  const html = (det.juans || []).filter(j => !filter || String(j.juan_no).includes(filter) || j.label.toLowerCase().includes(filter)).map(j =>
    `<div class="rl-item ${j.juan_no === curJn ? 'active' : ''}" data-jn="${j.juan_no}" title="${esc(j.label)}（${fmtCompact(j.char_count)}字）">
      <span>卷 ${j.juan_no}</span><span class="rl-cnt">${j.passage_count}段</span>
    </div>`).join('');
  $('reader-juans').innerHTML = html || '<div class="muted small" style="padding:10px">无匹配卷次</div>';
  $$('#reader-juans .rl-item').forEach(el => {
    el.onclick = () => loadReaderBatch({ juan_no: parseInt(el.dataset.jn, 10), replace: true, scrollMode: 'top' });
  });
}

function renderReaderOutlines() {
  const det = state.reader.detail;
  if (!det) return;
  const filter = $('reader-nav-filter').value.trim().toLowerCase();
  const list = (det.outlines || []).filter(o => !filter || o.title.toLowerCase().includes(filter));
  $('reader-outlines').innerHTML = list.length ? list.map(o => `
    <div class="rl-item" data-pid="${o.passage_id}" data-lv="${o.level}" style="padding-left:${8 + Math.min(4, o.level - 1) * 12}px" title="${esc(o.title)}">
      <span class="rl-outline-title">${o.level <= 1 ? '◆ ' : '· '}${esc(o.title)}</span>
    </div>`).join('') : '<div class="muted small" style="padding:10px">该文献未标注章节标题，可直接浏览卷次</div>';
  $$('#reader-outlines .rl-item').forEach(el => {
    el.onclick = () => loadReaderBatch({ start_id: parseInt(el.dataset.pid, 10), replace: true, scrollMode: 'target' });
  });
}

function renderReaderParts() {
  const det = state.reader.detail;
  if (!det) return;
  const curID = state.reader.docId;
  $('reader-parts').innerHTML = (det.parts || []).map(p =>
    `<div class="rl-item ${p.id === curID ? 'active' : ''}" data-did="${p.id}" title="${esc(p.title)}">
      <span>${esc(p.vol_code)} · 卷${p.juan_min}-${p.juan_max}</span>
    </div>`).join('');
  $$('#reader-parts .rl-item').forEach(el => {
    el.onclick = () => openReader({ doc_id: parseInt(el.dataset.did, 10) });
  });
  const idx = (det.parts || []).findIndex(p => p.id === curID);
  $('btn-prev-part').disabled = idx <= 0;
  $('btn-next-part').disabled = idx < 0 || idx >= (det.parts || []).length - 1;
}

async function loadReaderBatch({ start_id = 0, juan_no = -1, after_id = 0, before_id = 0, replace = true, scrollMode = 'top', hl }) {
  const r = state.reader;
  if (!r.docId || r.loading) return;
  r.loading = true;
  const p = new URLSearchParams({ doc_id: r.docId, limit: 80, notes: 1 });
  if (juan_no > 0) p.set('juan_no', juan_no);
  if (start_id > 0) p.set('start_id', start_id);
  if (after_id > 0) p.set('after_id', after_id);
  if (before_id > 0) p.set('before_id', before_id);
  if (hl !== undefined) r.hl = hl;

  try {
    const res = await api('/api/passages?' + p.toString());
    r.currentJuan = res.current_juan || null;
    r.prevJuan = res.prev_juan || null;
    r.nextJuan = res.next_juan || null;
    if (replace) {
      r.passages = res.passages || [];
      r.notes = res.notes || {};
      r.lastBeforeId = r.passages.length ? r.passages[0].id : 0;
    } else {
      const seen = new Set(r.passages.map(x => x.id));
      for (const it of (res.passages || [])) if (!seen.has(it.id)) r.passages.push(it);
      Object.assign(r.notes, res.notes || {});
    }
    renderReaderHeader();
    renderReaderPassages(start_id);
    renderNotesPanel();
    updateReaderControls();

    const sc = $('reader-scroll');
    if (scrollMode === 'target' && start_id > 0) {
      setTimeout(() => {
        const target = document.querySelector(`.passage[data-pid="${start_id}"]`) || document.querySelector(`.passage[data-pid]`);
        if (target) {
          target.scrollIntoView({ block: 'center', behavior: 'smooth' });
          target.classList.add('hl-flash');
          setTimeout(() => target.classList.remove('hl-flash'), 3500);
        }
      }, 80);
    } else if (scrollMode === 'bottom') {
      sc.scrollTop = sc.scrollHeight;
    } else if (scrollMode === 'top') {
      sc.scrollTop = 0;
    }
  } catch (e) {
    toast('加载经文失败：' + e.message, 'error');
  } finally { r.loading = false; }
}

function renderReaderHeader() {
  const det = state.reader.detail;
  if (!det) return;
  const doc = det.document;
  const cj = state.reader.currentJuan;
  $('rhi-title-target')?.remove();
  $('reader-header-info').innerHTML = `
    <div class="rhi-title" id="rhi-title-target" title="点击查看完整典籍著录">${esc(doc.title)}</div>
    <div class="rhi-byline">${esc(doc.orig_byline || doc.byline || '')}</div>
    <div class="rhi-meta">
      <span>${esc(doc.file_id)}（经号 ${esc(doc.work_id)}）</span>
      <span>${esc(doc.vol_code)} 册</span>
      ${cj ? `<span>当前：${esc(cj.label)}</span>` : ''}
      ${doc.category ? `<span>${esc(doc.category)}</span>` : ''}
    </div>`;
  $('rhi-title-target').onclick = () => openDocDetailModal(doc.id);
  $('reader-juan-select').value = cj ? String(cj.juan_no) : '';
  renderReaderJuans();
}

// Safe rendering of rune-indexed spans and note markers (surrogate-safe via Array.from)
function renderPassageContent(container, p, terms) {
  const chars = Array.from(p.text || '');
  const len = chars.length;
  let spans = [];
  let marks = [];
  try { if (p.spans) spans = JSON.parse(p.spans); } catch (_) {}
  try { if (p.markers) marks = JSON.parse(p.markers); } catch (_) {}

  // Normalize span intervals in rune indices
  const cleanSpans = (Array.isArray(spans) ? spans : []).map(s => [Number(s[0]) || 0, Number(s[1]) || 0]).filter(s => s[1] > s[0]).sort((a, b) => a[0] - b[0]);
  const markAt = new Map();
  (Array.isArray(marks) ? marks : []).forEach(m => {
    const pos = Math.max(0, Math.min(len, Number(m[0]) || 0));
    if (!markAt.has(pos)) markAt.set(pos, []);
    markAt.get(pos).push(...String(m[1] || '').split(',').filter(Boolean));
  });

  // Build boundary positions
  const bounds = new Set([0, len]);
  cleanSpans.forEach(([s, e]) => { bounds.add(Math.max(0, Math.min(len, s))); bounds.add(Math.max(0, Math.min(len, e))); });
  markAt.forEach((_, pos) => bounds.add(pos));
  const sorted = Array.from(bounds).sort((a, b) => a - b);

  let noteCounterInPassage = 0;
  for (let bi = 0; bi < sorted.length; bi++) {
    const a = sorted[bi];
    if (markAt.has(a)) {
      const codes = markAt.get(a).filter(c => state.reader.notes[c]);
      if (codes.length) {
        noteCounterInPassage++;
        const btn = document.createElement('span');
        btn.className = 'note-anchor';
        btn.dataset.codes = codes.join(',');
        btn.dataset.pid = p.id;
        btn.title = '点击查看校注（' + codes.length + ' 条）';
        btn.textContent = String(noteCounterInPassage);
        container.appendChild(btn);
      }
    }
    if (bi === sorted.length - 1) break;
    const b = sorted[bi + 1];
    if (b <= a) continue;
    // Check if inside an inline span
    const inSpan = cleanSpans.some(s => a >= s[0] && b <= s[1]);
    const seg = chars.slice(a, b).join('');
    if (inSpan) {
      const sp = document.createElement('span');
      sp.className = 'inline-note';
      appendHighlighted(sp, seg, terms);
      container.appendChild(sp);
    } else {
      appendHighlighted(container, seg, terms);
    }
  }
}

function appendHighlighted(parent, text, terms) {
  if (!terms || !terms.length) { parent.appendChild(document.createTextNode(text)); return; }
  // Highlight terms of >=2 chars to keep single-char searches readable in full context
  const usable = terms.filter(t => Array.from(t).length >= 2 && text.includes(t));
  if (!usable.length) { parent.appendChild(document.createTextNode(text)); return; }
  let rest = text;
  while (rest.length) {
    let earliest = -1, chosen = '';
    for (const t of usable) {
      const idx = rest.indexOf(t);
      if (idx >= 0 && (earliest < 0 || idx < earliest || (idx === earliest && t.length > chosen.length))) { earliest = idx; chosen = t; }
    }
    if (earliest < 0) { parent.appendChild(document.createTextNode(rest)); break; }
    if (earliest > 0) parent.appendChild(document.createTextNode(rest.slice(0, earliest)));
    const m = document.createElement('mark');
    m.textContent = chosen;
    parent.appendChild(m);
    rest = rest.slice(earliest + chosen.length);
  }
}

function renderReaderPassages(highlightPid = 0) {
  const r = state.reader;
  const box = $('passage-list');
  box.innerHTML = '';
  const terms = (r.hl || '').split(/[\s,，;；]+/).filter(Boolean);
  for (const p of r.passages) {
    const div = document.createElement('div');
    div.className = 'passage kind-' + (p.kind || 'p') + (p.kind === 'head' ? ' lv' + Math.min(6, Math.max(1, p.level || 1)) : '');
    div.dataset.pid = p.id;
    div.dataset.juan = p.juan_no;

    const lr = document.createElement('span');
    lr.className = 'line-ref';
    lr.dataset.ref = p.ref || '';
    lr.title = '点击复制行首引用：' + (p.ref || '');
    lr.textContent = p.line ? `[${p.line}]` : (p.page ? `[${p.page}]` : '');
    div.appendChild(lr);

    renderPassageContent(div, p, terms);
    box.appendChild(div);
  }
  applyReaderPrefsUI();
  renderNoteAnchorsIndex();
}

function renderNoteAnchorsIndex() {
  // Make sequential numbering continuous across all rendered passages for classic scholarly feel
  let n = 0;
  $$('#passage-list .note-anchor').forEach(el => { n++; el.textContent = n; });
}

function renderNotesPanel() {
  const r = state.reader;
  const referenced = [];
  const seen = new Set();
  for (const p of r.passages) {
    if (!p.markers) continue;
    try {
      for (const m of JSON.parse(p.markers)) {
        String(m[1] || '').split(',').forEach(c => {
          if (c && r.notes[c] && !seen.has(c)) { seen.add(c); referenced.push(c); }
        });
      }
    } catch (_) {}
  }
  const nf = r.noteFilter;
  const filtered = referenced.filter(k => {
    const n = r.notes[k];
    const t = n.type || '';
    if (nf === 'all') return true;
    if (nf === 'orig') return t === 'orig';
    if (nf === 'mod') return t === 'mod';
    if (nf === 'app') return t === 'app';
    return true;
  });

  const typeLabel = (t) => {
    if (t === 'orig') return ['原书校注', 'ni-type-orig'];
    if (t === 'mod') return ['CBETA 校注', 'ni-type-mod'];
    if (t === 'add') return ['增补校记', 'ni-type-mod'];
    if (t === 'app') return ['版本异文', 'ni-type-app'];
    return [t || '校注', 'ni-type-orig'];
  };
  if (!filtered.length) {
    $('notes-list-body').innerHTML = `<div class="muted small" style="padding:14px">当前页段暂未引用校注条目。<br>可点击「校注」按钮或翻页查看其他段落。</div>`;
    return;
  }
  $('notes-list-body').innerHTML = filtered.map(k => {
    const n = r.notes[k];
    const [lbl, cls] = typeLabel(n.type);
    return `<div class="note-item" data-nkey="${esc(k)}" id="ni-${encodeURIComponent(k)}">
      <div class="ni-head"><span class="${cls}">卍 ${lbl}</span><span class="muted">编号 ${esc(n.n || '')}</span></div>
      <div class="ni-text">${esc(n.text)}</div>
    </div>`;
  }).join('');
}

function updateReaderControls() {
  const r = state.reader;
  $('btn-prev-juan').disabled = (r.prevJuan === null || r.prevJuan === undefined);
  $('btn-next-juan').disabled = (r.nextJuan === null || r.nextJuan === undefined);
  const last = r.passages.length ? r.passages[r.passages.length - 1] : null;
  const endReached = r.currentJuan && last && last.id >= r.currentJuan.end_id;
  $('btn-reader-next-page').textContent = endReached && r.nextJuan != null ? '下一卷 →' : '下一页 →';
  if (r.currentJuan && r.passages.length) {
    const totalC = Number(r.currentJuan.char_count || 1);
    const pos = Math.min(100, Math.round((r.passages.length / Math.max(1, r.currentJuan.passage_count || 1)) * 100));
    $('reader-page-pos').textContent = `本批 ${r.passages.length} 段 · 本卷进度约 ${pos}%`;
    $('reader-progress-fill').style.width = pos + '%';
  } else {
    $('reader-page-pos').textContent = '';
  }
}

function showNotePopover(anchorEl, codesStr, noteIndex) {
  const pop = $('note-popover');
  const codes = codesStr.split(',').filter(Boolean);
  const entries = codes.map(c => ({ c, n: state.reader.notes[c] })).filter(x => x.n);
  if (!entries.length) return;
  pop.innerHTML = `<div class="np-head"><span>卍 校勘注疏（第 ${noteIndex} 处 · ${entries.length} 条）</span><button class="icon-btn sm" id="np-close">×</button></div>
    <div class="np-body">${entries.map(({ c, n }) => `<div class="np-entry"><span class="badge ${n.type === 'orig' ? '' : 'jade'}">${esc(noteTypeCN(n.type))}</span> ${esc(n.text)}</div>`).join('')}</div>`;
  const rect = anchorEl.getBoundingClientRect();
  let left = Math.min(window.innerWidth - 400, Math.max(12, rect.left - 160));
  let top = rect.bottom + 10;
  if (top + 260 > window.innerHeight) top = Math.max(12, rect.top - 300);
  pop.style.left = left + 'px';
  pop.style.top = top + 'px';
  pop.classList.remove('hidden');
  $('np-close').onclick = (e) => { e.stopPropagation(); pop.classList.add('hidden'); };

  // Highlight notes in right sidebar too
  openNotesPanel(true);
  setTimeout(() => {
    codes.forEach(c => {
      const el = $('ni-' + encodeURIComponent(c));
      if (el) {
        el.classList.add('flash');
        setTimeout(() => el.classList.remove('flash'), 2600);
      }
    });
    const first = $('ni-' + encodeURIComponent(codes[0]));
    if (first) first.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  }, 60);
}

function noteTypeCN(t) {
  return { orig: '原书校注', mod: 'CBETA校注', add: '增补校记', app: '版本异文' }[t] || (t || '校注');
}

function openNotesPanel(show) {
  $('reader-notes').classList.toggle('hidden', !show);
  $('view-reader').classList.toggle('with-notes', show);
}

function toggleReaderPanel(which) {
  if (which === 'left') {
    $('view-reader').classList.toggle('no-left');
  } else if (which === 'notes') {
    const cur = !$('reader-notes').classList.contains('hidden');
    openNotesPanel(!cur);
  }
}
window.toggleReaderPanel = toggleReaderPanel;

async function nextReaderPage(fromButton) {
  const r = state.reader;
  const last = r.passages[r.passages.length - 1];
  if (!last) return;
  const endReached = r.currentJuan && last.id >= r.currentJuan.end_id;
  if (endReached && r.nextJuan != null && fromButton) {
    await loadReaderBatch({ juan_no: parseInt(r.nextJuan, 10), replace: true, scrollMode: 'top' });
    return;
  }
  await loadReaderBatch({ after_id: last.id, replace: !r.continuous, scrollMode: r.continuous ? 'keep' : 'top' });
}

async function prevReaderPage() {
  const r = state.reader;
  const first = r.passages[0];
  if (!first) return;
  await loadReaderBatch({ before_id: first.id, replace: true, scrollMode: 'bottom' });
}

// Bookmark modal state
let pendingBookmark = null;
function openBookmarkModal() {
  const r = state.reader;
  if (!r.detail || !r.passages.length) { toast('请先打开经卷再添加书签', 'error'); return; }
  // Pick the passage nearest top of reader viewport
  const scRect = $('reader-scroll').getBoundingClientRect();
  let chosen = r.passages[0];
  for (const el of $$('#passage-list .passage')) {
    if (el.getBoundingClientRect().bottom > scRect.top + 120) {
      const found = r.passages.find(p => String(p.id) === el.dataset.pid);
      if (found) chosen = found;
      break;
    }
  }
  const doc = r.detail.document;
  pendingBookmark = {
    doc_id: doc.id, title: doc.title, work_id: doc.work_id, file_id: doc.file_id,
    passage_id: chosen.id, juan_no: chosen.juan_no, snippet: chosen.text.slice(0, 120), ts: Date.now()
  };
  $('bm-preview-box').innerHTML = `<b>${esc(doc.title)}</b>（卷 ${chosen.juan_no}）<br>${esc(chosen.text.slice(0, 90))}${chosen.text.length > 90 ? '…' : ''}`;
  $('bm-note-input').value = '';
  $('bookmark-note-modal').classList.remove('hidden');
  setTimeout(() => $('bm-note-input').focus(), 60);
}

function saveBookmark() {
  if (!pendingBookmark) return;
  pendingBookmark.note = $('bm-note-input').value.trim();
  const arr = store.get('cz_bookmarks', []);
  arr.unshift(pendingBookmark);
  store.set('cz_bookmarks', arr.slice(0, 500));
  $('bookmark-note-modal').classList.add('hidden');
  playBell();
  toast('已收入「法宝 · 书签」，随时可回顾');
}

function recordHistory(doc) {
  const arr = store.get('cz_history', []);
  const filtered = arr.filter(x => x.doc_id !== doc.id);
  filtered.unshift({ doc_id: doc.id, title: doc.title, byline: doc.byline, work_id: doc.work_id, ts: Date.now() });
  store.set('cz_history', filtered.slice(0, 120));
}

function renderBookmarks() {
  $$('#bm-tabs button').forEach(b => b.classList.toggle('active', b.dataset.bmtab === state.bmTab));
  const box = $('bm-list');
  if (state.bmTab === 'marks') {
    const arr = store.get('cz_bookmarks', []);
    if (!arr.length) { box.innerHTML = `<div class="empty-state"><div class="es-sym">卍</div><h3>尚无书签</h3><p class="muted">阅读时按 B 或点击「☆」即可收藏经句并撰写心得。</p></div>`; return; }
    box.innerHTML = arr.map((m, i) => `
      <div class="bm-card">
        <div class="bm-card-head"><span class="bm-card-title">${esc(m.title)} · 卷 ${m.juan_no}</span><span class="muted small">${new Date(m.ts).toLocaleString()}</span></div>
        <div class="bm-card-text">${esc(m.snippet)}${m.snippet && m.snippet.length >= 120 ? '…' : ''}</div>
        ${m.note ? `<div class="bm-card-note">心得：${esc(m.note)}</div>` : ''}
        <div class="bm-card-foot">
          <span>${esc(m.file_id)} · 段落 #${m.passage_id}</span>
          <div style="display:flex;gap:8px"><button class="btn btn-gold btn-xs" data-go="${i}">回到此处</button><button class="btn btn-ghost btn-xs" data-del="${i}">删除</button></div>
        </div>
      </div>`).join('');
    box.querySelectorAll('[data-go]').forEach(b => b.onclick = () => {
      const m = arr[parseInt(b.dataset.go, 10)];
      openReader({ doc_id: m.doc_id, start_id: m.passage_id });
    });
    box.querySelectorAll('[data-del]').forEach(b => b.onclick = () => {
      const idx = parseInt(b.dataset.del, 10);
      const cur = store.get('cz_bookmarks', []);
      cur.splice(idx, 1);
      store.set('cz_bookmarks', cur);
      renderBookmarks();
    });
  } else if (state.bmTab === 'history') {
    const arr = store.get('cz_history', []);
    if (!arr.length) { box.innerHTML = `<div class="empty-state"><h3>暂无阅读足迹</h3></div>`; return; }
    box.innerHTML = arr.map(h => `
      <div class="bm-card" style="cursor:pointer" data-did="${h.doc_id}">
        <div class="bm-card-head"><span class="bm-card-title">${esc(h.title)}</span><span class="muted small">${new Date(h.ts).toLocaleString()}</span></div>
        <div class="muted small">${esc(h.byline || '')} · ${esc(h.work_id)}</div>
      </div>`).join('');
    box.querySelectorAll('.bm-card').forEach(el => el.onclick = () => openReader({ doc_id: parseInt(el.dataset.did, 10) }));
  } else {
    const arr = store.get('cz_searches', []);
    if (!arr.length) { box.innerHTML = `<div class="empty-state"><h3>暂无检索历史</h3></div>`; return; }
    box.innerHTML = arr.map(s => `
      <div class="bm-card" style="cursor:pointer" data-q="${esc(s.q)}" data-scope="${esc(s.scope || 'text')}" data-mode="${esc(s.mode || 'phrase')}">
        <div class="bm-card-head"><span class="bm-card-title">「${esc(s.q)}」</span><span class="muted small">${s.scope === 'title' ? '经名/作者' : '全文'} · ${new Date(s.ts).toLocaleTimeString()}</span></div>
      </div>`).join('');
    box.querySelectorAll('.bm-card').forEach(el => el.onclick = () => {
      $('search-input').value = el.dataset.q;
      setSearchScope(el.dataset.scope);
      setSearchMode(el.dataset.mode);
      nav('search');
      runSearch({ resetPage: true });
    });
  }
}

// ---------- Helpers ----------
async function copyText(text) {
  if (!text) return;
  try {
    await navigator.clipboard.writeText(text);
    toast('已复制：' + text, 'ok', 2000);
  } catch (_) {
    const ta = document.createElement('textarea');
    ta.value = text; document.body.appendChild(ta); ta.select();
    document.execCommand('copy'); ta.remove();
    toast('已复制：' + text, 'ok', 2000);
  }
}

// ---------- Event Bindings ----------
function bindEvents() {
  // Nav
  $$('[data-nav]').forEach(el => el.addEventListener('click', () => nav(el.dataset.nav)));

  // Top actions
  $('btn-theme').onclick = () => {
    state.theme = state.theme === 'dark' ? 'light' : 'dark';
    store.set('cz_theme', state.theme);
    applyThemeAndLangUI();
  };
  $('btn-lang').onclick = switchLang;
  $('btn-sound').onclick = () => {
    state.sound = !state.sound;
    store.set('cz_sound', state.sound);
    applyThemeAndLangUI();
    if (state.sound) { playBell(); toast('磬声已开启：抽签与收藏时将响起清越梵磬'); }
    else toast('磬声已关闭');
  };
  $('btn-open-settings').onclick = () => openSettings('db');
  $('conc-pill').onclick = () => openSettings('conc');
  $('net-pill').onclick = () => openSettings('net');
  $('btn-open-browser').onclick = () => openLocalBrowserAction('browser');

  // Settings tabs & fields
  $$('#settings-tabs button').forEach(b => b.onclick = () => switchSettingsTab(b.dataset.stab));
  $('btn-apply-listen').onclick = applyListenSettings;
  $$('[data-hostpreset]').forEach(b => b.onclick = () => { $('cfg-host').value = b.dataset.hostpreset; });
  $('btn-open-default-browser').onclick = () => openLocalBrowserAction('browser');
  $('btn-open-app-window').onclick = () => openLocalBrowserAction('app');
  $('btn-open-new-tab').onclick = () => window.open(location.origin + '/', '_blank');
  $('settings-modal').addEventListener('click', e => { if (e.target === $('settings-modal')) closeSettings(); });
  $('detail-modal').addEventListener('click', e => { if (e.target === $('detail-modal')) $('detail-modal').classList.add('hidden'); });
  $('bookmark-note-modal').addEventListener('click', e => { if (e.target === $('bookmark-note-modal')) $('bookmark-note-modal').classList.add('hidden'); });

  ['cfg-query-conc', 'cfg-max-open', 'cfg-cache-mb'].forEach(id => {
    $(id).addEventListener('input', () => { $('val-' + id.slice(4)).textContent = $(id).value; });
  });
  $('btn-save-conc').onclick = saveConcurrencySettings;
  $('btn-refresh-status').onclick = () => refreshStatus(true).then(s => s && renderRuntimeStats(s));
  $('btn-discover-db').onclick = discoverDatabases;
  $('discover-select').onchange = () => { if ($('discover-select').value) $('cfg-db-path').value = $('discover-select').value; };
  $('btn-load-db').onclick = () => loadDatabase($('cfg-db-path').value);

  $('btn-pick-db').onclick = async () => {
    const btn = $('btn-pick-db');
    btn.disabled = true;
    try {
      toast('请在置顶的系统对话框中选择 .db 数据库文件…', 'ok', 2600);
      const r = await api('/api/dialog/pick-db', { method: 'POST', body: '{}' });
      if (!r.cancelled && r.path) {
        $('cfg-db-path').value = r.path;
        if ($('chk-pick-autoload').checked) await loadDatabase(r.path);
        else toast('已选择数据库路径，点击「载入数据库」生效');
      }
    } catch (e) { toast('选择文件失败：' + e.message, 'error'); }
    finally { btn.disabled = false; }
  };

  $('btn-shutdown-server').onclick = async () => {
    if (!confirm('确定安全关闭 CBETA-Zen 后端服务吗？（未保存到后端的浏览器书签不会丢失）')) return;
    try { await api('/api/shutdown', { method: 'POST', body: '{}' }); } catch (_) {}
    $('settings-modal').classList.add('hidden');
    $('server-closed-screen').classList.remove('hidden');
  };

  // Build buttons
  $('btn-pick-repo').onclick = async () => {
    try {
      const r = await api('/api/dialog/pick-dir', { method: 'POST', body: JSON.stringify({ initial_dir: $('bld-repo').value }) });
      if (r.path) $('bld-repo').value = r.path;
    } catch (e) { toast('选择目录失败：' + e.message, 'error'); }
  };
  $('btn-bld-start').onclick = async () => {
    const payload = { repo_root: $('bld-repo').value.trim(), meta_root: $('bld-meta').value.trim(), out_path: $('bld-out').value.trim(), workers: parseInt($('bld-workers').value || '3', 10) };
    if (!confirm(`确认从 ${payload.repo_root} 全量构建到 ${payload.out_path} 吗？\n旧数据库文件会在新库构建并校验成功后原子替换。`)) return;
    try {
      await api('/api/build/start', { method: 'POST', body: JSON.stringify(payload) });
      $('bld-log').dataset.lc = '-1';
      toast('后台全量构建已启动，可留在本页查看实时日志');
      const bs = await api('/api/build/status');
      renderBuildStatus(bs, true);
    } catch (e) { toast('启动构建失败：' + e.message, 'error'); }
  };
  $('btn-bld-cancel').onclick = async () => {
    try { await api('/api/build/cancel', { method: 'POST', body: '{}' }); toast('已发送停止构建信号'); } catch (e) { toast(e.message, 'error'); }
  };
  $('btn-bld-open').onclick = () => {
    const p = $('btn-bld-open').dataset.out || $('bld-out').value;
    loadDatabase(p).then(() => switchSettingsTab('db'));
  };

  // Hero
  $$('.hscope').forEach(b => b.onclick = () => {
    $$('.hscope').forEach(x => x.classList.remove('active'));
    b.classList.add('active');
    state.heroScope = b.dataset.hscope;
  });
  const heroSubmit = () => {
    const q = $('hero-search-input').value.trim();
    if (!q) return;
    $('search-input').value = q;
    setSearchScope(state.heroScope);
    nav('search');
    runSearch({ resetPage: true });
  };
  $('hero-search-btn').onclick = heroSubmit;
  $('hero-search-input').addEventListener('keydown', e => { if (e.key === 'Enter') heroSubmit(); });
  $('hero-suggest').addEventListener('click', e => {
    const b = e.target.closest('button[data-q]');
    if (!b) return;
    $('search-input').value = b.dataset.q;
    setSearchScope('text');
    nav('search');
    runSearch({ resetPage: true });
  });

  // Home dynamic delegations
  $('home-canon-chart').addEventListener('click', e => {
    const row = e.target.closest('[data-canon]');
    if (!row) return;
    switchLibraryTab('canon');
    nav('library');
    selectLibraryCanon(row.dataset.canon);
  });
  $('home-category-bars').addEventListener('click', e => {
    const p = e.target.closest('[data-cat]');
    if (!p) return;
    nav('library');
    switchLibraryTab('category');
    selectCategoryTag(p.dataset.cat);
  });
  $('home-authors').addEventListener('click', e => {
    const b = e.target.closest('[data-author]');
    if (!b) return;
    $('search-input').value = b.dataset.author;
    setSearchScope('title');
    setSearchMode('and');
    nav('search');
    runSearch({ resetPage: true });
  });
  $('btn-random-quote').onclick = () => { playWoodFish(); loadQuote(); };
  $('btn-quote-read').onclick = () => {
    if (state.currentQuote) openReader({ doc_id: state.currentQuote.passage.doc_id, start_id: state.currentQuote.passage.id });
    else locateRef('T0251');
  };

  // Search events
  $$('#search-mode-seg button').forEach(b => b.onclick = () => setSearchMode(b.dataset.mode));
  $$('#search-scope-seg button').forEach(b => b.onclick = () => setSearchScope(b.dataset.scope));
  $('search-input').addEventListener('keydown', e => {
    if (e.key === 'Enter') { $('search-history-pop').classList.add('hidden'); runSearch({ resetPage: true }); }
  });
  $('search-input').addEventListener('focus', showSearchHistoryPop);
  $('search-input').addEventListener('blur', () => setTimeout(() => $('search-history-pop').classList.add('hidden'), 150));
  $('btn-clear-search').onclick = () => { $('search-input').value = ''; $('search-input').focus(); };
  $('btn-run-search').onclick = () => runSearch({ resetPage: true });
  $('search-quick-words').addEventListener('click', e => {
    const b = e.target.closest('button[data-q]');
    if (!b) return;
    $('search-input').value = b.dataset.q;
    runSearch({ resetPage: true });
  });
  $('btn-locate').onclick = () => locateRef($('locate-input').value);
  $('locate-input').addEventListener('keydown', e => { if (e.key === 'Enter') locateRef($('locate-input').value); });
  $('btn-export-csv').onclick = () => {
    const params = collectSearchParams();
    if (!params.q) { toast('请先输入检索关键词', 'error'); return; }
    const usp = new URLSearchParams();
    Object.entries(params).forEach(([k, v]) => { if (v !== '' && v !== null) usp.set(k, v); });
    window.open('/api/export/search.csv?' + usp.toString(), '_blank');
  };

  $('filter-canons').addEventListener('click', e => {
    const chip = e.target.closest('.canon-chip');
    if (!chip) return;
    const code = chip.dataset.code;
    if (state.search.selectedCanons.has(code)) state.search.selectedCanons.delete(code);
    else state.search.selectedCanons.add(code);
    chip.classList.toggle('active');
  });
  $('filter-dynasties').addEventListener('click', e => {
    const b = e.target.closest('button[data-dyn]');
    if (!b) return;
    state.search.dynasty = b.dataset.dyn;
    $$('#filter-dynasties button').forEach(x => x.classList.toggle('active', x === b));
  });
  document.querySelector('#filter-dynasties button[data-dyn=""]').classList.add('active');
  $('btn-pick-cur-doc').onclick = () => {
    if (state.reader.detail) {
      $('filter-work').value = state.reader.detail.document.work_id;
      toast('已限定为当前经：' + state.reader.detail.document.work_id);
    } else toast('当前尚未打开经卷', 'error');
  };
  $('btn-reset-filters').onclick = () => {
    state.search.selectedCanons.clear();
    state.search.dynasty = '';
    renderCanonFilterChips();
    $('filter-category').value = '';
    $('filter-work').value = ''; $('filter-doc').value = '';
    $('filter-year-from').value = ''; $('filter-year-to').value = '';
    $('filter-body-only').checked = true;
    $$('#filter-dynasties button').forEach((x, i) => x.classList.toggle('active', i === 0));
    toast('检索边界已重置');
  };
  $('btn-search-prev').onclick = () => {
    if (state.search.pageIndex > 0) {
      state.search.pageIndex--;
      runSearch({ resetPage: false });
    }
  };
  $('btn-search-next').onclick = () => {
    state.search.pageIndex++;
    runSearch({ resetPage: false });
  };
  $('chk-compact').onchange = () => $('search-results').classList.toggle('compact', $('chk-compact').checked);
  $('search-results').addEventListener('click', e => {
    const cp = e.target.closest('[data-copy]');
    if (cp) { copyText(cp.dataset.copy); }
  });

  // Library tabs & filters
  $$('#lib-tabs button').forEach(b => b.onclick = () => switchLibraryTab(b.dataset.libtab));
  $('lib-canon-cards').addEventListener('click', e => {
    const c = e.target.closest('.canon-card');
    if (c) selectLibraryCanon(c.dataset.code);
  });
  $('lib-volume-pills').addEventListener('click', e => {
    const v = e.target.closest('.vol-pill');
    if (!v) return;
    $$('#lib-volume-pills .vol-pill').forEach(x => x.classList.toggle('active', x === v));
    state.lib.vol = v.dataset.vol;
    state.lib.page = 1;
    loadLibraryDocs();
  });
  $('btn-lib-filter').onclick = () => { state.lib.page = 1; loadLibraryDocs(); };
  $('lib-doc-q').addEventListener('keydown', e => { if (e.key === 'Enter') { state.lib.page = 1; loadLibraryDocs(); } });
  $('btn-lib-prev').onclick = () => { if (state.lib.page > 1) { state.lib.page--; loadLibraryDocs(); } };
  $('btn-lib-next').onclick = () => { state.lib.page++; loadLibraryDocs(); };

  $('btn-bulei-prev').onclick = () => { if (state.lib.buleiPage > 1) { state.lib.buleiPage--; loadBuleiDocs(); } };
  $('btn-bulei-next').onclick = () => { state.lib.buleiPage++; loadBuleiDocs(); };

  $('lib-cat-cards').addEventListener('click', e => {
    const c = e.target.closest('[data-cat]');
    if (c) selectCategoryTag(c.dataset.cat);
  });
  $('btn-cat-prev').onclick = () => { if (state.lib.catPage > 1) { state.lib.catPage--; loadCategoryDocs(); } };
  $('btn-cat-next').onclick = () => { state.lib.catPage++; loadCategoryDocs(); };

  $('btn-lib-jump').onclick = () => locateRef($('lib-jump-input').value);
  $('lib-jump-input').addEventListener('keydown', e => { if (e.key === 'Enter') locateRef($('lib-jump-input').value); });
  document.querySelector('.jump-examples').addEventListener('click', e => {
    const b = e.target.closest('[data-ref]');
    if (b) { $('lib-jump-input').value = b.dataset.ref; locateRef(b.dataset.ref); }
  });

  // Famous sutras
  const famous = [
    ['T0251', '般若波羅蜜多心經', '唐 · 玄奘譯 · 1卷 · 般若部類'],
    ['T0235', '金剛般若波羅蜜經', '後秦 · 鳩摩羅什譯 · 1卷'],
    ['T0262', '妙法蓮華經', '後秦 · 鳩摩羅什譯 · 7卷 · 法華部類'],
    ['T0279', '大方廣佛華嚴經（八十華嚴）', '唐 · 實叉難陀譯 · 80卷'],
    ['T0374', '大般涅槃經（北本）', '北涼 · 曇無讖譯 · 40卷'],
    ['T0099', '雜阿含經', '劉宋 · 求那跋陀羅譯 · 50卷'],
    ['T0210', '法句經', '吳 · 維祇難等譯 · 2卷'],
    ['T1509', '大智度論', '龍樹菩薩造 · 鳩摩羅什譯 · 100卷'],
    ['T2005', '景德傳燈錄', '宋 · 道原撰 · 30卷 · 禪宗部類'],
    ['T2016', '宗鏡錄', '宋 · 延壽集 · 100卷'],
    ['T1545', '阿毗達磨大毗婆沙論', '唐 · 玄奘譯 · 200卷'],
    ['T0220', '大般若波羅蜜多經', '唐 · 玄奘譯 · 600卷（跨三冊）']
  ];
  $('famous-sutras').innerHTML = famous.map(([id, t, sub]) => `
    <div class="doc-card" data-ref="${id}">
      <div class="dc-title">${t}</div>
      <div class="dc-meta">${sub}</div>
      <div class="dc-foot"><span>${id}</span><span>入藏阅读 →</span></div>
    </div>`).join('');
  $('famous-sutras').addEventListener('click', e => {
    const c = e.target.closest('[data-ref]');
    if (c) locateRef(c.dataset.ref);
  });

  // Reader events
  $('btn-vertical').onclick = () => {
    state.reader.vertical = !state.reader.vertical;
    applyReaderPrefsUI();
  };
  $('btn-toggle-lineref').onclick = () => {
    state.reader.showLineRef = !state.reader.showLineRef;
    store.set('cz_lineref', state.reader.showLineRef);
    applyLineRefUI();
  };
  applyLineRefUI();

  $('btn-toggle-notes').onclick = () => {
    const hide = !document.body.classList.contains('hide-notes');
    document.body.classList.toggle('hide-notes', hide);
    $('btn-toggle-notes').classList.toggle('active', !hide);
    if (!hide) openNotesPanel(true);
  };
  $('btn-toggle-inline').onclick = () => {
    const hide = !document.body.classList.contains('hide-inline');
    document.body.classList.toggle('hide-inline', hide);
    $('btn-toggle-inline').classList.toggle('active', !hide);
  };
  $('btn-reader-continuous').onclick = () => {
    state.reader.continuous = !state.reader.continuous;
    applyReaderPrefsUI();
    toast(state.reader.continuous ? '连读模式已开启：滚动到底部将自动追加后续段落' : '连读模式已关闭：使用分页按钮浏览');
  };
  $('btn-font-dec').onclick = () => { state.reader.rfont = Math.max(15, state.reader.rfont - 2); applyReaderPrefsUI(); };
  $('btn-font-inc').onclick = () => { state.reader.rfont = Math.min(36, state.reader.rfont + 2); applyReaderPrefsUI(); };
  $$('.paper-dot').forEach(b => b.onclick = () => {
    $$('.paper-dot').forEach(x => x.classList.remove('active'));
    b.classList.add('active');
    $('reader-frame').dataset.rt = b.dataset.ptheme;
  });

  $$('.reader-ltabs button').forEach(b => b.onclick = () => {
    state.reader.rtab = b.dataset.rtab;
    $$('.reader-ltabs button').forEach(x => x.classList.toggle('active', x === b));
    $('reader-juans').classList.toggle('hidden', state.reader.rtab !== 'juan');
    $('reader-outlines').classList.toggle('hidden', state.reader.rtab !== 'outline');
    $('reader-parts').classList.toggle('hidden', state.reader.rtab !== 'parts');
  });
  $('reader-nav-filter').addEventListener('input', () => { renderReaderJuans(); renderReaderOutlines(); });

  $('reader-juan-select').onchange = () => {
    const jn = parseInt($('reader-juan-select').value, 10);
    if (jn > 0) loadReaderBatch({ juan_no: jn, replace: true, scrollMode: 'top' });
  };
  $('btn-prev-juan').onclick = () => {
    if (state.reader.prevJuan != null) loadReaderBatch({ juan_no: parseInt(state.reader.prevJuan, 10), replace: true, scrollMode: 'top' });
  };
  $('btn-next-juan').onclick = () => {
    if (state.reader.nextJuan != null) loadReaderBatch({ juan_no: parseInt(state.reader.nextJuan, 10), replace: true, scrollMode: 'top' });
  };
  $('btn-prev-part').onclick = () => {
    const det = state.reader.detail;
    if (!det) return;
    const idx = det.parts.findIndex(p => p.id === state.reader.docId);
    if (idx > 0) openReader({ doc_id: det.parts[idx - 1].id });
  };
  $('btn-next-part').onclick = () => {
    const det = state.reader.detail;
    if (!det) return;
    const idx = det.parts.findIndex(p => p.id === state.reader.docId);
    if (idx >= 0 && idx < det.parts.length - 1) openReader({ doc_id: det.parts[idx + 1].id });
  };
  $('btn-reader-meta').onclick = () => { if (state.reader.docId) openDocDetailModal(state.reader.docId); };
  $('btn-bookmark-current').onclick = openBookmarkModal;
  $('btn-bookmark-current').textContent = '☆';

  $('btn-reader-prev-page').onclick = prevReaderPage;
  $('btn-reader-next-page').onclick = () => nextReaderPage(true);

  // Passage delegation for notes and line refs
  $('passage-list').addEventListener('click', e => {
    const a = e.target.closest('.note-anchor');
    if (a) {
      e.stopPropagation();
      const all = $$('#passage-list .note-anchor');
      const idx = all.indexOf(a) + 1;
      showNotePopover(a, a.dataset.codes, idx);
      return;
    }
    const lr = e.target.closest('.line-ref');
    if (lr) copyText(lr.dataset.ref);
  });
  document.addEventListener('click', e => {
    if (!e.target.closest('#note-popover') && !e.target.closest('.note-anchor')) $('note-popover').classList.add('hidden');
  });

  // Notes filter
  $$('#note-filter-bar button').forEach(b => b.onclick = () => {
    state.reader.noteFilter = b.dataset.nf;
    $$('#note-filter-bar button').forEach(x => x.classList.toggle('active', x === b));
    renderNotesPanel();
  });

  // Infinite continuous scroll via scroll position check (reliable in all overflow containers)
  $('reader-scroll').addEventListener('scroll', () => {
    const r = state.reader;
    const sc = $('reader-scroll');
    if (sc.scrollHeight - sc.scrollTop - sc.clientHeight < 500 && r.continuous && !r.loading) {
      const last = r.passages[r.passages.length - 1];
      if (last && (!r.currentJuan || last.id < r.currentJuan.end_id)) {
        nextReaderPage(false);
      }
    }
  }, { passive: true });

  // Bookmark events
  $$('#bm-tabs button').forEach(b => b.onclick = () => { state.bmTab = b.dataset.bmtab; renderBookmarks(); });
  $('btn-save-bookmark').onclick = saveBookmark;
  $('btn-export-bm').onclick = () => {
    const data = store.get('cz_bookmarks', []);
    const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' });
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = `CBETA-Zen-书签-${new Date().toISOString().slice(0, 10)}.json`;
    a.click();
  };
  $('btn-clear-bm').onclick = () => {
    if (!confirm('确定清空当前分类的全部本地记录吗？')) return;
    const map = { marks: 'cz_bookmarks', history: 'cz_history', searches: 'cz_searches' };
    store.set(map[state.bmTab], []);
    renderBookmarks();
  };

  // Global keyboard shortcuts
  document.addEventListener('keydown', e => {
    const tag = (e.target.tagName || '').toLowerCase();
    const typing = tag === 'input' || tag === 'textarea' || tag === 'select';
    if (e.key === 'Escape') {
      closeSettings();
      $('detail-modal').classList.add('hidden');
      $('bookmark-note-modal').classList.add('hidden');
      $('note-popover').classList.add('hidden');
      $('search-history-pop').classList.add('hidden');
      return;
    }
    if (typing) return;
    if (e.key === '/') {
      e.preventDefault();
      nav('search');
      $('search-input').focus();
      return;
    }
    if (e.altKey && ['1', '2', '3', '4', '5'].includes(e.key)) {
      e.preventDefault();
      nav(['home', 'search', 'library', 'reader', 'bookmarks'][parseInt(e.key, 10) - 1]);
      return;
    }
    if (e.key === 'v' || e.key === 'V') {
      if (state.nav === 'reader') { state.reader.vertical = !state.reader.vertical; applyReaderPrefsUI(); }
    }
    if (e.key === 'b' || e.key === 'B') {
      if (state.nav === 'reader') openBookmarkModal();
    }
  });

  // Lifecycle: heartbeat + close beacon
  api('/api/heartbeat', { method: 'POST', body: '{}' }).catch(() => {});
  setInterval(() => { api('/api/heartbeat', { method: 'POST', body: '{}' }).catch(() => {}); }, 10000);
  setInterval(() => { refreshStatus(true); }, 5000);
  window.addEventListener('pagehide', () => {
    try { navigator.sendBeacon('/api/bye', '{}'); } catch (_) {}
  });
}

// ---------- Boot ----------
async function init() {
  applyThemeAndLangUI();
  buildMandalaSVG();
  initDustCanvas();
  bindEvents();

  const st = await refreshStatus(true);
  if (st && st.db_loaded) {
    await loadInitialData();
    const qp = new URLSearchParams(location.search);
    if (qp.get('q')) {
      $('search-input').value = qp.get('q');
      setSearchScope(qp.get('scope') || 'text');
      nav('search');
      await runSearch({ resetPage: true });
    } else if (qp.get('doc')) {
      await locateRef(qp.get('doc'));
    } else if (qp.get('view') === 'reader') {
      nav('reader');
    } else if (qp.get('view') === 'library') {
      nav('library');
    }
    if (qp.get('vert') === '1') { state.reader.vertical = true; applyReaderPrefsUI(); }
    if (qp.get('libtab')) switchLibraryTab(qp.get('libtab'));
    if (qp.get('settings')) openSettings(qp.get('settings'));
  } else {
    // No database connected yet: open the DB selector directly for GUI first-run.
    setTimeout(() => { if (!state.dbLoaded) openSettings('db'); }, 450);
  }
}

init();
