# MokkiNote（默栖）产品需求与完整功能清单 (`PROJECT_SPEC.md`)

> 文档版本：v0.2（已纳入用户批准的 DEC-009 Q1–Q8 范围锁定，待 Phase 3 交叉评审后冻结为 v1.0）  
> 文档负责人：项目经理（汇总 `@frontend`、`@ui-ux`、`@architect`、`@backend`、`@qa`、`@planner-advisor` 审计成果）  
> 最后更新：2026-11-22

---

## 1. 产品定位与核心原则

- **产品名称**：默栖 / MokkiNote（仓库 `mokkinote`）
- **产品定位**：现代化、自托管优先的个人知识管理与笔记软件（第一阶段聚焦响应式 Web / PWA，架构与统一版本化 API 预留未来 Windows、macOS、Android、iOS 多端扩展）。
- **不可妥协原则**：
  1. **完全独立设计与实现**：MokkiNote 不是 Memos 的分支，不沿用 Memos 架构或核心表结构，不复制旧业务代码。
  2. **纯 SQLite 生态 + SQLCipher 静态加密**：全项目仅使用 SQLite（SQLCipher 静态加密），不引入 PostgreSQL / MySQL / MongoDB / Redis 等外部数据库服务。
  3. **`old/mymemos/` 数据库完整兼容（最高优先级）**：支持通过 Web 界面直接从 `mymemos` SQLite 数据库及配套附件无损迁移至 MokkiNote 独立模型。
  4. **正式品牌图标保护**：基于根目录 [app.png](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/app.png)（1254×1254 PNG，32bpp ARGB 透明底，SHA-256 `0448579F...4A4DA6A`），严禁修改/替换原图。
  5. **未经用户确认严禁删除任何旧项目功能**。

---

## 2. 旧项目真实血缘与源码审计结论

经全团队只读源码与 Git 历史核查，确认重要事实：
- **`old/chouchou`（HEAD `94404d06`）是 `old/mymemos`（HEAD `dd55dba4`，上游 Memos `v0.29.1` 之上 25 个定制提交）的直系后代**（`git merge-base --is-ancestor dd55dba4 HEAD` 返回 `0`，在其上新增 54 个提交）。
- 因此，两个旧项目的关系并非平行分叉，而是 **“`old/mymemos` 基线 + `old/chouchou` 增量（与 31 语言包删减）”**。
- **验证边界声明**：`old/` 下两套仓库均只含源码与迁移 SQL，**无任何真实 `.db`/`.sqlite` 数据库文件及附件样本**（且 `old/chouchou/docs/operations/sqlite-upgrade.md` 记载生产库尚未被审计）。以下清单 100% 基于源码核实，真实库兼容验收待获取样本后闭环。

---

## 3. 完整功能清单与四类初步分类

> 分类说明：**完整保留** | **优化重构** | **删除建议（须用户明确批准）** | **待确认（须用户决策）** | **MokkiNote 全新核心能力**

### 3.1 `old/mymemos` 基线功能清单

| 编号 | 功能模块 | 源码核实事实 | 初步分类 | MokkiNote 说明 |
| --- | --- | --- | --- | --- |
| F-01 | 笔记流 CRUD、置顶、归档、回收、排序 | `memo` 表 + `PagedMemoList` + `MemoActionMenu` | **完整保留** | 独立数据模型重写，增加版本控制与软删除墓碑 |
| F-02 | 多级嵌套标签树、标签配色与防窥模糊（`blurContent`） | `memo.payload.tags` + `system_setting.TAGS` + `TagTree` | **完整保留** | 升级为独立规范化 `tags`/`note_tags` 表，兼容正则配色与防窥模糊 |
| F-03 | 笔记双链引用与评论树（`REFERENCE` / `COMMENT`） | `memo_relation`（评论在旧库存于 `memo` 表） | **优化重构** | 显式区分主笔记与评论，防止评论污染顶层笔记流 |
| F-04 | 表情反应（Emoji Reactions） | `reaction` 表（`content_id="memos/<uid>"`） | **完整保留** | 修复旧版桌面端悬停抖动与触控不可发现问题 |
| F-05 | 笔记可见性与带过期时间的分享链接 + PNG 分享图 | `memo.visibility`、`memo_share`、`MemoShareImageDialog` | **完整保留** | 分享 Token 严格隔离评论附件；迁移旧分享默认策略待确认 |
| F-06 | 全文检索、组合筛选、快捷筛选视图（Shortcuts） | `SearchBar`、`MemoFilterContext`、CEL `SHORTCUTS` | **优化重构** | 保留全部检索与保存筛选能力，增强可视化筛选与 Unicode 检索 |
| F-07 | 活动日历热力图（月/年）与按日补记 | `MonthCalendar`/`YearCalendar` + `chouchou` IANA 时区 | **优化重构** | 吸收实例级 IANA 时区确定性设计，避免跨时区日期偏移 |
| F-08 | Markdown 编辑器与渲染（GFM、代码高亮、KaTeX、Mermaid、任务勾选、大纲） | 旧版为纯 `<textarea>`，**无实时分栏预览**；`CodeBlock` 暗色判断漏掉 `midnight` | **优化重构** | **核心升级**：独立现代化 Markdown 编辑器（源码 + 实时分栏预览 + 工具栏 + 表格/代码块/图片附件 + 移动端适配） |
| F-09 | 附件与媒体库（媒体/文档/音频分类、灯箱、未使用清理、EXIF 剥离、Live/Motion Photo） | `attachment`（DB/LOCAL/S3/EXTERNAL 4 模）、`Attachments.tsx` | **完整保留** | 增加可选静态加密状态标识与流式解密预览 |
| F-10 | 6 套定制配色主题（Ocean/Forest/Sakura/Sunset/Lavender/Midnight）+ Light/Dark/Paper/System | `web/src/themes/*.css` + `user_setting.GENERAL.theme` | **优化重构** | 与默认现代磨砂玻璃（Glassmorphism）设计系统正交融合（外观 × 材质 × 色板） |
| F-11 | TOTP 2FA（二维码绑定、6 位验证码、10 个一次性恢复码） | `internal/twofactor` + `TwoFactorSection` | **优化重构** | 必须保留；修复内存限流重启清零、非原子防重放、`type="number"` 缺陷，新增本地 CLI 锁死兜底 |
| F-12 | 访问令牌（PAT）与设备会话管理 | `REFRESH_TOKENS` / `PERSONAL_ACCESS_TOKENS` | **优化重构** | 升级为独立会话/令牌表，支持改密全量撤销，旧令牌迁移时一律作废 |
| F-13 | 语音录制与 AI 转写（STT） | `AudioRecorderPanel` + OpenAI/Gemini 转写 | **待确认** | 建议保留纯录音附件，外部 AI 转写待用户确认是否纳入首版 |
| F-14 | 地理位置标注与聚合地图（Leaflet） | `memo.payload.location` + `LocationDialog` + `UserMemoMap` | **待确认** | 数据字段迁移时 100% 无损保留；前端是否引入外部地图瓦片依赖待用户确认 |
| F-15 | 侧边栏 AI 写作助手（SSE 流式 + 光标插入） | `POST /api/v1/ai/assist` + `AIAssistantPanel` | **待确认** | 涉及外部 LLM 数据外发，待用户确认首版保留还是延后（旧配置不含明文 Key 可归档） |
| F-16 | Webhook 异步推送 | `user_setting.WEBHOOKS` + SSRF 防护 | **待确认** | 迁移时默认禁用态无损保留，首版是否提供活跃推送待确认 |
| F-17 | OAuth2 / SSO 外部身份提供商 | `idp`、`user_identity` | **待确认** | 项目章程明确禁止独立 SSO 程序、首阶段个人使用关闭公开注册；旧表数据迁移时脱敏归档 |
| F-18 | Explore 公开广场与站内信 Inbox | `Explore.tsx`、`Inboxes.tsx`、`inbox` 表 | **待确认** | 首阶段面向个人自托管，Inbox/Explore 展示权重待用户确认（旧数据无损保留） |
| F-19 | 国际化语言包（33 语言 vs 2 语言） | `mymemos` 33 种；`chouchou` 删减为 `zh-Hans` + `en` | **优化重构** | 首版保证 `zh-Hans` 与 `en` 100% 完整，保留标准 i18n 扩展架构 |
| F-20 | 管理员自定义 JS 注入（`additionalScript`） | `App.tsx` 直接注入 `<script>` | **删除建议** | **高危存储型 XSS 风险**，建议移除（须用户批准） |

### 3.2 `old/chouchou` 相对 `old/mymemos` 增量功能清单

| 编号 | 增量模块 | 源码核实事实 | 初步分类 | 说明与迁移策略 |
| --- | --- | --- | --- | --- |
| C-01 | 念念（Niannian）多模态 AI 日记工作流 | 6 张表 + 11 RPC + SSE 流式 + 幂等转私密笔记（`/niannian`） | **待确认** | 高度定制化 AI 扩展；首版建议先不活跃实现，但迁移器识别 `0.28.5` 库时不报错并无损归档 |
| C-02 | 加密账本（Ledger）与口令加密备份恢复 | 4 张表 + 12 RPC + PBKDF2-600k/AES-GCM `.chouchou-ledger`（`/ledger`） | **待确认** | 与个人笔记主域正交；若需迁移密文则依赖 `CHOUCHOU_MASTER_KEY_FILE` 或导出备份 |
| C-03 | 材质主题（Gaussian Blur / Liquid Glass）与私人自定义背景图 | `user_theme`/`theme_asset` + 2 套材质 CSS + 完备无障碍降级 | **优化重构 / 待确认** | 磨砂玻璃与无障碍降级已融入 MokkiNote 默认 UI 设计系统；私人背景图上传是否进首版待用户确认 |
| C-04 | 实例级 IANA 时区体系 & 全局 `private, no-store` 私有缓存中间件 | `CHOUCHOU_TIMEZONE` + `privateCacheMiddleware` | **完整保留（独立重写）** | 极佳的确定性与隐私保护设计，建议直接作为 MokkiNote 基础能力独立设计实现 |
| C-05 | 信封加密（`crypto_key*`）与离线 `keys rewrap` 轮换思想 | `internal/securedata` + `CHOUCHOU_MASTER_KEY_FILE` | **优化重构** | 升级为全库 SQLCipher + KEK/DEK 密钥分离与轮换架构 |
| C-06 | Windows WPF + WebView2 在线薄壳客户端（`desktop/windows`） | .NET 10 纯在线 InPrivate 壳（无离线数据） | **删除建议** | 项目章程明确第一阶段只开发 Web 端、未来按统一 API 扩展独立多端（须用户批准） |

### 3.3 MokkiNote 全新核心能力清单

| 编号 | 核心能力 | 关键需求 |
| --- | --- | --- |
| N-01 | **传统层级式思维导图（类 XMind）** | 中心主题、多级分支、节点增删改、拖拽重组层级、分支折叠、自动布局、缩放平移、自动保存与独立持久化、与普通笔记关联、导出能力预留（PNG/SVG/Markdown/JSON） |
| N-02 | **现代化 Markdown 编辑器** | 源码编辑 + 实时预览、标题/列表/引用/代码块/表格/链接/图片/附件、移动端适配与可扩展性 |
| N-03 | **Web 端 `mymemos` 数据迁移向导与完整性报告** | 只读快照（含 WAL/SHM 三件套）+ 附件配套导入 + 预检/账号映射 + 幂等防重 + 失败回滚 + 未知字段无损归档 + 结构化完整性报告 |
| N-04 | **SQLCipher 全库静态加密 & 可选附件静态加密** | 密钥分离、fail-closed、备份/恢复/轮换；附件默认不加密，管理员开关触发单文件原子加解密迁移与流式读取 |
| N-05 | **首次管理员初始化 + 关闭公开注册 + TOTP 2FA** | 数据库级防并发抢注 + 一次性 Setup Token + 账号密码（Argon2id）+ 可选 TOTP 2FA 及安全恢复 |
| N-06 | **服务端优先多设备同步与冲突保护** | 单调 `sync_seq` 增量拉取 + 乐观锁 `expected_revision` + `409 Conflict` 冲突对比三选一解决（永不静默 LWW 覆盖）+ 删除墓碑 |
| N-07 | **现代磨砂玻璃（Glassmorphism）统一 UI & `app.png` 品牌衍生** | 基于 `app.png` 温润克制色调的四级玻璃材质层级、三端响应式、完整无障碍降级、全套 Favicon/PWA 衍生图标 |

---

## 4. 已批准的范围锁定与用户决策摘要（DEC-009）

以下范围已于 2026-11-22 获用户正式批准（详见 `DECISIONS.md` DEC-009）：
1. **生产基线**：用户确认当前生产实际运行 `mymemos`；采纳 `F1`~`F10` 合成夹具 + 无正文 `.schema` 采样 + 真库副本演练三层验证。
2. **功能范围锁定**：
   - **首期交付**：核心笔记流/评论/双链/反应/分享、多级标签树与配色/防窥模糊、日历热力图（实例 IANA 时区）、CodeMirror 6 + `remark/rehype` 实时分栏 Markdown 编辑器、独立文档型传统层级思维导图（含节点关联笔记与手机端大纲+画布浏览）、附件媒体库（含纯录音附件，默认明文 + 管理员可选分块 AEAD 静态加密）、首次管理员初始化防并发抢注 + Setup Token + TOTP 2FA、多设备 `sync_seq` + `409 Conflict` 冲突三选一保护、Web 端 `mymemos` 5 步无损迁移向导与完整性报告、源自 `app.png` 灰绿嫩芽 + 暖桃书签的现代磨砂玻璃 UI（外观 × 材质 × 6+1 色板）。
   - **迁移无损归档、首期暂缓活跃 UI**：`chouchou` 增量（念念 AI 日记、加密账本、私人背景图）与 `mymemos` 边缘功能（AI 写作助手、STT 转写、Leaflet 地图、Webhook、OAuth2 SSO、Explore 广场）。
   - **已获用户明确批准移除**：高危存储型 XSS 风险的 `additionalScript` 任意 JS 注入；首阶段不沿用 `desktop/windows` C# 在线薄壳。

