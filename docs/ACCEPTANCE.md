# MokkiNote（默栖）阶段及最终验收标准 (`ACCEPTANCE.md`)

> 文档版本：v1.0（Phase 5–6 最终验收对照表）  
> 文档负责人：项目经理 & 测试工程师  
> 最后更新：2026-11-23

---

## 1. 核心验收铁律核查结果

- [x] **只读隔离红线**：`GATE-01` 实测 `git -C old/mymemos status --porcelain` 与 `git -C old/chouchou status --porcelain` 均为空。
- [x] **品牌图标保护**：`GATE-02` 实测 `mokkinote/app.png` SHA-256 恒等于 `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A`，11 枚衍生图标完整。
- [x] **零敏感泄漏**：`GATE-03` 实测仓库跟踪文件与工作区零 `.db`/`.sqlite*`/`.key`/`.env` 泄漏。
- [x] **零 Critical/High 安全缺陷**：全部 16/16 Go 包（`-race`）与 11/11 Web 测试套件通过，无未修复高危安全缺陷。

---

## 2. 阶段准出核查（Phase 0 ~ Phase 6）

- [x] **Phase 0**：工作区、安全隔离路径（`old/chouchou/`）、`app.png` 验真、Swarm 团队建制完成。
- [x] **Phase 1**：`old/mymemos` 与 `old/chouchou` 全面只读审计完成，用户批准 Q1–Q8（`DEC-009`），提交 `1d2d39b`。
- [x] **Phase 2 & 3**：7 份设计文档定稿并交叉评审闭合 B1–B4 & M1–M8，临时 Claude 顾问结束协作（`DEC-010`），用户批准总体设计与方案 A 工具链（`DEC-011`），提交 `967aaa6`。
- [x] **Phase 4（M1–M3）**：独立实现 SQLCipher 4 底座、认证/2FA、笔记/Markdown 编辑器/附件与 S9 加密开关/思维导图/多设备同步、`mymemos` 迁移引擎（含授权协同 Codex `gpt-6.2-sol` `high` `DEC-012`）与 Web 5 步向导，本地提交 `c94cbc8` / `7c182d4` / `0699117`。
- [x] **Phase 5**：全链路回环 HTTP E2E + 裸机灾难恢复演练（`tests/phase5_e2e`）+ **真实 `old/mymemos 0.28.1` 二进制生成真库端到端演练（`TestRealMymemosBinaryDrill_StartGenerateMigrateAndVerify`）** + 16/16 Go 包 `-race` + 11/11 Web 测试（31/31 用例）+ `vite build` 全部实测通过。
- [x] **Phase 6**：16 份核心文档齐备（含 `DEPLOYMENT.md`、`BACKUP_RESTORE.md`、`RELEASE_NOTES.md`），版本号升至 `1.0.0`，架构师最终签核通过并已推送 `origin/main`（`db29c1e`）。
- [x] **v1.1.0「念念」专题里程碑（DEC-014）**：独立实现 `0002_niannian.sql`、BYOK 加密多模态 AI/Whisper + SSRF `netguard`、Three.js 3D 照片粒子画布、三视图画廊、方案 A 实时声波语音、可溯源「小念记得」长期记忆与幂等转私密笔记，由 `qa`（`Gemini 4 Carbon (High)`）独立验收 **19/19 Go 包 `-race` + 15/15 Web 文件（38/38 用例）全绿签核通过**。

---

## 3. 最终交付 16 项硬性验收对照表（对应章程第十五条）

| # | 最终交付项 | 当前验收状态 | 实测证据 / 诚实边界说明 |
| --- | --- | --- | --- |
| 1 | 独立开发的 MokkiNote Web 软件 | **已通过** | 独立 Go 1.27 + React 19 实现，架构师正则扫描零旧代码/旧栈污染；`go build` & `vite build` 通过 |
| 2 | 独立技术架构及 SQLCipher 数据库 | **已通过** | 仅 SQLite + SQLCipher `4.4.2 community`（29 表 + `notes_fts`）；`tests/gate00` 验证非明文头与错密钥 Fail-Closed |
| 3 | `old/mymemos/` SQLite 完整兼容与可靠迁移 | **已通过签核（合成 `F1`~`F10` + 真实 `old/mymemos 0.28.1` 二进制演练全通过）** | `F1`~`F10`（`MIG-01`~`MIG-12`）与**隔离运行的真实 `old/mymemos` 二进制生成库**（`memos_prod.db` + Windows 绝对路径 `LOCAL` 附件 + 2FA/PAT/AI 脱敏 + S9 加密切换 + 幂等重跑）10/10 `-race` 100% 通过（详见 `qa-report.md` 第 13 节）；用户远程私密生产库在正式切换时请按手册先对副本跑一次预检核对 |
| 4 | `chouchou` 功能尽可能完整复刻与兼容 | **已通过（按 DEC-009 批准范围）** | `F5-chouchou-v0285` 26 表迁移实测无报错并无损归档；已按用户批准移除 `additionalScript` 与 C# 桌面薄壳 |
| 5 | Web 可操作数据导入迁移与完整性报告 | **已通过** | `MigrationWizardPage.tsx` 5 步向导 + 32B WAL 探测 + `handlers_m3_migration.go` + `MIG-12` 计数恒等式与零密钥泄露校验 |
| 6 | 统一、版本化且有文档的 API | **已通过** | `docs/API_SPEC.md` + `docs/openapi.yaml`（78 路径/103 操作/151 Schema），面向 Web 与未来多端 |
| 7 | 首次初始化管理员、账号密码登录及可选 TOTP 2FA | **已通过** | `tests/m1_security` + `tests/phase5_e2e` 实测 20 并发抢注、Setup Token、Argon2id、10 并发 TOTP CAS、持久化限流与 `admin reset-2fa` |
| 8 | 多设备自动同步、版本检测与冲突保护 | **已通过** | `tests/m2_integration` + `ConflictModal.test.tsx` 实测 `sync_seq`、`409` 快照三选一、墓碑、`410` 游标过期与 SSE 隔离 |
| 9 | 完整 Markdown 编辑器 | **已通过** | CodeMirror 6 + `remark/rehype` 实时分栏预览、GFM/KaTeX/Mermaid/XSS 净化与移动端工具条（`MarkdownEditor`/`MarkdownRenderer` 测试全绿） |
| 10 | 传统层级式思维导图 | **已通过** | `d3-flextree + SVG` 4 布局、防环路拖拽、`depth<=32`/`nodes<=2000`、100 步 Undo/Redo、笔记关联降级、手机大纲模式与 PNG/SVG/MD/JSON 导出 |
| 11 | 现代磨砂玻璃自适应统一 UI | **已通过** | `tokens.css` + `components.css` 三维正交主题 + L0–L3 玻璃 + 4 类无障碍降级 + 三端布局，通过 UI/UX 抽检 |
| 12 | 基于 `app.png` 的完整品牌图标资源 | **已通过** | `app.png` SHA-256 零变动，衍生 11 枚全套 Favicon/Apple Touch/PWA Maskable(66%)/Logo |
| 13 | SQLCipher 数据库加密及管理员可选附件加密 | **已通过** | 默认明文 + S9 5 步原子切换故障注入回滚/续跑 + 64KiB 分块 AEAD HTTP `206 Range` + 裸机 `RecoveryKey` 恢复演练通过 |
| 14 | 完整自动化测试、迁移测试、安全测试与验收报告 | **已通过** | 16/16 Go `-race` 包 + 11/11 Web 测试文件全绿，完整实测记录留存于 `docs/reports/qa-report.md` |
| 15 | 自托管部署、升级、密钥管理、备份与恢复文档 | **已通过（Docker 实机构建待 Docker 环境）** | `DEPLOYMENT.md`、`BACKUP_RESTORE.md`、`Dockerfile`、`docker-compose.yml`、`.env.example` 已全部交付并经架构签核；裸机恢复自动化实测通过；本机无 Docker CLI 故容器运行烟测待 Linux/CI 执行 |
| 16 | 完整源代码、Git 提交记录、16 份文档与工作报告 | **已通过** | 全部 16 份核心文档 + 6 份 Agent 独立工作报告 + 分阶段本地 Git 提交历史完整（严守规则未执行未经许可的 `git push`） |
