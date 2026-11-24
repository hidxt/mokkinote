# MokkiNote（默栖）版本发布说明 (`RELEASE_NOTES.md`)

> 当前最新版本：`v1.1.0`  
> 更新日期：2026-11-24  
> 文档负责人：项目经理（汇总全体 Swarm 专业 Agent 验收结论）

---

## v1.1.0（2026-11-24）—「念念」3D 照片粒子 AI 日记与长期记忆

严格依据用户参考视频 `niannian.mp4` 与 DEC-014 批准规格，完全独立设计与实现（零复制旧代码、不污染主站磨砂玻璃风格）：

1. **WebGL / Three.js 3D 照片粒子星尘剧场（`/niannian`）**
   - 自定义 GLSL `ShaderMaterial` 将上传照片离屏采样为 15,000–38,000 颗带原图 RGB 与柔边发光 bokeh 的 3D 粒子点云（伴随微暖琥珀星尘环），支持鼠标/触控 3D 旋转与惯性阻尼、缩放、一键「散开 / 聚合」、重置视角；切换「日记」视图自动微暗散焦衬底；WebGL 不可用或 `prefers-reduced-motion` 自动优雅降级，卸载/登出彻底释放 GPU 资源。
2. **三视图回忆画廊与星芒拖放上传**
   - 空态星尘入口 + 顶部「长廊（3D CoverFlow）/ 叠影（斜向景深层叠）/ 网格（时间轴相册）」三视图切换 + 最近/日历筛选 + 最左侧星芒虚线「下一张照片 / 松手上传照片」拖放上传卡 + 居中磨砂详情弹卡（含「查看这一天」直达 3D 粒子现场）。
3. **多模态看图主动搭话 & 方案 A 实时声波语音输入**
   - 上传照片后 AI 主动发起朋友般自然搭话（同时兼容默认明文附件与 S9 64KiB 分块 AEAD 加密附件透明解密）；
   - 右下角胶囊采用 Web Audio API `AnalyserNode` 绘制实时流畅声波曲线，录音优先调用加密配置的 Whisper 兼容 `/api/v1/niannian/transcribe`，未配置返回 `503 STT_NOT_CONFIGURED` 时自动无缝回退浏览器原生 `Web Speech API`，随时支持切换打字输入。
4. **「小念记得」可溯源长期记忆系统（`WHAT NIANNIAN REMEMBERS`）**
   - 暗金磨砂记忆弹窗展示每条记忆及首次记录时间；支持展开溯源查看原始对话摘录（「来自《某天标题》」+「去看看那天 →」直达粒子现场）、一键「遗忘 · 让它忘掉」单条删除，以及底部「告诉小念一件关于你的事…」手动录入。
5. **一键「整理日记」电影感衬线体视图 + 幂等沉淀为 MokkiNote 私密笔记**
   - 顶部中央胶囊无缝切换「对话 / 日记」，支持流式生成第一人称日记、就地编辑，以及携带 `Idempotency-Key` 幂等保存为 MokkiNote 正式 `PRIVATE` 笔记（自动打 `#念念` 标签、挂接原照片附件、写入 `sync_change_log` 多设备同步）。
6. **BYOK 多模态 AI 供应商配置与安全红线**
   - 新增管理员专属 `/api/v1/admin/ai/providers*`（JWT-only 拒 PAT），支持 OpenAI 兼容 / Anthropic / Gemini，API Key 经 `KEK_attach` HKDF + AES-256-GCM（严格 AAD 绑定）加密存储于 `0002_niannian.sql`，绝不明文落盘或回显（含流式脱敏防密钥回显）；所有外联请求经过拨号级 SSRF `netguard` 拦截私网/环回/云元数据 IP；念念会话/消息/记忆严格按 `owner_id` 个人隔离（其他管理员亦不可越权读取）并强制 `Cache-Control: private, no-store`。
7. **v1.1.0 独立实测验收（QA：`Gemini 4 Carbon (High)`）**
   - Go 全仓无缓存竞态回归（`CGO_ENABLED=1 go test -tags "sqlite_fts5" -race -count=1 ./...`）：**19 / 19 测试包 100% PASS（0 失败、0 跳过、0 竞态）**，`go vet` 0 错，`mokkinote 1.1.0` 构建通过；
   - Web 前端（`typecheck` / `test` / `build`）：`tsc` 0 错，**Vitest 15 文件 / 38 单测 100% PASS**，Vite 生产构建（3,827 模块）通过；
   - `old/mymemos` & `old/chouchou` 保持零变动，`mokkinote/app.png` SHA-256 保持不变。

---

## v1.0.0（2026-11-23）核心交付亮点

MokkiNote（默栖）`v1.0.0` 是一款从零独立设计与实现的现代化、自托管个人知识管理与笔记 Web 软件（预留统一版本化 `/api/v1` REST + SSE 契约，支持未来 Windows、macOS、Android、iOS 客户端扩展）：

1. **完全独立架构与纯 SQLite + SQLCipher 4 静态加密**
   - 后端基于 Go 1.27 + `chi/v5` + `go-sqlcipher/v4`（SQLCipher `4.4.2 community` CGO 页级 AES-256 静态加密），29 张规范化表 + `notes_fts` FTS5 全文检索，零 PostgreSQL/MySQL/MongoDB/Redis 依赖，零复制旧项目代码。
   - 外部主密钥 `master.key` 物理隔离 + `key-manifest.json` 双路径信封（`KEK_master` + 256-bit `RecoveryKey`），支持错密钥 Fail-Closed、`VACUUM INTO` 加密备份、`mokkinote keys rewrap-kek` / `rekey-db` / `recover` 裸机恢复。
2. **`old/mymemos/` 完整兼容与 Web 5 步无损迁移引擎（最高优先级）**
   - 支持 Web 4 MiB 分片上传（`X-Chunk-SHA256`）与服务端受限只读路径两种接入方式；强制“先复制 `.db`+`-wal`+`-shm` 三件套到隔离目录再只读打开”，源库 SHA-256 100% 字节不变。
   - 支持前端 32 字节 WAL 头检测与不可跳过缺失 `-wal` 高危告警、`PRAGMA table_xinfo()` 多版本列级自省（`v0.22`–`v0.28.1` 及 `chouchou 0.28.5` 26 表容错）、评论与主笔记递归分离、`foreign_keys(0)` 孤儿降级保留、4 类附件（`DATABASE`/`LOCAL`/`S3`脱敏/`EXTERNAL` + 绝对路径回退与 Zip Slip 防护）、未知表/列/JSON 键无损归档至 `legacy_import_extensions`、重复导入幂等去重、故障原子回滚及脱敏 JSON/Markdown 完整性对账报告。
3. **现代化 Markdown 编辑器与笔记管理**
   - 基于 CodeMirror 6 源码编辑 + `remark/rehype` 实时分栏预览（桌面三态切换、手机编辑/预览双 Tab + 键盘吸底工具条），支持 GFM 表格、代码块高亮（适配深色与 `midnight`）、KaTeX 公式、Mermaid（`strict`）、任务清单实时写回、斜杠命令、`#tag` 补全、拖拽/粘贴上传、严格 XSS 净化（已移除高危 `additionalScript` 任意 JS 注入）。
   - 支持置顶、归档、软删除墓碑恢复、多级标签树、标签配色与防窥模糊（`blurContent`）、独立评论、双链反链、Emoji 反应、过期分享链接与 PNG 分享图、实例 IANA 时区活动热力图与 FTS5 全文搜索。
4. **传统层级式思维导图（类 XMind）**
   - 独立文档持久化（`MindmapDocumentV1` 权威树 JSON + 乐观锁），基于 `d3-flextree + SVG` 可替换适配层，支持中心主题与多级分支、4 种自动布局、拖拽重组（严格防环路、`depth <= 32`、`nodes <= 2000`）、分支折叠、100 步 Undo/Redo、键盘快捷键、节点关联笔记（归档/删除优雅降级）、手机端大纲编辑+画布缩放浏览，以及 PNG/SVG/Markdown/JSON 导出（预留 `.xmind` 接口）。
5. **可选附件静态加密（默认明文，管理员可选开启）**
   - 默认不加密；管理员开启后采用 64 KiB 分块 AES-256-GCM（`MOKKIENC` 文件头 + 严格 AAD）支持音视频 HTTP `206 Range` 流式解密播放，采用 5 步崩溃安全单文件原子切换状态机（支持故障断点续跑与 `import_jobs` 全局互斥），开启后严禁明文缩略图落盘。
6. **认证安全与多设备服务端优先同步**
   - `BEGIN IMMEDIATE` + `instance_bootstrap(singleton=1)` 防 20 并发抢注 + 一次性 `Setup Token` + 初始化后永久关闭公开注册；Argon2id 密码哈希 + 可选 TOTP 2FA（事务级 CAS 防并发重放、10 枚一次性恢复码、持久化防爆破限流 + `MOKKINOTE_TRUSTED_PROXIES`、本地离线 `mokkinote admin reset-2fa` 锁死兜底）。
   - 单调递增 `sync_change_log` + SSE 租户隔离唤醒 + `expected_revision`/`If-Match` 乐观锁 `409 REVISION_CONFLICT` 双栏 Diff 三选一解决弹窗 + `410 SYNC_CURSOR_EXPIRED` 基线重建。
7. **现代磨砂玻璃（Glassmorphism）统一 UI 与 `app.png` 品牌资产**
   - 基于原图 [app.png](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/app.png)（原图零修改）衍生 11 枚 Favicon / Apple Touch / PWA（66% 安全区 Maskable）/ Logo 图标；灰绿嫩芽 `#5F745B` + 暖桃书签 `#D68D78` 温润磨砂体系，支持外观 × 材质（`glass|solid`）× 6+1 色板与 4 类无障碍降级。

---

## 2. 迁移与安全须知

1. **生产迁移前必须先做只读副本演练**：请先停止旧 `mymemos` 服务（或将 `.db` + `-wal` + `-shm` 三件套完整复制为只读副本），在测试环境核验《迁移完整性对账报告》计数恒等式与抽样附件哈希通过后再正式切换。
2. **离线双份保管 `RecoveryKey`**：丢失 `master.key` 且丢失 `RecoveryKey` 将导致 SQLCipher 数据库永久不可恢复。
3. **附件加密与旧备份说明**：开启附件静态加密不回溯清理历史备份；在 SSD / CoW 文件系统上，删除旧明文文件不保证物理扇区覆写擦除。

---

## 3. 已验证范围 vs. 未验证范围（诚实声明）

### 已 100% 自动化实测验证
- Go 后端与独立 QA 测试（`CGO_ENABLED=1 go test -tags "sqlite_fts5" -race -count=1 ./...`）：**16 / 16 测试包 100% PASS（零数据竞争）**，`go vet` 0 告警，`go build` 构建 `mokkinote 1.0.0` 通过。
- Web 前端（`npm run typecheck` / `npm run test` / `npm run build`）：**11 / 11 测试文件（31 / 31 用例）100% PASS**，`tsc --noEmit` 0 错误，Vite 生产构建（3,813 模块）通过。
- `mymemos` 迁移矩阵 `MIG-01` ~ `MIG-12` 对十大隔离合成夹具 **`F1` ~ `F10`**（覆盖 `v0.25`~`v0.28.1`、`chouchou 0.28.5`、WAL、孤儿记录、缺失附件、未知字段、故障回滚、幂等与 E2E）100% 实测通过。
- **真实 `old/mymemos 0.28.1` 二进制演练签核通过**（`TestRealMymemosBinaryDrill_StartGenerateMigrateAndVerify`）：在隔离临时目录运行真实 `memos-windows-amd64.exe` 生成包含真实用户/TOTP 2FA/PAT/明文 AI 配置/置顶归档笔记/防窥标签/评论/双链/反应/分享/Windows 绝对路径 `LOCAL` 附件与 `.thumbnail_cache` 的真实 `memos_prod.db`，通过 MokkiNote HTTP 5 步迁移 API 完成零改动源文件 SHA-256、全量数据与附件字节校验（含 S9 附件静态加密前后 `SHA-256` 一致）、FTS5 搜索、导图关联、增量同步与重复导入幂等闭环（详见 `docs/reports/qa-report.md` 第 13 节）。
- **裸机灾难恢复演练**（`TestPhase5_FullLifecycle_HTTP_E2E_And_BareMetalDisasterRecovery`）：模拟销毁 `master.key`，仅凭离线 `RecoveryKey` + 加密备份成功在全新环境重建服务，2FA 登录、原生笔记、迁移笔记、思维导图、加密附件 `206 Range` 播放 100% 完好。
- `old/mymemos` 与 `old/chouchou` 100% 原始未改，`mokkinote/app.png` SHA-256 保持 `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A`。

### 尚未实测的外部环境依赖范围（待后续补充）
1. **用户远程私密生产库首次正式切换预检**：已完成真实 `old/mymemos 0.28.1` 二进制生成库的完整迁移演练签核；若你的远程线上生产库包含历史上曾由人工/脚本额外修改过的未知结构，正式切换前仍请按 `DEPLOYMENT.md` 先以停服后的只读三件套副本执行一次 Dry-Run 核对。
2. **Docker 容器镜像实时构建与启动烟测**：本机 Windows 未安装 `docker` CLI，已完成 `Dockerfile`、`docker-compose.yml` 与 `.env.example` 静态合规校验，容器构建与启动烟测需在配备 Docker Engine 的 Linux/CI 环境执行。
3. **真实浏览器无头 E2E（Playwright）**：前端逻辑、XSS 净化、冲突弹窗、导图树与 5 步迁移向导已通过 Vitest + Testing Library 验证，后端全链路已通过真实回环 HTTP E2E 验证；跨浏览器视觉回归（Playwright）可按 `TEST_PLAN.md` 在安装浏览器运行时后执行。
