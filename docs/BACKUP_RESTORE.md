# MokkiNote（默栖）备份、密钥轮换与灾难恢复手册（v1.0）

> 适用版本：**MokkiNote `1.0.0`**
> 安全基线：`SECURITY.md`（S1–S17、B1）、`DATABASE_SPEC.md`

---

## 1. 密钥体系与物理隔离保管规范

MokkiNote 采用 **KEK / DEK 双层信封 + 双路径恢复** 架构：

| 资产 | 位置 | 作用 | 保管要求 |
| :--- | :--- | :--- | :--- |
| **`master.key`（`KEK_master`）** | 宿主机独立只读目录（如 `./secrets/master.key`） | 日常启动解封 `key-manifest.json` 中的 `DEK_db` 与 `KEK_attach`。 | 权限 `0400`/`0600`，**严禁**与数据库/附件放在同一目录，**严禁**随数据库备份打包到同一网盘。 |
| **`key-manifest.json`** | 宿主机独立目录（如 `./keys/key-manifest.json`） | 保存经 `KEK_master` 封装与经 `RecoveryKey` 封装的双份密文 `DEK_db` / `KEK_attach` 及 `RecoveryKey` 指纹（不含明文密钥）。 | 每次 `rewrap-kek` / `rekey-db` / `recover` 后需同步归档一份副本（即使单份泄露，无 `master.key` 或 `RecoveryKey` 仍无法解封）。 |
| **离线 `RecoveryKey`（`MKN1-...`）** | 仅首启或 `rekey-db` 一次性展示，**永不落盘** | 当 `master.key` 永久丢失时，在全新机器恢复访问加密库与加密附件的唯一独立路径。 | 强烈建议**双份物理隔离离线保管**（如加密密码管理器 + 异地纸质打印件）。 |
| **`mokkinote.db`（SQLCipher 4）** | `MOKKINOTE_DB_PATH`（默认 `<MOKKINOTE_DATA_DIR>/mokkinote.db`，Docker 为 `/var/lib/mokkinote/db/mokkinote.db`） | 全库 AES-256-CBC + HMAC-SHA512 加密存储（4096B 页、0 字节明文头）。 | 可安全异地/云端加密同步备份，但恢复时必须匹配对应时期的 `key-manifest.json` 与 `master.key`/`RecoveryKey`。 |
| **附件目录（`attachments/blobs/`）** | `<MOKKINOTE_DATA_DIR>/attachments/blobs/` | 存放附件二进制（默认明文 `.bin`；开启附件加密后为 64 KiB 分块 AEAD `.mokkienc`）。 | 按当前加密态制定差异化异地存储策略（见第 2.2 节）。 |

---

## 2. 日常备份策略

### 2.1 SQLCipher 加密数据库在线一致备份（`VACUUM INTO`）

> **切勿**在服务运行时直接 `cp`/`rsync` 正在写入的 `.db` 文件（可能因 WAL 未落盘导致备份撕裂）。

推荐两种一致性备份方式：

1. **停机冷备（最简单稳妥）**：
   ```bash
   docker compose stop mokkinote
   # 此时 WAL 已自动 checkpoint，打包加密库与对应清单快照（不包含 master.key！）
   cp ./data/db/mokkinote.db /backup/mokkinote-$(date +%F).db
   cp ./keys/key-manifest.json /backup/key-manifest-$(date +%F).json
   docker compose start mokkinote
   ```
2. **在线一致热备（基于 SQLCipher `VACUUM INTO`）**：
   - 应用内部 `db.Store.BackupEncrypted(ctx, destPath)` 使用 `VACUUM INTO` 生成自包含单文件加密快照，并自动校验目标文件头不以 `SQLite format 3\0` 开头（确保产出仍是 SQLCipher 密文，绝不降级为明文）。
   - 如通过 `sqlcipher` CLI 在线备份，须显式先执行 `PRAGMA key = "x'<64hex DEK_db>'"`，再执行 `VACUUM INTO '/backup/mokkinote-YYYY-MM-DD.db';`，最后核验前 16 字节非明文魔数：
     ```bash
     head -c 16 /backup/mokkinote-2026-11-23.db | strings | grep -q "SQLite format 3" && echo "ERROR: PLAINTEXT!" || echo "OK: ENCRYPTED"
     ```

### 2.2 附件目录备份策略（区分明文态 vs 加密态）

- **默认明文态（`encryption_enabled = false`，文件后缀 `.bin`）**：
  - 附件以明文存放于 `<MOKKINOTE_DATA_DIR>/attachments/blobs/`。
  - 若需上传至公有云对象存储或网盘，建议在备份传输层使用 `restic` / `borgbackup` / `rclone crypt` 对备份仓库整体加密。
- **可选静态加密态（`encryption_enabled = true`，文件后缀 `.mokkienc`）**：
  - 附件本身已通过 64 KiB 分块 AES-256-GCM（`MOKKIENC`）静态加密，且不生成明文缩略图缓存。
  - 备份时请确保附件目录与对应时期的 `key-manifest.json` 配套归档（`KEK_attach` 封装在 `key-manifest.json` 中）。

> **重要合规与物理存储诚实声明（SSD / CoW / 历史备份）**：
> 在现代 **SSD（磨损均衡 / FTL）** 或 **CoW 文件系统（Btrfs / ZFS / APFS）** 上，开启“附件静态加密”后删除旧明文源文件**无法保证底层闪存块立即物理覆写擦除**；此外，开启加密开关**不会自动清理或重写管理员此前已经制作的历史明文备份**。若您需要最高等级的静态保密性，建议启用宿主机全盘加密（LUKS / BitLocker / FileVault）并按需人工轮换清理早期明文历史备份。

---

## 3. 密钥轮换运维手册

> 执行任何密钥轮换 CLI 前，**必须先停止 MokkiNote 服务进程**并完成当前数据库与 `key-manifest.json` 的安全备份。

### 3.1 轮换主密钥 `KEK_master`（零重写数据库页，秒级完成）

适用于定期合规轮换 `master.key` 或怀疑旧 `master.key` 文件权限曾暴露：

```bash
# 1. 停止服务并生成新主密钥
openssl rand -hex 32 > /etc/mokkinote/secrets/master.key.new
chmod 0400 /etc/mokkinote/secrets/master.key.new

# 2. 执行 KEK 重封装（不改 DEK_db、不改 KEK_attach、不改 TOTPKey，现有 2FA 与附件无缝保留）
mokkinote keys rewrap-kek \
  --manifest /etc/mokkinote/keys/key-manifest.json \
  --old-key-file /etc/mokkinote/secrets/master.key \
  --new-key-file /etc/mokkinote/secrets/master.key.new

# 3. 原子替换主密钥文件并重启服务
mv /etc/mokkinote/secrets/master.key.new /etc/mokkinote/secrets/master.key
```

### 3.2 轮换数据库加密密钥 `DEK_db`（SQLCipher `PRAGMA rekey`）

`mokkinote keys rekey-db` 会在工作副本上执行 `VACUUM INTO` → `PRAGMA rekey` → `cipher_integrity_check` + `integrity_check` 校验，确认完全健康后才原子替换数据库与 `key-manifest.json`（B1 规范）。提供两种模式：

1. **默认安全模式（推荐：同步签发全新 `RecoveryKey`）**：
   ```bash
   export MOKKINOTE_MASTER_KEY_FILE=/etc/mokkinote/secrets/master.key
   mokkinote keys rekey-db \
     --db /var/lib/mokkinote/db/mokkinote.db \
     --manifest /etc/mokkinote/keys/key-manifest.json
   ```
   - 成功后会在 `stderr` 打印**全新的 `RecoveryKey`**（旧 `RecoveryKey` 对新库失效），并自动将 `instance_bootstrap.recovery_key_confirmed` 重置为 `0`，提醒管理员再次确认离线抄录。
   - 现有 `KEK_attach` 与由此派生的 `TOTPKey` 保持不变，已加密附件与已绑定 2FA 无需重新处理；JWT 签名密钥会随新 `DEK_db` 自动轮换（历史会话需重新登录）。

2. **保留原 `RecoveryKey` 模式（`--preserve-recovery-key`）**：
   ```bash
   export MOKKINOTE_MASTER_KEY_FILE=/etc/mokkinote/secrets/master.key
   mokkinote keys rekey-db \
     --db /var/lib/mokkinote/db/mokkinote.db \
     --manifest /etc/mokkinote/keys/key-manifest.json \
     --preserve-recovery-key
   # 按提示从 stdin 输入现有离线 RecoveryKey
   ```
   - 轮换 `DEK_db` 后使用现有 `RecoveryKey` 重新封装新 `DEK_db`，无需更换纸质恢复卡。

> **关于轮换前历史备份的重要提示**：
> `rekey-db` 只重新加密当前活跃数据库文件，**不会修改此前已经归档的旧加密备份文件**。如需从 `rekey-db` 之前的某份历史备份恢复，请使用该历史备份**当时配套**的 `key-manifest.json`（以及当时对应的 `master.key` 或 `RecoveryKey`）。

---

## 4. 裸机灾难恢复演练手册（S6）

**灾难假设**：原服务器彻底损毁且原 `master.key` 永久丢失；管理员仅保留：
1. 加密数据库备份 `mokkinote-backup.db`；
2. 与该备份配套的 `key-manifest.json`；
3. 附件目录备份 `attachments/blobs/`；
4. 离线保管的 256-bit **`RecoveryKey`**（`MKN1-...`）。

### 恢复步骤

```bash
# 1. 在全新机器准备物理分离目录并放入备份文件
mkdir -p /srv/mokki/data /srv/mokki/data/attachments/blobs /srv/mokki/keys /srv/mokki/secrets
cp /backup/mokkinote-backup.db /srv/mokki/data/mokkinote.db
cp /backup/key-manifest.json   /srv/mokki/keys/key-manifest.json
cp -a /backup/attachments/blobs/. /srv/mokki/data/attachments/blobs/

# 2. 在新机器生成全新的 master.key
openssl rand -hex 32 > /srv/mokki/secrets/master.key
chmod 0400 /srv/mokki/secrets/master.key

# 3. 凭离线 RecoveryKey 解封原 DEK_db & KEK_attach 并重封装到新 master.key
mokkinote keys recover \
  --manifest /srv/mokki/keys/key-manifest.json \
  --new-key-file /srv/mokki/secrets/master.key
# 提示 "Enter Recovery Key: " 时输入离线抄录的 MKN1-... 恢复密钥

# 4. 使用新 master.key 启动 MokkiNote 服务并验证
export MOKKINOTE_DATA_DIR=/srv/mokki/data
export MOKKINOTE_DB_PATH=/srv/mokki/data/mokkinote.db
export MOKKINOTE_MANIFEST_PATH=/srv/mokki/keys/key-manifest.json
export MOKKINOTE_MASTER_KEY_FILE=/srv/mokki/secrets/master.key
mokkinote serve
```

### 恢复验收清单

- [ ] `GET /healthz` 返回 `200 OK`；
- [ ] 使用原管理员账号登录（若启用了 2FA，因 `TOTPKey` 从 `KEK_attach` 派生，原 TOTP 验证器可直接通过！）；
- [ ] 抽查历史笔记内容、标签、评论、思维导图完整可读；
- [ ] 下载/播放已加密或明文附件，核验内容完整无报错；
- [ ] 建议演练后及时同步更新新机器的 `key-manifest.json` 备份副本。

---

## 5. 唯一管理员 2FA 锁死应急恢复（S15）

**场景**：个人自托管唯一管理员丢失验证器手机且 10 枚一次性恢复码全部遗失/耗尽，或因多次输错触发持久化限流锁定。

MokkiNote **严禁**通过任何 HTTP 接口关闭或重置 2FA，仅提供需宿主机本地权限的离线 CLI 逃生通道：

```bash
# 1. 停止 MokkiNote 服务进程（确保无并发写入锁）
docker compose stop mokkinote   # 或停止本机服务进程

# 2. 执行本地离线 2FA 重置（需提供当前有效的 master.key 以解封数据库）
export MOKKINOTE_MASTER_KEY_FILE=/etc/mokkinote/secrets/master.key
mokkinote admin reset-2fa \
  --db /var/lib/mokkinote/db/mokkinote.db \
  --manifest /etc/mokkinote/keys/key-manifest.json \
  --username <管理员用户名>
```

**该命令会在单事务内原子执行以下安全动作**：
1. 删除该用户的 `user_totp` 记录与全部 `user_recovery_codes`；
2. 清除该用户相关的 `auth_rate_limits` 锁定记录；
3. 递增 `users.token_version`，立即作废全部已签发 JWT Access Token 与 `media_ticket`；
4. 吊销该用户**全部活跃设备会话（`sessions`）与全部个人访问令牌（`personal_access_tokens`）**。

执行完成后重启服务，管理员即可仅凭密码登录并立即重新绑定新设备的 TOTP 2FA。
