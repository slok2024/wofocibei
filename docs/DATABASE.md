# CBETA-Zen 数据库结构与索引设计文档

数据库文件：`cbeta-zen.db`（SQLite 3，页大小 `8192`，已 `ANALYZE` 写入统计信息）。
后端访问方式：只读模式（`mode=ro`）+ `PRAGMA query_only = 1`。您也可以直接用 Python `sqlite3`、DB Browser for SQLite 等任意 SQLite 工具读取此库。

---

## 一、核心数据表

| 表名 | 主键 / 唯一键 | 主要字段与用途 |
| --- | --- | --- |
| `meta_info` | `key` (`WITHOUT ROWID`) | 版本号、构建时间、来源仓库、文献/段落/字符计数等元信息 |
| `canons` | `code` (`WITHOUT ROWID`) | 藏经代码（如 `T`、`X`、`K`）、中英文名称、简称、册数、文献数、字数统计 |
| `works` | `work_id` (`WITHOUT ROWID`) | 规范逻辑经号（如 `T0251`、`T0220`），跨册合并后的经典信息：题名、译者署名、朝代、起止年代、部类、原书部别、卷数 |
| `persons` / `work_persons` | `id` / `(work_id, person_id)` | 规范化人物（译者、作者、编纂者）与作品多对多关联，含人物权威 ID |
| `documents` | `id` (rowid)；`file_id` 唯一 | 对应单个 XML 文件（如 `T08n0251`）：`work_id`、`canon`、`vol`（册号整数）、`vol_code`（册标签如 `T08`、`A091`）、题名、部类、原书部别、朝代、年代区间、声明卷数与实际卷数范围、段落数、校注数、字符数、`rel_path` |
| `categories` / `doc_categories` | `name` / `(category, doc_id)` | 部类标签聚合表与多对多映射 |
| `bulei_nodes` | `id`（自增 rowid） | CBETA 官方二十三大部类树节点：`parent_id`（0 为根）、`depth`、`label`、`work_id`、`ord`（同级排序）、`doc_count` |
| `bulei_docs` | `(node_id, doc_id)` | 部类节点与文献文件的映射（含跨册分段提示 `juan_no`） |
| `passages` | `id` (rowid) | 正文段落表：`doc_id`、`juan_no`（卷号）、`page`（原书页如 `0848`）、`line`（行首标记如 `c06`）、`kind`（`text`/`head`/`juan`/`byline` 等，**已不含 `meta` 题号行**）、`text`（纯文本正文）、`markers`（行内校注编号序列 JSON）、`spans`（夹注/缺字位置信息 JSON） |
| `juan_index` | `id`；`UNIQUE(doc_id, juan_no)` | 每卷的段落起止 ID：`start_id`、`end_id`、段落数、字数，用于极速跨卷翻页与跳卷 |
| `outlines` | `id` | 章节纲目：`doc_id`、`juan_no`、`passage_id`、`level`、`title` |
| `notes` | `id` | 校注与异文：`doc_id`、`key`（对应段落 `markers` 里的引用键）、`n`（序号）、`type`（大正校注 / CBETA校注 / 版本异文等）、`target`、`text` |
| `gaiji` | `ref` (`WITHOUT ROWID`) | 外字/缺字映射表：原始引用（如 CB 编号）到 Unicode 字、IDS 表意文字组合描述 |

---

## 二、全文检索表（FTS5 无内容倒排索引）

```sql
CREATE VIRTUAL TABLE passage_fts USING fts5(
  t, content='', tokenize='trigram', detail=full
);

CREATE VIRTUAL TABLE doc_fts USING fts5(
  t, content='', tokenize='trigram', detail=full
);
```

### 为什么采用 `content=''` + 空格分字编码？

1. `content=''`（contentless）模式下，FTS5 **只保存倒排索引、不保存正文副本**，而 `rowid` 直接对应 `passages.id` 和 `documents.id`（外键关联回表），大幅节省磁盘空间。
2. 原生 `trigram` 分词器按“连续 3 个字符”切词，无法匹配少于 3 个字符的词（例如搜「般若」或「佛」会查不到结果）。
3. 本库在写入索引前，会把非空白字符用空格隔开，并在首尾各加一个空格：
   - 原文：`觀自在菩薩`
   - 入索引字符串：` 觀 自 在 菩 薩 `（每个字之间有一个空格，且首尾有空格）
4. 查询时按同样规则构造短语：
   - **1 个字**（如 `佛`）→ 查询串为 `" 佛 "`（双引号内首尾各带一个空格，精确匹配一个被空格包围的单字 token）
   - **2 个字及以上**（如 `般若`）→ 查询串为 `"般 若"`（去除最外层空格的双引号短语）
   - **多词逻辑**：按空格或逗号分词，每个词各自转成短语后用 `AND` 或 `OR` 连接。

---

## 三、直接用 Python / sqlite3 查询数据库（可直接复制运行）

下面的脚本不依赖任何第三方库（Python 自带 `sqlite3`），演示全文短语搜索、藏经过滤和行首定位：

```python
import sqlite3

conn = sqlite3.connect("file:cbeta-zen.db?mode=ro", uri=True)
conn.execute("PRAGMA cache_size = -65536")

def fts_phrase(term: str) -> str:
    chars = [ch for ch in term if ch not in (" ", "\t", "\n", "\r", "　", "\u00a0")]
    if not chars:
        return ""
    if len(chars) == 1:
        return f'" {chars[0]} "'
    return '"' + " ".join(chars) + '"'

# 示例 1：全文搜索「色即是空」（热缓存下通常几十毫秒返回首屏）
q = fts_phrase("色即是空")
sql = """
SELECT d.file_id, d.title, p.juan_no, p.page, p.line, p.text
FROM passage_fts f
CROSS JOIN passages p ON p.id = f.rowid
CROSS JOIN documents d ON d.id = p.doc_id
WHERE passage_fts MATCH ?
  AND p.kind NOT IN ('juan', 'meta')
ORDER BY f.rowid ASC
LIMIT 20
"""
# 注意：WHERE passage_fts MATCH ? 中的表名用虚拟表原名 passage_fts，别名 f 仅用于 JOIN 与排序字段
for row in conn.execute(sql, (q,)).fetchall():
    print(row)

# 示例 2：限定在《大正藏》(canon='T') 中搜索双字「般若」
sql_canon = """
SELECT d.file_id, d.title, p.text
FROM passage_fts f
CROSS JOIN passages p ON p.id = f.rowid
CROSS JOIN documents d ON d.id = p.doc_id
WHERE passage_fts MATCH ? AND d.canon = ?
ORDER BY f.rowid ASC LIMIT 20
"""
print("大正藏般若:", conn.execute(sql_canon, (fts_phrase("般若"), "T")).fetchall()[:3])
```

> 查询计划提示：写全文 SQL 时保持 `passage_fts MATCH ?` 这种完整虚拟表名写法（而不是别名 `f MATCH ?`），并配合 `ORDER BY f.rowid`（或 `ORDER BY f.rowid DESC` 配合 `f.rowid < ?` 游标）分页，SQLite 优化器会直接走 FTS5 倒排索引顺序扫描，毫秒级返回首页结果。

常用 B-Tree 辅助索引（建库导入完成后统一创建，保证大批量写入速度）：

- `idx_doc_work (work_id, id)` — 跨册经号查全部分册
- `idx_doc_canon_vol (canon, vol, id)` — 按藏经与册号排序浏览
- `idx_doc_category (category)` / `idx_doc_dynasty (dynasty)` / `idx_doc_time (time_from, time_to)` — 部类/朝代/年代筛选
- `idx_passage_doc_juan (doc_id, juan_no, id)` — 卷内顺序读取
- `idx_passage_doc_line (doc_id, line)` — 按行首行号定位
- `idx_outlines_doc (doc_id, id)` / `idx_notes_doc_key (doc_id, key)` / `idx_notes_doc_id (doc_id, id)` — 纲目与校注快速关联

---

## 四、重建数据库

如果您想基于最新 `xml-p5` 自行重建：

1. 使用本仓库自带的 `bin/builddb-64.exe`（或 `重新构建数据库.bat`），或界面内 `数据库与设置 → 全量重建数据库`。
2. 也可使用完整 Go 命令自定义参数：
   ```bash
   go build -tags sqlite_fts5 -o bin/builddb ./cmd/builddb
   ./bin/builddb -repo /path/to/xml-p5 -meta metadata -out cbeta-zen.db -workers 4 -batch 60000 -fts-optimize=false
   ```
   - 默认采用 `PRAGMA journal_mode=OFF` + 大批量单事务写入，导入结束后一次性创建所有 B-Tree 索引并写入元数据。
   - 如需执行完整 `PRAGMA quick_check` 全库页面校验，可追加 `-full-check`（在机械硬盘上对 3.3GB 库做交叉索引扫描可能需要数十分钟，因此默认采用快速业务一致性验证）。
