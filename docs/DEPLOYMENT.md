# MokkiNote（默栖）自托管生产部署手册（v1.0）

> 适用版本：**MokkiNote `1.0.0`**（Go 1.27 CGO + SQLCipher 4.4.2 + SQLite FTS5 + React/Vite SPA）
> 安全基线：`SECURITY.md`（S1–S17）、`DATABASE_SPEC.md`、`API_SPEC.md`

---

## 1. 架构与安全部署前置红线

MokkiNote 是单二进制 + 单机嵌入式加密数据库（**SQLite + SQLCipher 4**）的高安全自托管笔记与思维导图系统，不依赖任何外部数据库或缓存中间件（零 PostgreSQL / MySQL / Redis）。

生产部署必须严格遵守以下安全红线：

1. **S1 密钥与数据物理分离**：主密钥文件 `master.key`（`KEK_master`）和密钥清单 `key-manifest.json` **严禁**放置在 `MOKKINOTE_DATA_DIR`（数据库及附件数据目录）或其子目录内。服务端启动时会执行强校验，检测到同目录放置会直接 Fail-Closed 拒绝启动（`ErrMasterKeyCoLocated`）。
2. **文件权限要求**：Linux / macOS 上 `master.key` 必须为 `0600` 或 `0400`（严禁 group/other 可读），否则服务端拒绝启动。
3. **默认仅绑定回环地址**：服务默认监听 `127.0.0.1:8080`，生产公网访问务必通过 **HTTPS 反向代理（Caddy / Nginx）** 终止 TLS。
4. **M4 安全传输门禁**：首次管理员初始化返回一次性明文 `RecoveryKey` 时，服务端仅允许 **HTTPS** 或 **本地回环（`127.0.0.1` / `::1`）** 访问；非 HTTPS 的远端访问会被明确拒绝（`400 INVALID_ARGUMENT`）。
5. **附件默认明文态（DEC-008）**：数据库默认强制全库 SQLCipher 4 加密；附件默认以明文存储（`encryption_state='plain'`）以兼顾性能与直连兼容，管理员可随时在系统设置中开启/关闭“附件静态加密”。

---

## 2. 环境变量配置参考

参考仓库根目录的 [`.env.example`](../.env.example)（切勿将真实 `.env` 或 `.key` 文件提交至任何版本库）：

| 环境变量 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `MOKKINOTE_ADDR` | `127.0.0.1:8080` | HTTP 监听地址；容器内设为 `0.0.0.0:8080` 且宿主机仅映射 `127.0.0.1:8080:8080`。 |
| `MOKKINOTE_DATA_DIR` | `./data` | 数据根目录，存放 SQLCipher 数据库、附件（`<DATA_DIR>/attachments/blobs/`）及迁移临时目录（`<DATA_DIR>/tmp/`）。 |
| `MOKKINOTE_DB_PATH` | `<DATA_DIR>/mokkinote.db` | SQLCipher 加密数据库文件路径。 |
| `MOKKINOTE_MANIFEST_PATH` | `<DATA_DIR>/../keys/key-manifest.json` | KEK/DEK 双路径密钥清单路径（必须位于 `MOKKINOTE_DATA_DIR` 之外）。 |
| `MOKKINOTE_MASTER_KEY_FILE` | *(强烈推荐)* | 32 字节（64 位十六进制或 Base64）主密钥文件路径，需位于 `MOKKINOTE_DATA_DIR` 之外。 |
| `MOKKINOTE_MASTER_KEY` | *(备选)* | 直接通过环境变量注入主密钥（生产环境优先使用只读文件或 Docker Secret）。 |
| `MOKKINOTE_STATIC_DIR` | `./web/dist`（存在时自动启用） | 前端 SPA 静态构建产物目录；未设置且目录不存在时仅提供 `/api/v1` 与 `/healthz`。 |
| `MOKKINOTE_TIMEZONE` | `Asia/Shanghai` | 显式 IANA 时区名称（禁止 `Local`），用于日历热力图按自然日聚合。 |
| `MOKKINOTE_HTTPS` | `false` | 处于 HTTPS 反代之后时设为 `true`，确保 `mokki_refresh` Cookie 启用 `Secure` 属性。 |
| `MOKKINOTE_TRUSTED_PROXIES` | *(空)* | 逗号分隔的可信反代 IP/CIDR（如 `127.0.0.1,172.16.0.0/12`）。**留空时服务端完全忽略 `X-Forwarded-For` / `X-Real-IP` / `X-Forwarded-Proto`**，防止攻击者伪造 IP 绕过限流（M2）。 |
| `MOKKINOTE_INSTANCE_ORIGIN` | `http://127.0.0.1:8080` | 实例对外规范 Origin（如 `https://notes.example.com`）。 |
| `MOKKINOTE_SETUP_TOKEN` | *(空，推荐留空)* | 可选预设首次安装一次性令牌；留空时首次启动自动生成 30 分钟有效高熵令牌并打印到 `stderr`。 |

---

## 3. Linux / Docker Compose 生产部署

### 3.1 准备物理分离的目录与主密钥

```bash
mkdir -p ./data/db ./data/attachments ./data/tmp ./keys ./secrets
cp .env.example .env

# 生成 256-bit 随机主密钥（64 hex 字符）
openssl rand -hex 32 > ./secrets/master.key
chmod 0400 ./secrets/master.key

# 对齐 Dockerfile 中的非 root 用户 mokki (UID/GID 10001)
sudo chown -R 10001:10001 ./data ./keys
sudo chown 10001:10001 ./secrets/master.key
```

> **挂载说明**：容器配置统一设为 `MOKKINOTE_DATA_DIR=/var/lib/mokkinote` 与 `MOKKINOTE_DB_PATH=/var/lib/mokkinote/db/mokkinote.db`，分别挂载 `./data/db:/var/lib/mokkinote/db:rw`（数据库）、`./data/attachments:/var/lib/mokkinote/attachments:rw`（附件 `<MOKKINOTE_DATA_DIR>/attachments/blobs/`）与 `./data/tmp:/var/lib/mokkinote/tmp:rw`（只读根文件系统下的迁移暂存目录）；密钥目录 `./keys` 与只读主密钥 `./secrets/master.key` 挂载至 `/etc/mokkinote/keys` 与 `/run/secrets/master.key`，与数据卷完全物理分离（满足 S1）。

### 3.2 构建与启动容器

```bash
# 查看 docker-compose.yml 与 .env 配置后启动
docker compose build
docker compose up -d

# 观察首次启动日志以获取一次性 Setup Token（同时核对 cipherVersion 为 4.x）
docker compose logs -f mokkinote

# 健康检查
curl -fsS http://127.0.0.1:8080/healthz
```

容器镜像（见 [`Dockerfile`](../Dockerfile)）采用 3 阶段构建：
1. `node:22-bookworm-slim` 构建 `web/dist`；
2. `golang:1.27-bookworm` 启用 `CGO_ENABLED=1` 与 `-tags "sqlite_fts5"` 编译 SQLCipher 4 后端；
3. `debian:bookworm-slim` 非 root（`mokki:10001`）、`read_only: true`、`cap_drop: [ALL]` 运行时镜像。

---

## 4. Windows 原生构建与部署（MinGW-w64 CGO）

### 4.1 环境前置

- **Go 1.27+**（Windows amd64）
- **MinGW-w64 GCC**（实测通过 WinLibs UCRT `gcc 16.2.0`）
- **Node.js 22+**（用于构建 `web/dist`）

### 4.2 构建前后端产物

```powershell
# 1. 构建前端 SPA
Set-Location "mokkinote\web"
npm ci --no-audit --no-fund
npm run build

# 2. 构建 SQLCipher 4 + FTS5 后端二进制（必须启用 CGO_ENABLED=1 与 sqlite_fts5 标签）
Set-Location ".."
$env:PATH = "<WinLibs_MinGW64>\bin;$env:PATH"
$env:CGO_ENABLED = "1"
go build -tags "sqlite_fts5" -o mokkinote.exe ./cmd/mokkinote

# 3. 验证版本
.\mokkinote.exe version
# 预期输出：mokkinote 1.0.0
```

### 4.3 生成主密钥并启动服务

```powershell
# 物理分离目录
New-Item -ItemType Directory -Force -Path "C:\MokkiNote\data", "C:\MokkiNote\keys", "C:\MokkiNote\secrets" | Out-Null

# 生成 32 字节随机十六进制主密钥（PowerShell .NET CSPRNG）
$bytes = New-Object byte[] 32
[System.Security.Cryptography.RandomNumberGenerator]::Fill($bytes)
[System.Convert]::ToHexString($bytes).ToLower() | Set-Content -NoNewline "C:\MokkiNote\secrets\master.key"

# 配置环境变量并启动（建议在生产机配置 NTFS ACL 仅允许运行账户读取 secrets\master.key）
$env:MOKKINOTE_ADDR            = "127.0.0.1:8080"
$env:MOKKINOTE_DATA_DIR        = "C:\MokkiNote\data"
$env:MOKKINOTE_DB_PATH         = "C:\MokkiNote\data\mokkinote.db"
$env:MOKKINOTE_MANIFEST_PATH   = "C:\MokkiNote\keys\key-manifest.json"
$env:MOKKINOTE_MASTER_KEY_FILE = "C:\MokkiNote\secrets\master.key"
$env:MOKKINOTE_STATIC_DIR      = "C:\MokkiNote\web\dist"
$env:MOKKINOTE_TIMEZONE        = "Asia/Shanghai"

.\mokkinote.exe serve
```

---

## 5. HTTPS 反向代理与 `TRUSTED_PROXIES` 配置

为保证多设备同步 SSE（`/api/v1/sync/events`、任务进度 SSE）实时推送与音视频 HTTP `206 Range` 拖拽播放正常，反代**必须关闭代理缓冲**并透传标准转发头。

### 5.1 Caddy 示例（推荐，自动申请 TLS 证书）

```caddyfile
notes.example.com {
    encode zstd gzip
    reverse_proxy 127.0.0.1:8080 {
        flush_interval -1
    }
}
```

### 5.2 Nginx 示例

```nginx
server {
    listen 443 ssl http2;
    server_name notes.example.com;

    # 与 MokkiNote 单文件分片/上传限额匹配
    client_max_body_size 64m;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # SSE 实时流与 206 Range 关键配置
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_read_timeout 3600s;
    }
}
```

### 5.3 配套安全环境变量

启用上述反代后，务必同步配置：

```env
MOKKINOTE_HTTPS=true
MOKKINOTE_TRUSTED_PROXIES=127.0.0.1,::1
MOKKINOTE_INSTANCE_ORIGIN=https://notes.example.com
```

> 若反代运行在独立 Docker 容器中，请将 `MOKKINOTE_TRUSTED_PROXIES` 精确设置为反代容器所在网段（如 `172.18.0.0/16`），切勿设为 `0.0.0.0/0`。

---

## 6. 首次启动初始化与 `RecoveryKey` 离线保管

1. 首次启动空实例时，服务端会自动：
   - 依据 `master.key` 创建 `key-manifest.json`（含随机 `DEK_db`、`KEK_attach` 与 256-bit `RecoveryKey` 双路径封装）；
   - 创建 SQLCipher 4 加密数据库并自动执行内置迁移（`0001_init.sql`）；
   - 在 `stderr` 打印一次性 30 分钟有效的 **`Setup Token`**（格式 `mkn_setup_...`）。
2. 通过 `https://notes.example.com`（或本机 `http://127.0.0.1:8080`）打开 Web 引导页，输入：
   - 控制台打印的 `Setup Token`；
   - 管理员用户名、高强度密码（>= 10 字符，推荐 >= 16 字符密码短语）与实例 IANA 时区。
3. 初始化成功后（`POST /api/v1/bootstrap/init`）：
   - 页面**仅展示一次** 256-bit 离线 **`RecoveryKey`**（`MKN1-...` 格式）及指纹；
   - 请立即抄录或打印并存放在**与服务器物理隔离的安全离线位置**（例如密码管理器 + 纸质副本）；
   - 在页面完成恢复密钥核验确认（`POST /api/v1/bootstrap/acknowledge-recovery`），服务端随后永久锁闭引导入口（重复访问返回 `410 BOOTSTRAP_LOCKED`）。
4. 强烈建议管理员登录后第一时间前往「设置 → 安全与 2FA」启用 **TOTP 两步验证**并离线妥善保管 10 枚一次性恢复码。

---

## 7. 版本升级与数据库迁移

### 7.1 MokkiNote 自身版本升级

1. 升级前先按 [`BACKUP_RESTORE.md`](./BACKUP_RESTORE.md) 执行加密数据库备份与附件备份。
2. 停止旧版本服务（确保 `SIGTERM` 优雅关闭并完成 WAL checkpoint）。
3. 替换新版本二进制（或 `docker compose pull && docker compose up -d`）。
4. 新版本启动时会自动按序在 `BEGIN IMMEDIATE` 事务中执行内嵌增量 SQL 迁移并校验历史迁移 SHA-256（且严禁低版本二进制降级打开高版本 schema）。

### 7.2 从旧版 `mymemos` / `chouchou` 迁移导入

1. 使用管理员账号通过浏览器登录 MokkiNote，进入「设置 → 数据迁移向导」（需交互式 JWT 会话，PAT 禁止调用）。
2. **强烈推荐**：先停止旧版 `mymemos` 或复制完整的三件套（`memos_prod.db` + `memos_prod.db-wal` + `memos_prod.db-shm`）及 `assets/` 目录后再导入。
3. 遵循 5 步向导：上传三件套或指定只读本地路径 → 执行只读预检（核对版本、数量、未知扩展及 WAL 告警）→ 配置旧用户归属与分享策略 → 执行事务迁移并观察 SSE 进度 → 下载脱敏对账报告（JSON/Markdown）并清理暂存目录。
4. 迁移全过程对源库绝对只读（自动复制隔离快照并前后校验 SHA-256），且旧密码哈希、会话令牌、PAT、TOTP 种子及第三方明文密钥会被安全丢弃。

---

## 8. 日志与隐私脱敏说明

- 服务端日志为结构化 JSON 输出至 `stderr`。
- HTTP 访问日志自动通过 `RedactQuerySecrets` 对敏感查询参数执行遮蔽：`media_ticket=[REDACTED]`、`share_token=[REDACTED]`、`token=[REDACTED]`、`setup_token=[REDACTED]`；严禁记录 `Authorization`、`Cookie` 请求头或任何密钥、密码与笔记正文。
- 所有 `/api/v1/*` API 响应强制下发 `Cache-Control: private, no-store`、`Pragma: no-cache`、`Referrer-Policy: no-referrer`、`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`。

---

## 9. 常见故障排查

| 现象 / 错误码 | 根因 | 处置方案 |
| :--- | :--- | :--- |
| 启动报 `master key file must not be located inside the database data directory (S1)` | `master.key` 误放于 `MOKKINOTE_DATA_DIR` 内 | 将 `master.key` 移至独立只读目录（如 `./secrets/master.key`）并更新 `MOKKINOTE_MASTER_KEY_FILE`。 |
| 启动报 `failed to unlock SQLCipher database` / `failed to authenticate/unwrap key material` | `master.key` 与 `key-manifest.json` 不匹配或文件损坏（S3 Fail-Closed，原库未被改动） | 核对挂载的 `master.key` 是否正确；若 `master.key` 确已丢失，按 `BACKUP_RESTORE.md` 使用离线 `RecoveryKey` 执行 `mokkinote keys recover`。 |
| 启动报 `database ... exists without key manifest ...` | 已有加密库但缺少 `key-manifest.json` | 切勿新建空清单；从密钥备份还原与该库配套的 `key-manifest.json`。 |
| `POST /bootstrap/init` 返回 `400` 提示 M4 | 非 HTTPS 且非本机回环地址尝试初始化 | 经由 HTTPS 反代访问，或先在本机 `127.0.0.1:8080` 完成初始化。 |
| 迁移预检报 `WAL_SIDECAR_MISSING_WARNING` | 源库为 WAL 模式但未提供 `-wal` 侧车文件 | 补全源目录同版本的 `.db-wal`/`.db-shm` 后重试预检；仅在确认源库已执行过 checkpoint 时方可勾选确认继续。 |
| 附件加密切换任务进入 `paused` 状态 | 磁盘空间不足、IO 抖动或个别文件权限异常 | 检查磁盘余量与文件权限；过渡期原文件完全可读无损坏，修复后在管理页点击「重试继续」（`POST /api/v1/admin/storage/encryption/jobs/{jobId}/retry`）幂等续跑即可。 |
| 返回 `409 OPERATION_IN_PROGRESS` | 附件静态加密任务与旧库迁移任务存在全局互斥 | 等待当前运行中的后台任务完成或取消后再发起另一任务。 |
| 多设备编辑弹出 `409 REVISION_CONFLICT` | 同一笔记/导图在另一设备已被更新，当前 `expectedRevision` 落后 | 在冲突对比弹窗中选择「采纳服务端」「覆盖为本地」或「另存冲突副本」，不会静默丢内容。 |
| 管理员手机丢失且恢复码耗尽无法登录 | TOTP 2FA 锁死 | 在服务器本机停服后执行离线 CLI `mokkinote admin reset-2fa`（详见 `BACKUP_RESTORE.md` 第 5 节）。 |
