# MokkiNote（默栖）数据库兼容与迁移规范 (`MIGRATION_SPEC.md`)

> 文档版本：v0.1（Phase 1 源码审计基线，待 Phase 2 结合新数据模型冻结字段级精确映射 v1.0）  
> 文档负责人：技术架构师 & 后端工程师起草，测试工程师复核，项目经理汇总  
> 最高优先级声明：**完整兼容 `old/mymemos/` 实际使用的 SQLite 数据库是不可降低的核心交付要求。**

---

## 1. 现状与验证边界（诚实声明）

1. **已从源码验证的范围**：
   - `old/mymemos`（HEAD `dd55dba4`）完整 SQLite DDL（`store/migration/sqlite/LATEST.sql`、`0.2`~`0.28/00` 共 54 个迁移脚本，SchemaVersion = **`0.28.1`**，11 张表）、`proto/store/*.proto` 载荷定义、SQLite 连接 PRAGMA 及附件 4 种存储模式。
   - `old/chouchou`（HEAD `94404d06`）基于 `mymemos` 新增的 4 组迁移（`0.28/01`~`04`，SchemaVersion = **`0.28.5`**，共 26 张表）及信封加密/预检逻辑。
2. **尚未验证的范围（关键缺口）**：
   - 经递归检索，`old/mymemos/` 与 `old/chouchou/` 中**均不存在任何真实 `.db` / `.sqlite` / `.db-wal` / `.db-shm` 文件与真实 `assets/` 附件目录**。
   - `old/chouchou/docs/operations/sqlite-upgrade.md` 明确指出，用户线上经 Claude 修改过的生产数据库尚未被检视与测试。
   - **验收红线**：在获得真实样本数据库（或用户本机脱敏演练反馈）并通过端到端验收前，绝不宣称“已完成真实库兼容验收”。当前阶段先以 `F1`~`F10` 十大合成夹具建立自动化测试门禁，并请求用户在 Phase 2 前提供不含内容的 `.schema` 与版本采样、在 Phase 5 前完成真库副本演练。

---

## 2. `old/mymemos` 真实 SQLite 结构与已识别的高危兼容陷阱

### 2.1 11 张核心表概览（Schema `0.28.1`）
`system_setting`、`user`、`user_setting`、`memo`、`memo_relation`、`attachment`、`idp`、`inbox`、`reaction`、`memo_share`、`user_identity`（另需兼容历史 `<0.28` 版本遗留的 `resource`、`memo_organizer`、`webhook`、`activity`、`tag`、`migration_history` 表）。

### 2.2 源码级发现的 7 大兼容陷阱（迁移器必须处理）

| # | 陷阱 | 源码证据 | MokkiNote 迁移器强制对策 |
| --- | --- | --- | --- |
| 1 | **外键长期关闭导致孤儿记录常态化** | `sqlite.go` 硬编码 `_pragma=foreign_keys(0)` | 按拓扑序导入；指向已删 `memo_id` 的附件自动降级为 `memo_id = NULL` 保留文件；孤儿 `memo_relation`/`reaction`/`memo_share` 隔离归档并记入报告，绝不崩溃或静默丢弃 |
| 2 | **评论与主笔记共用 `memo` 表** | `memo_relation(type='COMMENT')` | 导入前先根据 `memo_relation` 分离评论与顶层笔记，防止评论污染主笔记流 |
| 3 | **附件 4 模混存与 `LOCAL` 绝对路径源码缺陷** | `attachment_service.go:458-470`（绝对路径分支永不转相对路径）+ v0.27 前后 DB Blob 与 LOCAL 混存 | 同时支持 `DATABASE` (`blob`)、`LOCAL`（兼容相对路径、Windows `\`/Linux `/`、安全剥离历史绝对路径前缀并防路径穿越/符号链接逃逸）、`S3`（保留脱敏元数据）、`EXTERNAL`（保留外链）；缺失磁盘文件标记 `missing_blob` 写入报告但不中断主流程 |
| 4 | **`mode=ro` 打开 WAL 原库仍可能生成 `-shm`** | `old/chouchou/docs/operations/sqlite-upgrade.md` | **严禁在任何模式下直接打开用户原始数据库文件**；必须先将 `.db` + `-wal` + `-shm` 三件套完整复制至受控隔离临时目录后再执行校验与读取 |
| 5 | **旧版 `protojson` `DiscardUnknown: true` 与 `chouchou` 死板 DDL 匹配** | `common.go:5-9`、`sqlite_preflight.go` | 采用 `PRAGMA table_xinfo()` 列级自省 + 宽容读取；任何未知表、未知列及 JSON 差集键全部无损归档至 `legacy_import_extensions` 表并在报告呈现 |
| 6 | **跨实体隐式引用格式** | `reaction.content_id = "memos/" + uid`；`inbox.message` 内嵌整型 `memo_id`/`related_memo_id` | 维护新旧 ID/UID 映射表，自动解析 `"memos/"` 前缀并重写 `inbox` 内嵌整型 ID |
| 7 | **2FA 密钥耦合与明文外部密钥** | `TWO_FACTOR.secretCiphertext` 依赖 `HKDF(BASIC.secretKey)`；`STORAGE`/`AI`/`NOTIFICATION`/`idp` 含明文密钥 | 不迁移旧会话、`REFRESH_TOKENS`、`PERSONAL_ACCESS_TOKENS`、`BASIC.secretKey` 及明文外部 API/S3/SMTP 密钥；2FA 密钥默认不直接激活（迁移后由管理员在新系统安全重绑），或按用户批准方案处理 |

---

## 3. 迁移核心流程与可靠性设计

1. **Web 可操作 5 步向导**：
   - Step 1：接入源库（Web 分片上传 `.db` + 可选 `-wal`/`-shm` + 附件压缩包，或服务端受限本地只读路径）；检测 SQLite 文件头 WAL 标志（字节偏移 18–19 == 2），若处于 WAL 模式却未提供 `-wal` 则强制发出高危警告。
   - Step 2：复制三件套至隔离快照目录 → 校验原件 SHA-256 → 对副本执行 `PRAGMA integrity_check` 与列级自省 Dry-Run 预检 → 展示统计预览、异常/孤儿/未知字段提示及**旧用户 → 新管理员安全映射表单**。
   - Step 3：异步迁移执行（持久化 `import_jobs` 状态机，支持断网重连查询进度）。
   - Step 4：数据库元数据在事务内原子提交，附件先写入 `<attachments_staging>/<job_id>/` 并校验 SHA-256，提交成功后原子切入正式附件存储（若开启附件加密则直接流式加密落盘）；任一环节失败完整回滚并清理临时目录。
   - Step 5：生成脱敏《迁移完整性对账报告》（支持 Web 查看与 JSON/Markdown 下载），验证计数恒等式 `SourceCount == Imported + SkippedIdempotent + QuarantinedOrphan` 及抽样/全量内容与附件字节 SHA-256 一致性。
2. **幂等与防重复导入**：
   - 基于 `(source_fingerprint, entity_type, source_key)` 建立唯一映射表 `import_entity_map`，重复导入默认 `skip-existing`，绝不产生重复笔记或覆盖用户在 MokkiNote 中已编辑的内容。
3. **账号安全映射**：
   - MokkiNote 必须先独立完成首次管理员初始化，严禁被旧库直接覆盖管理员凭据。
   - 单用户旧库默认归属至当前初始化管理员并保留原创建者元数据；多用户旧库由管理员在向导中选择“归集至当前管理员”或“创建锁定态受限用户（需重置密码与重绑 2FA）”。
4. **`old/chouchou` (`0.28.5`) 兼容策略**：
   - 核心 11 张标准表直接复用 `mymemos` 迁移管线（自动过滤 `AttachmentPayload.theme_image` 与未确认的 `niannian_session_id` 临时图片，防止污染普通附件库）。
   - 其余 15 张扩展表（`niannian_*`、`ledger_*`、`crypto_key*`、`ai_credential`、`user_theme`/`theme_asset`）识别后默认无损归档而不报错阻断；如用户确认需解密迁移 `ledger`/`niannian` 密文，需在隔离环境提供 `CHOUCHOU_MASTER_KEY_FILE` 或 `.chouchou-ledger` 备份文件。

---

## 4. 迁移验收测试矩阵摘要（详见 `qa-report.md`）

- 覆盖 12 大类 18 项 P0/P1 测试用例（`MIG-01` ~ `MIG-12`）：正常全量、多版本 `v0.22`~`v0.28.5`、空库与大文件、缺失附件与路径分隔符、孤儿记录与坏 JSON、物理页损坏阻断、未知表/列/JSON 无损归档、未 checkpoint 的 WAL/SHM 三件套一致性与原件零修改 SHA-256 校验、重复导入幂等、故障注入原子回滚、旧账号安全映射、迁移后端到端读写搜/附件/同步闭环、报告脱敏审计。
- 夹具分两层：**L1 合成夹具 `F1`~`F10`**（在隔离 `t.TempDir()` 生成，绝不触碰 `old/`）；**L2/L3 用户真实/脱敏库 `.schema` 指纹与副本演练**（最终宣称“真库完整兼容”的硬性门槛）。
