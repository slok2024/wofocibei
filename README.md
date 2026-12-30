<div align="center">

# 卍 CBETA-Zen · 禅境佛经检索与阅读系统

**墨夜金线 · 鎏金曼陀罗 · 全量 CBETA 电子佛典 · 极速中文全文检索 · 局域网共享 · 32/64 位便携运行**

[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![SQLite](https://img.shields.io/badge/SQLite-FTS5%20trigram-003B57?logo=sqlite&logoColor=white)](https://www.sqlite.org/fts5.html)
[![Platform](https://img.shields.io/badge/Platform-Windows%20x64%20%2F%20x86-0078D6?logo=windows&logoColor=white)](#)
[![Code License](https://img.shields.io/badge/Code%20License-MIT-gold)](LICENSE)
[![Data License](https://img.shields.io/badge/Data%20License-CC%20BY--NC--SA%204.0-blueviolet)](NOTICE)

基于 [cbeta-org/xml-p5](https://github.com/cbeta-org/xml-p5) 全量 TEI P5 XML 数据构建的本地/局域网佛经数据库与禅境 GUI 系统。
**Go 后端 + 嵌入式纯原生 HTML/CSS/JS 前端 + 3.3 GB 全量 SQLite 数据库**，单文件程序免安装、免依赖、双击即开。

</div>

---阿里云盘地址：https://www.alipan.com/s/ksZQxW3qo6S

## ✨ 界面预览

| 禅境首页（动态曼陀罗、卍字法印、拈花抽签） | 全文检索（简繁通搜、部类/藏经/年代多维过滤） |
| :---: | :---: |
| ![禅境首页](docs/screenshots/home.png) | ![全文检索](docs/screenshots/search.png) |

| 传统直排经卷（从右向左竖排 + 三类校注对校面板） | 纯净经文阅读（默认隐藏行号与编册题号） |
| :---: | :---: |
| ![传统直排](docs/screenshots/reader-vertical.png) | ![纯净阅读](docs/screenshots/reader-clean.png) |

<details>
<summary>点击展开更多截图（官方 23 大部类目录树 / 网络与局域网设置 / 并发调节）</summary>

- 部类目录树（CBETA 官方 23 大类，100% 文献映射）：`docs/screenshots/bulei-tree.png`
- 网络端口与局域网设置（一键显示局域网访问地址）：`docs/screenshots/network-lan.png`
- 并发与数据库性能调节：`docs/screenshots/settings-concurrency.png`
- 横排校注阅读器：`docs/screenshots/reader-horizontal.png`

</details>

---

## 🚀 数据规模与核心指标

| 指标 | 数值 | 说明 |
| --- | --- | --- |
| 原始 XML 文件覆盖 | **5,039 / 5,039（100%）** | 涵盖全部 29 个藏经/文献系列代码，包括大正藏(T)、新纂卍续藏(X)、卍正藏(M)、卍续藏(R/Z)、高丽藏(K)、乾隆藏(L)、嘉兴藏(J)、永乐北藏(P)、洪武南藏(U)、碛砂藏(Q)、宋藏遗珍(S)、房山石经(F)、赵城金藏(A)、中华藏(C)、南传大藏經(N)、藏外佛教文献(ZW)、国图善本佛典(D) 及各法师著作集等 |
| 规范逻辑佛典数 | **4,921 部** | 跨册经典（如《大般若经》T0220 跨三册 600 卷）自动归并，可一键切换分册 |
| 卷次索引 | **22,253 卷** | 独立 `juan_index` 区间表，支持任意卷直达 |
| 正文段落 | **约 360.5 万段** | 已剔除 `No. 251 [Nos. ...]` 等编册题号行 |
| 校注与版本异文 | **约 269.2 万条** | 大正校注、CBETA 校注、版本异文（`app/lem/rdg`）三类独立呈现 |
| 文本总量 | **约 2.734 亿字符** | 繁体原文无损保存，OpenCC 简繁双向转换 |
| 部类树覆盖率 | **5,039 册（0 遗漏）** | 官方 `bulei.txt` 二十三大部类树 + 权威经录部类 + 原书部别三重分类 |
| 数据库体积 | **约 3.3 GB** | FTS5 `content=''` 无内容倒排索引，原文不重复存储 |

**实测性能**（2 逻辑核 / 6GB 内存低配置机器）：
- 热缓存全文/过滤/经名检索：**3–15 ms**
- 冷缓存常见检索：多数在 **20–200 ms**
- 经文阅读批次加载（含批量提取对应校注）：**约 5 ms**
- 跨 3 册 600 卷大经详情加载与换册：**约 6.5 ms**

---

## 📦 快速开始（无需编译 Go）

### 方式一：下载现成数据库（推荐，约 5 分钟）

> GitHub 单个文件限制为：Git 仓库 100 MB、Release 附件 **2 GiB**。3.3 GB 的数据库因此切分为 2 个分卷（每卷约 1.64 GiB）发布在 Releases 中。

1. **下载本仓库代码/绿色程序**：
   - 方式 A：点击本页右上角绿色 **Code → Download ZIP** 解压；或 `git clone https://github.com/<你的用户名>/<仓库名>.git`。
   - 方式 B：直接从 [Releases](../../releases) 下载 `CBETA-Zen-Windows-绿色便携版.zip` 并解压到任意文件夹。
2. **下载数据库分卷**：从 [Releases](../../releases) 下载以下两个文件，放到 **`CBETA-Zen-64.exe` 所在的同一文件夹**（不要放进子文件夹）：
   - `cbeta-zen.db.part1`
   - `cbeta-zen.db.part2`
   - （可选）`SHA256SUMS.txt`、`合并数据库.bat`
3. **一键合并数据库**：双击文件夹内的 **`合并数据库.bat`**（或在命令行执行下方命令），几秒钟即可还原出 `cbeta-zen.db`：

   ```bat
   copy /b cbeta-zen.db.part1+cbeta-zen.db.part2 cbeta-zen.db
   ```
   还原完整性校验（Windows 自带命令）：
   ```bat
   certutil -hashfile cbeta-zen.db SHA256
   ```
   将输出哈希值与 `SHA256SUMS.txt` 中 `cbeta-zen.db` 一行的哈希值对比一致即可。

4. **启动程序**：
   - 64 位电脑：双击 **`CBETA-Zen-64.exe`**（或 `启动禅境佛经.bat`），自动弹出 Edge 独立应用窗口。
   - 32 位老电脑：双击 **`CBETA-Zen-32.exe`**（或 `启动32位后端.bat`）。

> 数据库放置优先级：程序会自动按「exe 同目录 → `config.json` 指定路径 → exe 上级目录 / `data` 子目录」顺序寻找数据库，整个文件夹拷到 U 盘或其他电脑也能直接运行。

### 方式二：自己从原始 XML 建库（不下载 3.3GB 数据库）

本仓库 `metadata/` 目录已内置建库所需的官方二十三部类目录 `bulei.txt`、缺字表 `cbeta_gaiji.json` 与 DILA 权威经录 JSON，**无需额外配置元数据**：

1. 下载 CBETA 原始 XML 仓库 `xml-p5`（完整约 2.1 GB）：
   - 推荐高速 tarball 下载（避免 git smart HTTP 大仓库慢速问题）：
     - Linux/macOS：运行仓库脚本 `bash scripts/download-xml-p5.sh`（自动下载并解压到当前目录 `xml-p5/`）。
     - Windows 手动下载：浏览器打开 `https://codeload.github.com/cbeta-org/xml-p5/tar.gz/refs/heads/master`，下载解压后将文件夹重命名为 `xml-p5`，放到**仓库根目录**或**上级目录**（也可以 `git clone --depth 1 https://github.com/cbeta-org/xml-p5.git`）。
2. 双击 **`重新构建数据库.bat`**（内部调用 `bin/builddb-64.exe` 自动寻找 `xml-p5` 与 `metadata`），或在终端运行：
   ```bat
   bin\builddb-64.exe -repo ..\xml-p5 -meta metadata -out cbeta-zen.db -workers 4 -batch 60000 -fts-optimize=false
   ```
   - `-workers`：并行解析 XML 的 worker 数，按你的 CPU 核心数调节。
   - 首次全量建库耗时取决于 CPU 与硬盘（一般 20–60 分钟），需预留约 8 GB 临时磁盘空间（建库时会先生成 `cbeta-zen.db.building` 再原子改名）。

---

## 🌐 局域网共享与自定义端口

程序**默认监听 `0.0.0.0:18680`**，无需任何设置即可让同一局域网（同一 Wi-Fi / 交换机网段）内的电脑、平板、手机直接访问：

1. 启动后，点击界面右上角的 **`端口 18680` 胶囊**（或 `数据库与设置 → 网络与端口`），即可看到形如 `http://192.168.1.242:18680` 的局域网访问链接，点击「复制链接」发给同一局域网的其他设备即可。
2. **自定义端口 / 切换仅本机监听**：
   - 在「网络与端口」面板修改端口（1–65535）并点击「保存并应用监听」即可**在线热切换，无需退出进程**。
   - 切换机制是「先绑定新端口成功、再平滑关闭旧监听」，若新端口已被占用会明确报错，**原端口服务保持正常不受影响**。
   - 也可在打开前修改 `config.json` 中的 `"host"` 与 `"port"`，或使用命令行参数（见下）。
3. **在服务器本机打开浏览器**：界面顶部的「本地浏览器」按钮（或网络设置页内的「打开系统默认浏览器 / 打开独立应用窗口」按钮）可随时在服务器电脑上重新弹出界面窗口。
4. **安全设计（局域网防误操作）**：
   - 来自非本机回环 IP（局域网访客）的请求仅开放**检索、阅读、随机抽签和导出**接口。
   - 切换数据库、修改端口/并发、弹出服务器本机文件对话框、重建数据库、关闭服务等管理 API 对局域网访客一律返回 `403 Forbidden`。
   - 若局域网设备打不开网页，请在服务器 Windows 防火墙弹窗中勾选「专用网络」允许通信。

### 命令行参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-host` | `0.0.0.0` | 监听地址；设为 `127.0.0.1` 则仅本机可访问 |
| `-port` | `18680` | 监听端口（若端口已有 CBETA-Zen 实例运行且未指定 `-port`，直接打开已有实例界面而不重复启动） |
| `-db` | 自动查找 | 指定数据库文件路径（支持相对 exe 目录的相对路径） |
| `-open` | `app` | 启动后打开方式：`app`（Edge 独立应用窗口）/ `browser`（系统默认浏览器）/ `none`（不自动打开） |
| `-no-browser` | `false` | 等价于 `-open=none`，不弹出任何窗口，纯后台服务模式运行（适合部署在 NAS/服务器上） |
| `-config` | `config.json` | 指定配置文件路径 |

```bash
# 示例：仅作为局域网服务器后台运行，端口 9000，不自动弹窗
CBETA-Zen-64.exe -host 0.0.0.0 -port 9000 -no-browser
```

---

## 📁 项目目录结构

```text
cbeta-zen/
├── README.md                          # 项目说明（本文件）
├── LICENSE / NOTICE                   # MIT 代码许可 / CBETA 与 DILA 数据授权说明
├── go.mod / go.sum                    # Go 模块依赖（纯 Go 实现，CGO_ENABLED=0 即可编译）
│
├── cmd/
│   ├── server/                        # ★ Go 后端主程序入口（内嵌前端、监听器热管理、浏览器唤起）
│   └── builddb/                       # ★ 独立建库 CLI 工具源码
│
├── internal/
│   ├── api/                           # ★ Go 后端 API：查询限流、原生文件对话框、便携路径、监听器热切换
│   ├── catalog/                       # ★ 部类目录解析、权威经录加载、OpenCC 简繁转换
│   ├── db/                            # ★ SQLite Schema、批量入库器、FTS5 全文与阅读查询引擎
│   ├── tei/                           # ★ TEI P5 XML 流式解析器（校勘、夹注、缺字、纲目、行号）
│   └── webui/
│       ├── embed.go                   # 通过 go:embed 将前端打包进单个 exe
│       └── static/                    # ★★ 前端完整源码（纯原生 HTML / CSS / JS，零外部 CDN）
│           ├── index.html             #   页面骨架与 SVG 矢量佛教符号（卍字、法轮、莲花、曼陀罗）
│           ├── styles.css             #   墨夜金线 / 宣纸双主题、直排经卷样式与动效
│           └── app.js                 #   全部交互逻辑（检索、阅读器、部类树、书签、设置、统计图）
│
├── CBETA-Zen-64.exe                   # 预编译好的 64 位（windows/amd64）后端主程序
├── CBETA-Zen-32.exe                   # 预编译好的 32 位（windows/386）后端主程序（针对 2GB 地址空间关闭 mmap）
├── bin/
│   ├── builddb-64.exe                 # 预编译 64 位建库工具
│   └── builddb-32.exe                 # 预编译 32 位建库工具
├── config.json                        # 便携配置（全部使用相对路径）
├── metadata/                          # 内置建库元数据（官方部类树、缺字表、DILA 权威经录子集）
├── scripts/                           # 一键编译、下载 xml-p5、合并数据库脚本
└── docs/
    ├── DATABASE.md                    # 数据库表结构、索引设计与直接用 SQL 查经的指南
    ├── 使用说明.md                     # 详细中文使用手册
    └── screenshots/                   # 界面截图
```

---

## 🛠 自行编译源码（开发者）

后端与数据库驱动全部采用纯 Go（`modernc.org/sqlite`），**不需要安装 C 编译器 / GCC**。

> ⚠️ **重要**：编译时必须带上 **`-tags sqlite_fts5`** 编译标签，否则 `modernc.org/sqlite` 不会编译内嵌 SQLite 的 FTS5 扩展，全文检索将无法使用！

环境要求：Go **1.26+**（可在 `go.mod` 中查看具体版本）。

```bash
# 在仓库根目录执行：
# 64 位后端（前端已自动内嵌进 exe，无需单独打包）
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags sqlite_fts5 -ldflags "-s -w -H windowsgui" -o CBETA-Zen-64.exe ./cmd/server

# 32 位后端
CGO_ENABLED=0 GOOS=windows GOARCH=386 go build -tags sqlite_fts5 -ldflags "-s -w -H windowsgui" -o CBETA-Zen-32.exe ./cmd/server

# 建库工具（32/64 位）
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags sqlite_fts5 -ldflags "-s -w" -o bin/builddb-64.exe ./cmd/builddb
CGO_ENABLED=0 GOOS=windows GOARCH=386 go build -tags sqlite_fts5 -ldflags "-s -w" -o bin/builddb-32.exe ./cmd/builddb
```

一键脚本（同时生成全部 4 个 Windows 二进制）：
- Windows：双击 `scripts/build-all.bat`
- Linux / macOS（交叉编译 Windows 程序）：`bash scripts/build-all.sh`

运行单元测试与静态检查：
```bash
go vet -tags sqlite_fts5 ./...
go test -tags sqlite_fts5 ./...
```

---

## 🧠 数据库索引与查询设计亮点

1. **无内容 FTS5 倒排索引（`content=''`）+ 空格分字编码**：
   - SQLite 原生 `trigram` 分词器无法直接搜索 1–2 个汉字（如「佛」「般若」）。
   - 本项目在入库时对字符序列做“字间加空格、首尾加边界空格”的编码存入 `passage_fts`（不重复存原文），查询时同样转换，使 **1 字到任意长度短语** 都直接走 trigram 倒排精确短语匹配（`"`…`"`），既解决了短词问题又省掉了重复正文空间。
2. **`f.rowid` Keyset 游标分页**：
   - 全文查询直接 `ORDER BY f.rowid ASC/DESC LIMIT n`，利用 FTS5 内部 rowid 天然有序特性，避免百万级命中时的临时 B-Tree 排序与深翻页 `OFFSET` 性能崩塌；命中 ID 再按主键回表批量补全经文与出处。
3. **默认极速首屏（无阻塞总数统计）**：
   - 常见大词（如“佛”）精确统计总数需要扫描百万倒排项，默认只判断 `LIMIT+1` 确定 `has_more`，立即返回结果；界面提供可选「统计命中数」按钮按需精确统计（上限显示 `5000+`）。
4. **按主键与复合索引覆盖常用访问路径**：
   - `idx_passage_doc_juan (doc_id, juan_no, id)` 覆盖卷内顺序阅读；
   - `juan_index (doc_id, juan_no)` 唯一索引提供任意卷的 `start_id / end_id` 区间，跨卷前后翻页直接按区间游标推进；
   - `notes` 表按 `(doc_id, key)` 建索引，一次 `IN (...)` 批量取回当页所有校注编号对应的注释文本。
5. **只读安全与 32/64 位自适应内存参数**：
   - 后端以 `mode=ro` 和 `PRAGMA query_only(1)` 打开数据库，绝不修改用户的数据库文件。
   - 64 位开启 1 GiB `mmap_size` 加速随机文本读取；32 位进程自动关闭 `mmap` 并调小连接缓存，防止 2 GB 虚拟地址空间在多连接下耗尽崩溃。
6. **可在线调节的连接池与并发限流**：
   - GUI 中可直接调节查询并发数（信号量限流）、SQLite 连接池大小、单连接缓存 MB、超时时间并持久化保存，实时查看活跃查询数与平均延迟。

更详细的表结构与 SQL 查询示例见 **[docs/DATABASE.md](docs/DATABASE.md)**。

---

## 🔌 HTTP API 一览

后端默认提供标准 JSON REST 接口（局域网模式下管理类接口仅允许本机访问）：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/status` | 服务状态、当前监听 host/port、局域网地址、运行指标 |
| GET | `/api/overview` | 藏经、部类、朝代年代、译者排行等首页统计 |
| GET | `/api/canons` / `/api/volumes?canon=T` | 藏经列表与各藏经分册列表 |
| GET | `/api/categories` | 部类标签列表 |
| GET | `/api/documents?canon=&category=&dynasty=&page=` | 文献列表与多维筛选 |
| GET | `/api/document?id=T0251`（或 `file_id` / 数字 id） | 文献详情（含跨册分卷、全部卷号、纲目） |
| GET | `/api/passages?file_id=T08n0251&juan_no=1&limit=80&notes=1` | 阅读器批次取段（支持 `before_id` / `after_id` 游标） |
| GET | `/api/search?q=般若&mode=phrase&canon=T&category=&dynasty=` | 全文检索（`phrase` / `and` / `or`；`scope=text` 或 `title`；`count=1` 统计总数） |
| GET | `/api/locate?ref=T08n0251_p0848c06` | 行号或经号/文件号直达定位 |
| GET | `/api/notes?doc_id=&keys=` | 批量获取指定校注文本 |
| GET | `/api/bulei/tree?parent_id=0` / `/api/bulei/docs?node_id=` | 官方二十三大部类树逐级展开与部类下文献 |
| GET | `/api/random` | 拈花抽签（随机抽取法句） |
| GET | `/api/export/document.txt?id=` / `/api/export/search.csv` | 导出经文 TXT（UTF-8 BOM）与检索结果 CSV |
| POST | `/api/config` / `/api/listen/apply` / `/api/db/open` | 修改并发缓存 / 热切换端口 / 切换数据库（仅本机） |
| POST | `/api/open-browser` / `/api/dialog/pick-db` | 打开本地浏览器 / 原生文件选择对话框（仅本机） |
| POST | `/api/build/start` / `GET /api/build/status` | 在线重建数据库与进度查询（仅本机） |

---

## ⌨️ 快捷键与阅读技巧

| 快捷键 | 功能 |
| --- | --- |
| `/` | 跳转到检索页并聚焦搜索框 |
| `Enter`（搜索框内） | 立即执行检索 |
| `Alt + 1` ~ `Alt + 5` | 快速切换：禅境首页 / 检索 / 书库 / 阅读器 / 书签心得 |
| `V`（阅读器内） | 横排 ↔ 传统直排（竖排从右向左）切换 |
| `Esc` | 关闭当前弹窗或悬浮提示 |

- **行首号与题号**：正文已彻底剔除 `No. 251...` 编册标签；原书行号 `[0848a02]` 默认隐藏以保持经文纯净，需要学术引用时点工具栏的 **「行首号」** 即可显示，开启后导出 TXT 也会自动附带行号前缀。
- **深链接分享**：支持 URL 参数直达，例如 `?doc=T0251`（打开心经）、`?q=色即是空`（直接检索）、`?view=library&libtab=bulei`（打开部类树）。

---

## 📜 版权与开源许可（请务必阅读）

- **代码**：MIT License（见 [LICENSE](LICENSE)），可自由用于学习与二次开发。
- **CBETA 佛典数据**：原始数据来自中华电子佛典协会（CBETA），遵循 **CC BY-NC-SA 4.0（非商业使用、署名、相同方式共享）**，其中印顺、吕澂、太虚、演培等特定著作集另有非商业授权约定。
  **无论使用 Release 数据库还是自行构建，均仅限非商业用途，不得用于商业收费服务或盈利项目。** 公开使用时请标注来源「CBETA 中华电子佛典协会（www.cbeta.org）」。
- **DILA 权威目录元数据**：`metadata/Authority-Databases/` 来自法鼓文理学院权威数据库项目，遵循 **CC BY-SA 3.0**（许可证原文已随附在对应目录）。
- 完整数据版权声明与出处见 **[NOTICE](NOTICE)**。数据授权与商业使用问题请直接查阅 [CBETA 官网](https://www.cbeta.org) 与 `xml-p5` 原始许可说明。
