# MokkiNote（默栖）统一 API 契约规范 (`API_SPEC.md`)

> 文档版本：v1.0 Cross-Reviewed（Phase 3 跨角色交叉评审定稿，等待用户审批后冻结为 v1.0）  
> 文档负责人：后端工程师（Backend Engineer）  
> 交叉评审对齐：`ARCHITECTURE.md`、`DATABASE_SPEC.md`、`SECURITY.md`、`MIGRATION_SPEC.md`、`UI_DESIGN_SPEC.md`、`TEST_PLAN.md`、`frontend-report.md`（§7）  
> 权威 OpenAPI 契约路径：`mokkinote/docs/openapi.yaml`（Phase 4 M1 随后端路由同步产出，作为前端 `openapi-typescript` 唯一代码生成输入）  
> 适用范围：MokkiNote 首阶段响应式 Web / PWA，以及未来 Windows、macOS、Android、iOS 客户端  
> 决策依据：`DECISIONS.md`（DEC-001 ~ DEC-009）、`PROJECT_SPEC.md`（v0.2）、`SECURITY.md`（v1.0 Cross-Reviewed）

---

## 1. 设计原则与全局协议约定

### 1.1 版本化路径、命名边界与传输协议
- **基础路径**：所有业务 HTTP API 挂载在 `/api/v1` 前缀下；未来发生破坏性变更时升级至 `/api/v2`，绝不破坏已发布客户端契约。
- **严格命名边界（跨层零歧义）**：
  - **SQL 数据库表与列名**：统一 `snake_case`（详见 `DATABASE_SPEC.md`）。
  - **HTTP JSON 请求/响应字段名**：统一 **`camelCase`**（如 `serverRevision`, `serverSnapshot`, `serverUpdatedAt`, `expectedRevision`, `clientMutationId`, `blobStatus`, `walMissingWarning`）。
  - **HTTP 查询参数**：统一 **`snake_case`**（如 `since_seq`, `order_by`, `order_dir`, `media_ticket`, `share_token`）。
- **数据格式**：
  - 请求与响应体默认使用 `application/json; charset=utf-8`（文件分片上传与流式下载除外）。
  - 主键标识符统一采用服务端生成的不透明字符串 ID（UUIDv7，示例 `"0195c1e8-4f2a-7b10-9c3d-8a1f2e3d4c5b"`），不暴露底层自增整型主键值。
  - 时间戳统一使用 **RFC 3339 UTC 字符串（毫秒精度）**，示例 `"2026-11-22T12:00:00.000Z"`（数据库内部以 UTC Unix 毫秒整数 `*_ms` 存储）；日历按日聚合按服务端配置的实例 **IANA 时区**（如 `"Asia/Shanghai"`）计算。
- **实时通道**：使用标准 Server-Sent Events（SSE）：
  - 多设备同步事件流：`GET /api/v1/sync/events`
  - 迁移任务进度流：`GET /api/v1/admin/migrations/jobs/{jobId}/events`
  - 附件加密切换进度流：`GET /api/v1/admin/storage/encryption/jobs/{jobId}/events`

### 1.2 统一响应信封与错误模型

#### 成功响应信封
```json
{
  "data": {},
  "meta": {
    "requestId": "req_0195c1e9a4b2",
    "serverTime": "2026-11-22T12:00:00.000Z"
  }
}
```
列表接口在 `meta` 中统一附带游标分页字段：
```json
{
  "data": {
    "items": []
  },
  "meta": {
    "requestId": "req_0195c1e9a4b2",
    "nextCursor": "eyJ0cyI6MTc2MzgxMjgwMDAwMCwiaWQiOiIwMTk1Li4uIn0",
    "hasMore": true,
    "total": 128
  }
}
```
> 游标 `cursor` 为服务端签发的不透明 Base64URL 编码结构，默认每页 `limit=30`（允许范围 `1..100`；同步增量接口 `1..500`）。

#### 错误响应信封
```json
{
  "error": {
    "code": "REVISION_CONFLICT",
    "message": "Resource revision mismatch",
    "details": {
      "entityType": "note",
      "entityId": "0195...",
      "expectedRevision": 4,
      "serverRevision": 5,
      "serverUpdatedAt": "2026-11-22T12:01:02.120Z",
      "serverSnapshot": {
        "id": "0195...",
        "contentMd": "...",
        "revision": 5,
        "updatedAt": "2026-11-22T12:01:02.120Z"
      }
    },
    "requestId": "req_0195c1e9a4b3"
  }
}
```

#### 标准 HTTP 状态码与机器错误码映射表

| HTTP 状态码 | 机器错误码 (`error.code`) | 典型触发场景与客户端预期行为 |
| :--- | :--- | :--- |
| `400` | `INVALID_ARGUMENT` | 参数格式非法、非法游标、未知字段、无效时区、思维导图树环路或超深（`>32` 层 / `>2000` 节点 / `>2 MiB`） |
| `401` | `UNAUTHENTICATED` | 缺少/过期/已撤销的 Access Token、Refresh Token 或 PAT；归档/禁用用户访问 |
| `401` | `INVALID_CREDENTIALS` | 用户名或密码错误（统一模糊提示，防枚举） |
| `403` | `FORBIDDEN` | 跨用户访问私密资源（IDOR）、非管理员调用 `/admin/*` 接口 |
| `404` | `NOT_FOUND` | 资源不存在、已过期的分享链接、无权感知存在性的资源 |
| `409` | `REVISION_CONFLICT` | **乐观锁版本冲突**（`If-Match` / `expectedRevision` 不匹配）；响应 `details` 必含 `serverRevision` 与 `serverSnapshot`，前端弹出冲突三选一解决流 |
| `409` | `ALREADY_EXISTS` | 唯一约束冲突（用户名、标签名、重复 `Idempotency-Key` 但请求体摘要不一致） |
| `409` | `OPERATION_IN_PROGRESS` | 后台互斥长作业冲突（`import_jobs` 运行中禁止触发 `attachment_encryption_jobs`，反之亦然，满足 M5） |
| `410` | `BOOTSTRAP_LOCKED` | 实例已完成首次管理员初始化，永久拒绝 `/bootstrap/init` |
| `410` | `SYNC_CURSOR_EXPIRED` | `GET /api/v1/sync/changes?since_seq=` 游标早于服务端保留窗口，客户端须触发全量分页基线重建并重置游标 |
| `412` | `PRECONDITION_FAILED` | 缺少必要前置条件（如未完成预检直接执行迁移、系统未就绪） |
| `413` | `PAYLOAD_TOO_LARGE` | 请求体或附件超过服务端配置上限 |
| `422` | `VALIDATION_ERROR` | 字段语义校验失败（弱密码、文件名违规、迁移账号映射不完整） |
| `428` | `TWO_FACTOR_REQUIRED` | 账号密码校验通过，但启用了 TOTP 2FA；响应返回短期单用途 `challengeToken`（5 分钟有效），**绝不使用 `401`** 以防客户端误触发 token refresh |
| `429` | `RATE_LIMITED` | 触发登录/2FA/上传持久化限流；响应头附带 `Retry-After`，`details` 含 `lockedUntil` |
| `500` | `INTERNAL_ERROR` | 服务端内部异常（响应严禁暴露密钥、SQL、文件路径或堆栈） |
| `503` | `STORAGE_MIGRATING` | 附件加密切换或维护锁期间拒绝冲突操作 |

### 1.3 认证方式、多端适配与安全头

1. **认证方式（面向 Web 与未来多端）**：
   - **Web / PWA**：短效 Access Token（15 分钟，仅驻留 JS 内存，严禁写入 `localStorage`，通过 `Authorization: Bearer <access_token>` 发送）+ 长效 Refresh Token（30 天滑动轮换，Cookie 名称 **`mokki_refresh`**，属性 **`HttpOnly; SameSite=Lax; Path=/api/v1/auth`**，HTTPS / `X-Forwarded-Proto: https` 下强制 `Secure`）。
   - **未来原生客户端（Windows/macOS/Android/iOS）与脚本**：支持 `Authorization: Bearer <access_token>` + `X-Client-Type: desktop|mobile`（允许通过系统 Keychain / DPAPI 持有 Refresh Token 在 Body 中轮换），以及个人访问令牌 `Authorization: Bearer mk_pat_<random>`（仅限常规业务 API，严禁用于初始化、修改密码、2FA 变更、附件加密开关或密钥轮换等高危管理操作）。
2. **乐观锁与幂等性**：
   - **乐观锁**：所有可变文档（笔记、评论、思维导图、偏好、标签样式、快捷筛选）的更新与删除必须携带 `expectedRevision`（请求体）或 `If-Match: "<revision>"`（请求头）；服务端在成功响应返回 `ETag: "<new_revision>"`。
   - **写幂等键**：所有创建类与离线同步重放写操作支持请求头 `Idempotency-Key: <uuid>`（或 `clientMutationId`），服务端按 `(owner_id, idempotency_key, method_path)` 落库 `idempotency_records` 缓存 7 天结果（含请求体 SHA-256 一致性校验；同键异体返回 `409 ALREADY_EXISTS`）。
3. **全局强制安全、CSRF 与禁缓存响应头**：
   - 除明确标注公开缓存策略的接口（如公开分享附件且所属笔记为 `PUBLIC`）外，所有 `/api/v1/*` 响应**强制注入**：
     - `Cache-Control: private, no-store`
     - `Pragma: no-cache`
     - `Expires: 0`
     - `X-Content-Type-Options: nosniff`
     - `X-Frame-Options: DENY`
     - `Referrer-Policy: no-referrer`（尤其防止含 `media_ticket` / `share_token` 的附件直链发生 Referer 泄漏）
   - **Cookie 端点 CSRF 防护（`POST /api/v1/auth/refresh`、`POST /api/v1/auth/logout`）**：
     1) 强制校验自定义请求头 **`X-Requested-With: MokkiNote`**（阻断跨站简单表单/无预检请求）；
     2) 严格校验 `Origin`（缺失时回退 `Referer`）与服务端实例同源精确匹配；
     3) 其余全部写接口强制要求 `Authorization: Bearer` 头（绝不接受纯 Cookie 鉴权写操作），从机制上免疫 CSRF（满足 `SEC-03`）。

---

## 2. 端点详细契约

### 2.1 引导初始化、认证、会话、PAT 与 TOTP 2FA

| 方法 | 路径 | 认证 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/bootstrap/status` | 公开 | 查询实例初始化状态（仅返回 `initialized: bool`、`recoveryKeyConfirmed: bool`、`setupTokenRequired: bool`、`version`，不泄露任何用户信息） |
| `POST` | `/api/v1/bootstrap/init` | 公开（一次性 `Setup Token`） | 首次创建管理员账号。内部执行 `BEGIN IMMEDIATE` + `instance_bootstrap(singleton=1)` 原子防抢注；完成后永久锁定并返回 `410 BOOTSTRAP_LOCKED`；响应一次性返回离线恢复密钥明文（仅首次建库时返回一次，绝不落库）及其 `recoveryKeyFingerprint` |
| `POST` | `/api/v1/bootstrap/acknowledge-recovery` | 管理员（Bearer） | 首次初始化 Step 3 恢复密钥强制确认闭环（满足 `TC-SEC-S06-A`）：管理员提交抄录后的恢复密钥校验片段（末 8 位或完整校验哈希 `recoveryKeyChecksum`），服务端常量时间比对 `recoveryKeyFingerprint` 通过后将 `instance_bootstrap.recovery_key_confirmed` 置为 `1`，解锁完整工作区 |
| `POST` | `/api/v1/auth/login` | 公开 | 账号密码登录。未启 2FA 直接签发会话；已启 2FA 返回 `428 TWO_FACTOR_REQUIRED` + `challengeToken`（5 分钟有效） |
| `POST` | `/api/v1/auth/2fa/verify` | `challengeToken` | 提交 6 位 TOTP 码或一次性恢复码完成二步登录；原子校验 `last_used_step < step` 防并发重放 |
| `POST` | `/api/v1/auth/refresh` | Refresh Cookie / Token | 滑动轮换 Refresh Token 并签发新 15 分钟 Access Token；检测旧已轮换令牌复用时吊销整条会话族 |
| `POST` | `/api/v1/auth/logout` | 认证 | 吊销当前会话并清除 Refresh Cookie |
| `POST` | `/api/v1/auth/logout-all` | 认证 | 递增 `users.token_version` 并吊销当前用户全部会话 |
| `GET` | `/api/v1/auth/me` | 认证 | 获取当前用户信息（含 `role`, `twoFactorEnabled`, `recoveryCodesRemaining`） |
| `PATCH` | `/api/v1/auth/me` | 认证 | 修改昵称、邮箱、简介、头像附件绑定 |
| `POST` | `/api/v1/auth/password` | 认证 | 修改密码（需校验原密码；启用 2FA 时需附带 TOTP 码）；成功后强制吊销其他全部会话与 PAT |
| `GET` | `/api/v1/auth/sessions` | 认证 | 列出当前用户所有活跃设备会话（设备类型、OS、浏览器、IP、最后活跃时间、是否当前会话） |
| `DELETE` | `/api/v1/auth/sessions/{sessionId}` | 认证 | 远程踢出指定设备会话 |
| `GET` | `/api/v1/auth/tokens` | 认证 | 列出当前用户 PAT 元数据（名称、前缀提示、过期时间、最后使用时间；永不回显明文） |
| `POST` | `/api/v1/auth/tokens` | 认证 | 创建 PAT（仅在创建响应中明文返回一次 `mk_pat_...`，服务端仅存 SHA-256 哈希） |
| `DELETE` | `/api/v1/auth/tokens/{tokenId}` | 认证 | 撤销指定 PAT |
| `GET` | `/api/v1/auth/2fa/status` | 认证 | 查询 2FA 启用状态与剩余未使用恢复码数量 |
| `POST` | `/api/v1/auth/2fa/setup` | 认证 | 生成新 TOTP Secret 与 `otpauth://totp/MokkiNote:...` URI（以密文暂存未激活状态） |
| `POST` | `/api/v1/auth/2fa/enable` | 认证 | 校验首枚 6 位 TOTP 码，正式启用 2FA 并一次性返回 10 个 80-bit 恢复码明文 |
| `POST` | `/api/v1/auth/2fa/disable` | 认证 | 校验当前密码 + TOTP/恢复码后关闭 2FA 并吊销其他会话 |
| `POST` | `/api/v1/auth/2fa/recovery-codes/regenerate` | 认证 | 校验当前 TOTP 码后重新生成 10 个恢复码并作废旧恢复码 |
| `GET/POST/PATCH` | `/api/v1/admin/users` / `/{userId}` | 管理员 | 仅管理员可查看/创建受邀用户、激活迁移后的锁定态用户、禁用/归档账号（开放注册永久关闭） |

#### 关键 Schema 示例：`POST /api/v1/bootstrap/init`
```json
// Request
{
  "setupToken": "mkn_setup_9f2c...",
  "username": "admin",
  "displayName": "默栖主人",
  "password": "StrongPassword!2026",
  "instanceTimezone": "Asia/Shanghai"
}

// Response (201 Created)
{
  "data": {
    "user": { "id": "0195...", "username": "admin", "role": "ADMIN" },
    "accessToken": "eyJ...",
    "accessTokenExpiresAt": "2026-11-22T12:15:00.000Z",
    "recoveryKeyFingerprint": "sha256:8f3a...1c9b",
    "recoveryKeyAcknowledgementRequired": true
  }
}
```

#### 关键 Schema 示例：`POST /api/v1/auth/login`（触发 2FA）
```json
// Response (428 Precondition Required)
{
  "error": {
    "code": "TWO_FACTOR_REQUIRED",
    "message": "Two-factor authentication code required",
    "details": {
      "challengeToken": "mkn_2fa_ch_0195...",
      "expiresAt": "2026-11-22T12:05:00.000Z",
      "methods": ["totp", "recovery_code"]
    },
    "requestId": "req_0195..."
  }
}
```

---

### 2.2 笔记、评论、双链、标签、反应、分享、检索与日历热力图

| 方法 | 路径 | 认证 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/notes` | 认证 | 分页查询顶层笔记（**严格不包含评论**）。支持过滤：`status=active\|archived\|deleted`、`visibility`、`tag`（支持父级前缀递归匹配）、`pinned`、`has_attachments`、`has_incomplete_tasks`、`date_from`/`date_to`（按实例 IANA 时区）、`q`（全文搜索）、`order_by=pinned_updated\|updated_at\|created_at`、`order_dir=desc\|asc`、`cursor`、`limit` |
| `POST` | `/api/v1/notes` | 认证 | 创建笔记（支持 `Idempotency-Key`、初始 `attachmentIds`、`linkedNoteIds`、`location`、可选自定义 `createdAt` 补记）；服务端解析 Markdown 提取 `#tag`、标题、任务统计并写入 `sync_change_log` |
| `GET` | `/api/v1/notes/{noteId}` | 认证 | 获取单条笔记详情（含标签、样式标记、附件元数据、正向/反向双链 `links`/`backlinks`、关联思维导图摘要、反应汇总、评论数、当前 `revision`） |
| `PATCH` | `/api/v1/notes/{noteId}` | 认证 | 更新笔记（**必带 `expectedRevision` 或 `If-Match`**）；支持更新 `contentMd`、`visibility`、`isPinned`、`status`（归档/激活）、`location`、`attachmentIds`、`linkedNoteIds`、`createdAt`；版本冲突返回 `409 CONFLICT` + `serverSnapshot` |
| `DELETE` | `/api/v1/notes/{noteId}` | 认证 | 软删除笔记（写入 `deleted_at` 与 `sync_change_log` 墓碑，`?permanent=true` 执行物理彻底清理） |
| `POST` | `/api/v1/notes/{noteId}/restore` | 认证 | 从回收站恢复软删除笔记 |
| `GET` | `/api/v1/notes/{noteId}/comments` | 认证 | 分页获取该笔记的评论列表（独立 `note_comments` 实体，支持层级 `parentCommentId`） |
| `POST` | `/api/v1/notes/{noteId}/comments` | 认证 | 发表评论（支持关联评论附件） |
| `PATCH/DELETE` | `/api/v1/notes/{noteId}/comments/{commentId}` | 认证 | 编辑（带 `expectedRevision`）或删除评论 |
| `GET` | `/api/v1/notes/{noteId}/links` | 认证 | 获取正向引用与反向引用列表（已删/归档目标标记 `targetStatus` 以便优雅降级） |
| `PUT` | `/api/v1/notes/{noteId}/links` | 认证 | 替换指定笔记的正向双链引用集合 |
| `POST` | `/api/v1/notes/{noteId}/reactions` | 认证 | 添加/幂等切换 Emoji 反应（`{ "emoji": "👍" }`） |
| `DELETE` | `/api/v1/notes/{noteId}/reactions/{reactionId}` | 认证 | 删除本人反应 |
| `GET/POST` | `/api/v1/notes/{noteId}/shares` | 认证 | 列出或创建分享链接（22 位高熵 `shareToken`、可选 `expiresAt`、`enabled`） |
| `PATCH/DELETE` | `/api/v1/notes/{noteId}/shares/{shareId}` | 认证 | 启停（含激活旧迁移的默认禁用分享）、修改过期时间或撤销分享 |
| `GET` | `/api/v1/public/shares/{shareToken}` | 公开 | 免登录读取有效分享笔记（仅返回目标主笔记及其直接绑定附件；严禁泄露评论附件、作者隐私或归档/过期笔记，失效统一 `404`） |
| `GET` | `/api/v1/tags` | 认证 | 获取层级标签树（含笔记计数、是否匹配样式/防窥模糊 `blurContent`） |
| `POST` | `/api/v1/tags/rename` | 认证 | 重命名标签（同步更新 `tags` 与关联笔记正文中的 `#tag` 文本并推进 `revision` / `sync_change_log`） |
| `DELETE` | `/api/v1/tags/{tagId}` | 认证 | 删除标签定义或从笔记剥离标签 |
| `GET/PUT/DELETE` | `/api/v1/tag-styles` / `/{styleId}` | 认证（管理员/个人） | 管理标签正则/精确匹配样式：`pattern`, `backgroundColor`, `blurContent`（完全兼容 `mymemos` `system_setting.TAGS`） |
| `GET/POST/PATCH/DELETE` | `/api/v1/saved-filters` / `/{filterId}` | 认证 | 个人快捷筛选视图 CRUD（兼容导入的 `mymemos` `SHORTCUTS`） |
| `GET` | `/api/v1/stats/calendar` | 认证 | 按实例 IANA 时区返回月/年每日笔记数量热力图（`?year=2026&month=11` 或 `?from=...&to=...`） |
| `GET` | `/api/v1/search` | 认证 | 跨笔记（正文/标题/标签）与思维导图（标题/节点文本）统一全文检索（支持高亮片段与 Unicode 大小写折叠） |

#### Note 对象核心 Schema
```json
{
  "id": "0195c1e8-4f2a-7b10-9c3d-8a1f2e3d4c5b",
  "legacyUid": "abc123xyz",
  "ownerId": "0195...",
  "title": "项目笔记标题",
  "contentMd": "# 项目笔记标题\n正文内容 #工作/项目",
  "status": "active",
  "visibility": "private",
  "isPinned": false,
  "tags": ["工作/项目"],
  "blurContent": false,
  "properties": {
    "hasLink": true,
    "hasTaskList": true,
    "hasCode": false,
    "hasIncompleteTasks": true
  },
  "location": {
    "placeholder": "杭州",
    "latitude": 30.2741,
    "longitude": 120.1551
  },
  "attachmentIds": ["0195..."],
  "linkedMindmapIds": ["0195..."],
  "commentCount": 2,
  "revision": 5,
  "createdAt": "2026-11-22T10:00:00.000Z",
  "updatedAt": "2026-11-22T11:30:00.000Z",
  "deletedAt": null
}
```

---

### 2.3 传统层级式思维导图（独立文档类型）

| 方法 | 路径 | 认证 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/mindmaps` | 认证 | 分页查询思维导图列表（含标题、节点总数、关联笔记数、`revision`、`updatedAt`，支持 `status=active\|archived\|deleted` 与关键词过滤） |
| `POST` | `/api/v1/mindmaps` | 认证 | 创建传统层级思维导图（支持 `Idempotency-Key`）；服务端校验权威树 JSON Schema v1（单一根节点、所有 `nodeId` 唯一、无环路、深度 `<= 32`、节点数 `<= 2000`、文档 `<= 2 MiB`） |
| `GET` | `/api/v1/mindmaps/{mindmapId}` | 认证 | 获取完整导图文档（含权威 `tree` JSON、关联笔记摘要、`revision`） |
| `PATCH` | `/api/v1/mindmaps/{mindmapId}` | 认证 | 更新导图标题、布局、`tree`、归档状态（**必带 `expectedRevision` / `If-Match`**）；冲突返回 `409 CONFLICT` + `serverSnapshot`；更新时同步刷新 `mindmap_note_links` 索引表并写入 `sync_change_log` |
| `DELETE` | `/api/v1/mindmaps/{mindmapId}` | 认证 | 软删除导图（`?permanent=true` 物理删除） |
| `POST` | `/api/v1/mindmaps/{mindmapId}/restore` | 认证 | 恢复已软删除导图 |
| `GET` | `/api/v1/mindmaps/{mindmapId}/links` | 认证 | 查询导图各节点关联的所有笔记摘要（已删笔记标注 `status: "deleted"` 实现优雅降级） |
| `POST` | `/api/v1/mindmaps/{mindmapId}/export` | 认证 | **预留导出接口**：接收 `{ "format": "json" \| "markdown" \| "svg" \| "png" }`。首期保证 `json` 与 `markdown`（缩进层级大纲）由服务端直接返回，`svg`/`png` 契约冻结并支持前端画布导出或服务端扩展实现 |

#### 权威 Mindmap Tree JSON Schema v1（与 `@frontend` / `@architect` 统一契约）
- **`layout` 冻结枚举**（与 `DATABASE_SPEC.md` `mindmaps.layout_mode` 及前端 `MindmapLayoutType` 100% 一致）：`"mindmap_balanced"`（默认，左右均衡导图）| `"logic_right"`（向右逻辑图）| `"logic_left"`（向左逻辑图）| `"org_down"`（向下组织架构图）。
- **`node.style` 允许字段白名单**：`fill`（背景色）、`stroke`（边框色）、`textColor`（文字色）、`shape`（`"rounded" | "pill" | "underline" | "rect"`）、`icon`（可选纯文本图标标识）；未知样式键拒绝或丢弃。

```json
{
  "id": "0195c200-...",
  "title": "MokkiNote 产品规划",
  "schemaVersion": 1,
  "layout": "mindmap_balanced",
  "revision": 3,
  "tree": {
    "nodeId": "0195c200-root",
    "text": "MokkiNote（默栖）",
    "note": "中心主题备注（纯文本）",
    "collapsed": false,
    "style": {
      "fill": "#5F745B",
      "textColor": "#FFFFFF",
      "shape": "rounded"
    },
    "linkedNoteIds": ["0195c1e8-..."],
    "children": [
      {
        "nodeId": "0195c200-c1",
        "text": "核心能力",
        "note": "",
        "collapsed": false,
        "style": {},
        "linkedNoteIds": [],
        "children": []
      }
    ]
  },
  "createdAt": "2026-11-22T10:00:00.000Z",
  "updatedAt": "2026-11-22T11:45:00.000Z"
}
```
> 服务端强制校验：所有 `nodeId` 全局不重复、禁止自环与父子环路、节点纯文本长度上限（`text <= 1000` 字符，`note <= 10000` 字符）、树深 `<= 32`、总节点数 `<= 2000`、单文档序列化体积 `<= 2 MiB`（与前端 `MindmapDocumentV1` 完全对齐，满足 `SEC-06` 防 DoS）。

---

### 2.4 附件管理、分片上传、HTTP 206 Range 流式读取与可选静态加密

| 方法 | 路径 | 认证 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/attachments` | 认证 | 分页查询媒体库附件（支持 `category=image\|audio\|video\|document\|other`、`unlinked=true`、`q`、返回 `encryptionState` 与 `blobStatus=ready\|missing_blob\|external`） |
| `POST` | `/api/v1/attachments` | 认证 | 小文件（`<= 20 MiB`）直传（`multipart/form-data`）；支持 JPEG/WebP/HEIC 自动剥离 EXIF（Android Motion Photo 容器除外）；根据当前全局加密策略直接明文或分块 AEAD 落盘 |
| `POST` | `/api/v1/attachments/uploads` | 认证 | 大文件分片上传初始化（传入 `filename`, `mimeType`, `totalSize`, `sha256`），返回 `uploadId` 与 `chunkSize`（默认 `4 MiB`，4,194,304 字节） |
| `PUT` | `/api/v1/attachments/uploads/{uploadId}/parts/{partNumber}` | 认证 | 上传单个分片（带 `X-Chunk-SHA256` 逐片完整性校验） |
| `POST` | `/api/v1/attachments/uploads/{uploadId}/complete` | 认证 | 合并校验整体 SHA-256，生成最终附件记录并原子入库 |
| `DELETE` | `/api/v1/attachments/uploads/{uploadId}` | 认证 | 中止上传并清理临时分片 |
| `GET/PATCH/DELETE` | `/api/v1/attachments/{attachmentId}` | 认证 | 查询元数据、重命名展示文件名、删除附件（同步物理清理磁盘文件与衍生缓存） |
| `DELETE` | `/api/v1/attachments/unused` | 认证 | 批量清理未绑定任何笔记/评论的孤立附件（需显式传入目标 `attachmentIds` 列表防误删） |
| `POST` | `/api/v1/attachments/{attachmentId}/media-ticket` | 认证（Bearer，校验本人权限） | 签发 **15 分钟有效**、严格绑定 `(jti, userId, sessionId, attachmentId, scope="media_read")` 的单附件只读流式媒体票据（`mediaTicket` + `expiresAt`），供浏览器原生 `<video>` / `<audio>` / `<img>` 直接携带 `?media_ticket=...` 发起 HTTP `206 Range` 长播放而不必将大文件加载进 JS 内存 Blob（防 OOM；跨 15 分钟播放遇 `401` 时前端凭活跃会话自动静默续签）。安全边界：① 仅限 `GET /api/v1/attachments/{attachmentId}/content`；② 跨附件/跨用户访问一律 `403 FORBIDDEN`；③ 原会话登出/改密/吊销时**即便在 TTL 内亦立即失效**；④ 服务端访问日志强制脱敏 `media_ticket=[REDACTED]`，响应强制 `Referrer-Policy: no-referrer` 与 `Cache-Control: private, no-store` |
| `GET` | `/api/v1/attachments/{attachmentId}/content` | 认证 / 有效 `media_ticket` / 有效 `share_token` | **流式二进制读取**（Markdown 内部统一使用相对规范路径 `/api/v1/attachments/{attachmentId}/content`，渲染层按登录态自动附带短期 `media_ticket` 或公开页 `share_token`）：<br>1) 完整支持 HTTP `Range: bytes=start-end` 返回 `206 Partial Content`（明文使用 `http.ServeContent`，加密态按 64 KiB 分块 AEAD 随机定位解密输出）；<br>2) 支持 `?thumbnail=true`（仅在**明文态**允许磁盘缓存缩略图；加密态按需内存生成，**绝不落盘明文缩略图**）；<br>3) 对 SVG / HTML / JS / XML 等危险 MIME 强制 `Content-Security-Policy: default-src 'none'; sandbox`、`X-Content-Type-Options: nosniff` 及 `Content-Disposition: attachment`；<br>4) `?share_token=` 严格校验仅允许访问对应未归档、未过期分享主笔记的直接绑定附件，禁止访问评论附件 |
| `GET` | `/api/v1/admin/storage/encryption` | 管理员 | 查询当前附件静态加密全局策略（`plain` / `encrypting` / `encrypted` / `decrypting`）、各态附件计数统计与最近迁移任务状态 |
| `POST` | `/api/v1/admin/storage/encryption/toggle` | 管理员 | 切换附件静态加密开关（`{ "enabled": true\|false, "confirmPassword": "..." }`）；触发后台单文件原子加解密迁移任务并返回 `jobId`（全局互斥，运行中返回 `409`） |
| `GET` | `/api/v1/admin/storage/encryption/jobs/{jobId}` | 管理员 | 查询加密/解密迁移任务进度（`total`, `processed`, `failed`, `status`, `failedAttachmentIds`） |
| `GET` | `/api/v1/admin/storage/encryption/jobs/{jobId}/events` | 管理员 | SSE 推送加密迁移实时进度 |
| `POST` | `/api/v1/admin/storage/encryption/jobs/{jobId}/retry` | 管理员 | 故障中断后断点续跑剩余未完成附件 |

---

### 2.5 多设备服务端优先增量同步与实时推送

| 方法 | 路径 | 认证 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/sync/changes` | 认证 | 增量变更拉取：`?since_seq=1042&limit=200`。按单调递增的 `sync_change_log.seq` 升序返回当前用户可见的变更事件（`note` / `note_comment` / `mindmap` / `attachment` / `tag` / `tag_style` / `saved_filter` / `user_preference` 的 `upsert` / `delete` 操作、目标 `entityId`、`revision` 与可选内联摘要），以及 `latestSeq`、`hasMore` |
| `GET` | `/api/v1/sync/events` | 认证 | 长期 SSE 通道（仅推送当前 `user_id` 作用域事件，严格隔离租户满足 `SEC-11`）。支持 `Last-Event-ID` 断线重连与 25 秒心跳注释 `: ping`。事件负载仅发送轻量 `{ "seq": 1043, "entityType": "note", "entityId": "0195...", "op": "upsert", "revision": 6, "actorDeviceId": "dev_..." }`，客户端收到后触发增量拉取对齐 |

#### 多设备冲突处理标准流程（对应 `SEC-11` 与 `FM-SYNC`）
1. 客户端编辑文档并提交 `PATCH /api/v1/notes/{id}`（或 `/mindmaps/{id}`），携带 `If-Match: "5"`（或请求体 `expectedRevision: 5`）。
2. 服务端执行原子条件更新 `WHERE id = ? AND owner_id = ? AND revision = ?`；若影响行数为 0 且记录存在，返回 `409 REVISION_CONFLICT` 并附带 `details.serverRevision`、`details.serverUpdatedAt` 与 `details.serverSnapshot`。
3. 客户端向用户展示双栏 Diff 冲突解决弹窗，提供三种确定性操作：
   - **采纳服务端**：直接用 `serverSnapshot` 覆盖本地草稿；
   - **覆盖服务端（保留本地）**：用户确认后，客户端以 `expectedRevision = serverRevision` 重新提交本地内容；
   - **另存为冲突副本**：客户端调用 `POST /api/v1/notes`（或 `/mindmaps`）以新 `Idempotency-Key` 创建副本（标题/标记注明冲突来源），同时将原文档刷新为服务端最新版本。

---

### 2.6 Web 端 `mymemos` 5 步数据迁移向导 API

> 所有迁移端点仅限管理员（`role == ADMIN`）访问；任何操作均严禁写入或原地打开用户原始数据库路径。

| 步骤 | 方法 | 路径 | 说明 |
| :--- | :--- | :--- | :--- |
| Step 1 | `GET` | `/api/v1/admin/migrations/jobs` | 分页查询历史与当前活跃迁移作业列表（支持 `?active_only=true`，确保管理员清缓存或换浏览器后自动恢复进行中作业的进度视图） |
| Step 1 | `POST` | `/api/v1/admin/migrations/jobs` | 创建迁移作业（选择接入方式：`upload` 或 `server_path`），返回 `jobId` |
| Step 1a | `POST/PUT/POST` | `/api/v1/admin/migrations/jobs/{jobId}/uploads`（`init` / `parts/{n}` / `complete`） | 分片上传源 `.db`、可选 `-wal`、可选 `-shm`、可选 `assets.zip`（带分片及整文件 SHA-256 校验，落盘至受控隔离目录 `<data>/tmp/import_<jobId>/incoming/`） |
| Step 1b | `POST` | `/api/v1/admin/migrations/jobs/{jobId}/source-path` | 服务器受限本地路径模式：传入本地 `.db` 路径与可选 `assetsDir`；服务端校验路径合法性（拒绝 UNC、符号链接越界）并**先将 `.db` + `-wal` + `-shm` 三件套完整复制至隔离快照目录**，记录源文件 SHA-256（满足 `S16` / `DEC-007`） |
| Step 2 | `POST` | `/api/v1/admin/migrations/jobs/{jobId}/preflight` | 执行只读 Dry-Run 预检：校验 SQLite 头 WAL 标志（字节 18–19 == 2 且缺 `-wal` 时返回 `walMissingWarning: true`）、`PRAGMA integrity_check`、`PRAGMA table_xinfo()` 动态列自省、统计各表行数、检测重复导入幂等命中数、检测孤儿/缺失附件/未知表列、列出旧用户列表与旧 `memo_share` 计数 |
| Step 3 | `POST` | `/api/v1/admin/migrations/jobs/{jobId}/execute` | 管理员确认预检结果并提交映射配置后异步执行迁移。请求体包含：`acknowledgeWalWarning`（如触发警告必为 `true`）、`duplicatePolicy: "skip_existing"`、`userMappings: [{ legacyUserId, targetMode: "merge_to_admin" \| "create_locked_user", targetUserId? }]`、`sharePolicy: "disable_all" \| "preserve_active"` |
| Step 4 | `GET` | `/api/v1/admin/migrations/jobs/{jobId}` | 查询作业状态机（`created` / `uploading` / `snapshotted` / `preflight_ok` / `preflight_failed` / `running` / `completed` / `failed` / `rolled_back` / `cancelled`）与阶段进度（支持页面刷新/断网重连恢复） |
| Step 4 | `GET` | `/api/v1/admin/migrations/jobs/{jobId}/events` | SSE 实时推送迁移阶段进度、当前处理实体与百分比 |
| Step 4 | `POST` | `/api/v1/admin/migrations/jobs/{jobId}/cancel` | 请求取消正在执行的作业，触发数据库事务回滚与 staging 附件清理 |
| Step 5 | `GET` | `/api/v1/admin/migrations/jobs/{jobId}/report` | 获取完整脱敏对账报告（`?format=json` 默认，或 `?format=markdown` 触发 `.md` 下载）；详见 `MIGRATION_SPEC.md` 第 6 节 JSON Schema |
| Step 5 | `DELETE` | `/api/v1/admin/migrations/jobs/{jobId}/staging` | 手动立即清除该作业临时快照目录（作业完成后默认也会自动清理临时文件，仅保留脱敏报告记录） |

---

### 2.7 用户偏好与管理员实例设置

| 方法 | 路径 | 认证 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/instance/info` | 公开 | 返回最小公开实例信息：`siteTitle`, `siteDescription`, `timezone`（IANA）, `version`, `initialized`（不含用户/敏感配置） |
| `GET/PATCH` | `/api/v1/me/preferences` | 认证 | 读写个人偏好（带 `revision` 同步）：`appearance` (`system\|light\|dark`)、`material` (`glass\|solid`)、`palette` (`mokki\|ocean\|forest\|sakura\|sunset\|lavender\|midnight`)、`locale` (`zh-Hans\|en`)、`defaultVisibility` (`private\|protected\|public`)、`weekStartDay` (`0..6`)、`editorMode` (`split\|source\|preview`) |
| `GET/PATCH` | `/api/v1/admin/settings` | 管理员 | 读写实例设置：`siteTitle`, `siteDescription`, `instanceTimezone`（严格校验 `time.LoadLocation` 且拒绝 `"Local"`）, `maxUploadSizeMb`, `defaultContentLengthLimit`, `defaultReactions`。**明确不包含 `additionalScript` 字段（已按 DEC-009 Q2 移除）** |
| `GET` | `/healthz` | 公开 | 存活与只读健康探针（返回 `200 OK`，不暴露内部路径与密钥信息） |
