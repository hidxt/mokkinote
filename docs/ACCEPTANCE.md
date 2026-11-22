# MokkiNote（默栖）阶段及最终验收标准 (`ACCEPTANCE.md`)

> 文档版本：v0.1（Phase 1 验收基线，Phase 2 细化为可判定 Given/When/Then 条款后冻结为 v1.0）  
> 文档负责人：项目经理 & 测试工程师

---

## 1. 核心验收铁律

1. **证据优先**：每一条验收项必须提供可复现命令、测试报告路径或结构化对账文件，严禁口头“基本可用”。
2. **诚实声明**：任何未获得真实数据验证或未覆盖的范围，必须明确标为“未验证”，严禁混入“已通过”。
3. **只读红线**：任一阶段验收前必须核验 `git -C old/mymemos status --short` 与 `git -C old/chouchou status --short` 为空，且 `mokkinote/app.png` SHA-256 恒等于 `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A`。
4. **安全否决**：存在任何未修复的 Critical / High 安全缺陷时，禁止通过阶段或最终验收。

---

## 2. Phase 0 & Phase 1 准出核查（当前已完成自检，待用户确认）

- [x] 工作区、新仓库、`old/mymemos/`、`old/chouchou/` 安全隔离路径与 Git 状态全部核查无误。
- [x] `mokkinote/app.png` 已验真（1254×1254 PNG，32bpp ARGB 透明底，SHA-256 锁定），原图未改动。
- [x] 5 个固定 Swarm Agent 与临时 Claude 规划顾问严格按指定模型运行并交付 6 份独立审计报告。
- [x] `old/mymemos`（11 表，`0.28.1`）与 `old/chouchou`（26 表，`0.28.5`）完整源码审计完成，并如实报告无真实 `.db` 样本缺口。
- [x] `.gitignore` 零泄漏基线与 Phase 1 核心治理文档已建立。
- [x] 用户已书面审批 Phase 1 决策（DEC-009），完成本地基线提交 `1d2d39b`。

## 2.5 Phase 2 & Phase 3 准出核查（已完成交叉评审，待用户批准总体设计）

- [x] 全部 7 份核心设计文档达到 `v1.0 Cross-Reviewed`：`ARCHITECTURE.md`、`DATABASE_SPEC.md`、`API_SPEC.md`、`MIGRATION_SPEC.md`、`SECURITY.md`、`UI_DESIGN_SPEC.md`、`TEST_PLAN.md`（及前端技术设计 `frontend-report.md` §7–§8）。
- [x] `planner-advisor` 终审提出的全部 Blocker（B1–B4）与 Major（M1–M8）100% 闭合，临时规划顾问已按章程终止协作。
- [x] 本机工具链实测完成，前端统一锁定 `npm`，后端 SQLCipher CGO 前置门禁 `GATE-00` 已写入 `TEST_PLAN.md`。
- [x] 复核 `old/mymemos`、`old/chouchou` 保持零写入，`app.png` SHA-256 保持不变。
- [x] 用户已正式批准 Phase 2–3 总体设计方案、方案 A（Windows GCC/SQLCipher CGO）及安全边界声明（DEC-011），正式进入 Phase 4 开发。

---

## 3. 最终交付 16 项硬性验收清单（对应章程第十五条）

| # | 最终交付项 | 硬性验收判定条件 |
| --- | --- | --- |
| 1 | 独立开发的 MokkiNote Web 软件 | 完整可构建可运行，源码独立设计与实现，未直接复制 Memos 业务代码 |
| 2 | 独立技术架构及 SQLCipher 数据库 | 仅使用 SQLite + SQLCipher；文件头非 `SQLite format 3\000`；错密钥 fail-closed 拒绝启动 |
| 3 | `old/mymemos/` SQLite 完整兼容与可靠迁移 | 合成夹具 `F1`~`F10`（`MIG-01`~`MIG-12`）100% 通过 + **真实/脱敏 `mymemos` 数据库副本演练通过**（若未获真库样本则诚实标为“合成通过/真库待验”，不得宣称最终真库兼容完成） |
| 4 | `chouchou` 功能尽可能完整复刻与兼容 | 所有经用户批准保留的功能完整实现；未纳入首期的扩展表数据在迁移时无损归档不报错 |
| 5 | Web 可操作数据导入迁移与完整性报告 | 全流程通过 Web UI 完成（含预检、账号映射、进度、脱敏报告下载与计数/哈希对账恒等式闭合） |
| 6 | 统一、版本化且有文档的 API | `/api/v1` OpenAPI 规范与实现一致，前后端共用契约，预留未来多端接入 |
| 7 | 首次初始化管理员、账号密码登录及可选 TOTP 2FA | 20 并发抢注仅 1 成功、Setup Token 用后即废、公开注册关闭、Argon2id 哈希、TOTP 事务防重放 + 持久化限流 + 恢复码 + 本地 CLI 锁死兜底 |
| 8 | 多设备自动同步、版本检测与冲突保护 | 单调 `sync_seq` 增量拉取 + 乐观锁 `409 Conflict` + 冲突对比三选一解决（0 静默覆盖丢数据）+ 墓碑同步 |
| 9 | 完整 Markdown 编辑器 | 源码 + 实时预览、GFM/表格/代码块/KaTeX/Mermaid/链接/图片附件、严格 XSS 净化、移动端适配 |
| 10 | 传统层级式思维导图 | 中心主题、多级分支、增删改、拖拽重组（防环路）、折叠、自动布局、缩放平移、自动保存持久化、与笔记关联、导出能力预留 |
| 11 | 现代磨砂玻璃自适应统一 UI | 统一 Design Token、4 级玻璃材质与无障碍降级、Desktop/Tablet/Mobile 三端响应式无溢出 |
| 12 | 基于 `app.png` 的完整品牌图标资源 | 源图 `app.png` 字节零改动，衍生全套 Favicon / Apple Touch / PWA（含 maskable）/ UI Logo |
| 13 | SQLCipher 数据库加密及管理员可选附件加密 | 附件默认明文；开关切换驱动单文件原子加解密状态机，注入故障零损坏；分块 AEAD 校验防篡改且不落盘明文缩略图 |
| 14 | 完整自动化测试、迁移测试、安全测试与验收报告 | 单元、集成、E2E、`MIG-01`~`MIG-12`、`SEC-01`~`SEC-12` 全部留存真实可复现测试报告 |
| 15 | 自托管部署、升级、密钥管理、备份与恢复文档 | `DEPLOYMENT.md`、`BACKUP_RESTORE.md` 完整且经裸机恢复演练验证 |
| 16 | 完整源代码、Git 提交记录、16 份文档与工作报告 | Git 历史清晰、零敏感数据/旧库文件入仓、`old/*` 保持 100% 原始未改 |
