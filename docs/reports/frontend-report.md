# MokkiNote（默栖）Phase 1 前端全面审计与可行性评估报告

- **编写角色**：前端工程师（Frontend Engineer）
- **审计范围**：
  - `old/mymemos/web`（只读参考，HEAD commit `dd55dba4`）
  - `old/chouchou/web` 及 `old/chouchou/desktop`（只读参考，HEAD commit `94404d06`）
  - `mokkinote/app.png`（品牌图标资产核验）
- **合规声明**：本次审计全程严格遵守只读隔离红线，未对 `old/mymemos` 与 `old/chouchou` 执行任何写入、构建、依赖安装或代码复制操作；所有功能与差异结论均基于源码与 Git 历史逐项核实并附文件路径证据。

---

## 1. 审计方法与核查命令记录

本报告所有源码统计、Git 演进与文件差异均通过以下只读命令获取并经逐文件阅读验证：

```powershell
# 1. 查看工作区顶层与新仓库结构
Get-ChildItem -LiteralPath "c:\Users\auzasr\Documents\Projects\MokkiNote Project" -Force | Select-Object Name, Mode
Get-ChildItem -LiteralPath "c:\Users\auzasr\Documents\Projects\MokkiNote Project\mokkinote" -Force | Select-Object Name, Mode

# 2. 核查 mymememos 与 chouchou 的真实 Git 提交历史
git -C "c:\Users\auzasr\Documents\Projects\MokkiNote Project\old\mymemos" log --oneline -n 40
git -C "c:\Users\auzasr\Documents\Projects\MokkiNote Project\old\chouchou" log --oneline -n 60

# 3. 核查 mymemos 相对上游 Memos 0.29.1 (5f194da7) 的全部前端自定义变更
git -C "c:\Users\auzasr\Documents\Projects\MokkiNote Project\old\mymemos" diff --name-status 5f194da7..HEAD -- web/

# 4. 核查 chouchou 相对 mymemos (dd55dba4) 的全部 web/ 与 desktop/ 文件级变更
git -C "c:\Users\auzasr\Documents\Projects\MokkiNote Project\old\chouchou" diff --name-status dd55dba4..HEAD -- web/ desktop/

# 5. 统计 old/mymemos/web/src 目录构成与组件分布
Get-ChildItem -LiteralPath "c:\Users\auzasr\Documents\Projects\MokkiNote Project\old\mymemos\web\src" -Directory | ForEach-Object { ... }

# 6. 核查 old/mymemos/web 是否存在批量导入/导出功能
Get-ChildItem -LiteralPath "c:\Users\auzasr\Documents\Projects\MokkiNote Project\old\mymemos\web\src" -Recurse -Include *.ts,*.tsx | Select-String -Pattern "(download|backup|export|import)" -CaseSensitive:$false

# 7. 核验 mokkinote/app.png 图像尺寸、像素格式与字节大小
Add-Type -AssemblyName System.Drawing
$img = [System.Drawing.Image]::FromFile("c:\Users\auzasr\Documents\Projects\MokkiNote Project\mokkinote\app.png")
# 输出: Width=1254, Height=1254, PixelFormat=Format32bppArgb, Length=707927 bytes
```

### 核心基线发现
- **`old/mymemos`** 基于上游 Memos `v0.29.1`（commit `5f194da7`），在其上叠加了 **25 个定制提交**至 `dd55dba4`，前端主要新增了：**TOTP 2FA（含恢复码）**、**AI 写作助手（SSE 流式侧边栏 + 编辑器光标插入）**、**6 套配色主题**及**自定义品牌图标/Favicon**。
- **`old/chouchou`** 直接基于 **`old/mymemos` 的 `dd55dba4`** 分叉演进（其 Git 历史完整包含 `dd55dba4`），在此之上新增 **54 个提交**至 `94404d06`，新增了 **念念（Niannian）多模态 AI 日记工作流**、**加密账本（Ledger）与备份恢复**、**2 套材质主题（高斯模糊/液态玻璃）与私人自定义背景**、**实例级 IANA 时区体系**、**桌面在线模式隔离策略**与 **Windows WPF + WebView2 在线桌面客户端（`desktop/`）**，同时**删减了 31 种语言包**（仅保留 `en` 与 `zh-Hans`）。

---

## 2. `old/mymemos/web` 全面审计

### 2.1 技术栈与工程结构
证据：`old/mymemos/web/package.json`、`old/mymemos/web/src/`
- **框架与构建**：React `19.2.6` + TypeScript `6.0.3` + Vite `8.0.11`（含 `babel-plugin-react-compiler`）+ Tailwind CSS `4.2.4` + Radix UI 原语 + Biome lint/format + Vitest `4.1.5`（27 个测试文件）。
- **源码体量**（不含 `types/proto`）：共 440 个文件，其中 `src/components` 258 个文件（21 个子目录）、`src/pages` 16 个页面、`src/hooks` 24 个 Hook、`src/contexts` 4 个 Context、`src/themes` 10 个文件（9 个主题样式 + `COLOR_GUIDE.md`）、`src/locales` 33 个语言包。

### 2.2 路由、守卫与全部页面清单
证据：`old/mymemos/web/src/router/routes.ts`、`src/router/index.tsx`、`src/router/guards.tsx`、`src/App.tsx`

- **懒加载容错**：通过 `lazyWithReload` 捕获动态导入 chunk 失败并基于 `sessionStorage("chunk-reload")` 自动刷新一次，避免重新部署后白屏。
- **实例未初始化跳转**：`App.tsx` L25-L29 监听 `profileLoaded && !instanceProfile.admin`，自动跳转 `/auth/signup` 注册首个管理员。
- **三类路由守卫**（`src/router/guards.tsx`）：
  - `LandingRoute`：已登录渲染 `Home`，未登录保留 query/hash 重定向至 `/explore`。
  - `RequireAuthRoute`：未登录重定向至 `/auth?redirect=<origin>`。
  - `RequireGuestRoute`：已登录用户访问登录/注册页时跳转安全 `redirect` 或 `/`；`/auth/callback` 明确置于守卫之外以免多标签页阻断 OAuth 回调。

| 路由路径 | 页面组件 | 布局容器 | 权限守卫 | 核心职责 |
| :--- | :--- | :--- | :--- | :--- |
| `/` | `pages/Home.tsx` | `RootLayout > MainLayout` | `LandingRoute` | 个人笔记主页（顶部编辑器 + 筛选条 + 分页笔记流） |
| `/home` | `Navigate -> /` | 无 | 无 | 历史路径向后兼容重定向 |
| `/explore` | `pages/Explore.tsx` | `RootLayout > MainLayout` | 公开 | 公开/站内可见笔记广场 |
| `/u/:username` | `pages/UserProfile.tsx` | `RootLayout > MainLayout` | 公开 | 指定用户公开主页、统计热力图与地图视图 |
| `/archived` | `pages/Archived.tsx` | `RootLayout > MainLayout` | `RequireAuthRoute` | 已归档笔记列表与恢复/彻底删除 |
| `/shortcuts` | `pages/Shortcuts.tsx` | `RootLayout > MainLayout` | `RequireAuthRoute` | CEL 表达式筛选“快捷视图”管理与语法校验 |
| `/about` | `pages/About.tsx` | `RootLayout > MainLayout`（隐藏左侧 Explorer） | 公开 | 版本信息与空状态小鸟精灵展示 |
| `/memos/:uid` | `pages/MemoDetail.tsx` | `RootLayout` | 公开/鉴权 | 单条笔记详情、父子评论、大纲/属性/分享侧栏 |
| `/memos/shares/:token` | `pages/MemoDetail.tsx` | `RootLayout` | Token 匿名访问 | 外链只读分享视图（自动重写附件 URL 附带 share token） |
| `/attachments` | `pages/Attachments.tsx` | `RootLayout` | `RequireAuthRoute` | 附件媒体库（媒体网格/文档/音频分 Tab + 未使用附件批量清理） |
| `/inbox` | `pages/Inboxes.tsx` | `RootLayout` | `RequireAuthRoute` | 站内通知收件箱（评论、@提及未读角标与已读/归档） |
| `/setting` | `pages/Setting.tsx` | `RootLayout` | `RequireAuthRoute` | 个人与管理员设置中心（12 个分区） |
| `/auth` | `pages/SignIn.tsx` | `App` | `RequireGuestRoute` | 密码登录（含 2FA 步骤）与 SSO/OAuth 入口 |
| `/auth/admin` | `pages/AdminSignIn.tsx` | `App` | `RequireGuestRoute` | 管理员独立密码登录入口（用于禁用普通密码登录时应急） |
| `/auth/signup` | `pages/SignUp.tsx` | `App` | `RequireGuestRoute` | 首次管理员初始化或开放注册页面 |
| `/auth/callback` | `pages/AuthCallback.tsx` | `App` | 无 | OAuth2/OIDC 回调处理 |
| `/403`, `/404`, `*` | `PermissionDenied.tsx` / `NotFound.tsx` | `RootLayout` | 公开 | 无权限与 404 兜底页 |

### 2.3 状态管理与 API 客户端架构
- **服务端状态**：TanStack React Query v5（`src/lib/query-client.ts`、`src/hooks/useMemoQueries.ts`、`useAttachmentQueries.ts`、`useUserQueries.ts`、`useInstanceQueries.ts`、`useMemoShareQueries.ts`）。
- **全局 React Context**（`src/contexts/`）：
  1. `AuthContext.tsx`：管理 `currentUser`、`userGeneralSetting`、`userWebhooksSetting`、`shortcuts`；应用启动时若无有效内存 token 会尝试用 HttpOnly refresh cookie 刷新（兼容 iOS PWA 隔离存储）；登出时清空 token 并 `queryClient.clear()`。
  2. `InstanceContext.tsx`：加载并缓存实例 Profile 与各类 `InstanceSetting`（General、MemoRelated、Storage、Tags、Notification、AI）。
  3. `MemoFilterContext.tsx`：双向同步筛选条件与 URL `?filter=...` 参数，支持 8 类因子（`tagSearch`、`visibility`、`contentSearch`、`displayTime`、`pinned`、`property.hasLink`、`property.hasTaskList`、`property.hasCode`）及快捷筛选 `shortcut`。
  4. `ViewContext.tsx`：持久化排序方向（`orderByTimeAsc`）与时间基准（`create_time` / `update_time`）至 `localStorage("memos-view-setting")`。
- **Token 生命周期与跨标签同步**（`src/auth-state.ts`、`src/connect.ts`、`src/hooks/useTokenRefreshOnFocus.ts`）：
  - Access Token 存 `localStorage("memos_access_token")` + 过期时间，使用 `BroadcastChannel("memos_token_sync")` 跨标签广播新 Token 防止并发刷新撞车。
  - `connect.ts` 使用 Connect-RPC Web 二进制传输（`useBinaryFormat: true`，`credentials: "include"`），拦截器支持请求前 30s 预刷新 + 401 单飞去重刷新重试（`X-Retry: true`）+ 焦点恢复 2min 预刷新；暴露 8 个 RPC 客户端：`instanceServiceClient`、`authServiceClient`、`userServiceClient`、`memoServiceClient`、`attachmentServiceClient`、`aiServiceClient`、`shortcutServiceClient`、`identityProviderServiceClient`。
- **实时增量失效**（`src/hooks/useLiveMemoRefresh.ts`）：通过 `fetch("/api/v1/sse")` 建立长连接，指数退避重连（1s~30s），接收 `memo.created/updated/deleted`、`memo.comment.created`、`reaction.upserted/deleted` 后精准 `invalidateQueries`，并用 `useSyncExternalStore` 暴露 `connected / connecting / disconnected` 状态。

### 2.4 Markdown 编辑器与渲染能力审计
- **编辑器现状（`src/components/MemoEditor/`，共 51 个文件）**：
  - **底层实现**：基于原生 `<textarea>`（`MemoEditor/Editor/index.tsx`）+ `useReducer` 状态机（`state/reducer.ts`）+ `textarea-caret` 光标坐标计算。
  - **关键事实确认**：**无实时分栏预览 / 所见即所得（WYSIWYG）模式**（`MemoPreview/MemoPreview.tsx` 仅用于关联笔记卡片预览，非编辑器预览窗格）。
  - **已具备能力**：
    - 自动增高与滚屏跟随光标；Focus Mode 全屏专注编辑（`FocusModeOverlay.tsx`）。
    - 斜杠命令（`Editor/commands.ts` + `SlashCommands.tsx`）：`/todo`、`/code`、`/link`、`/table`。
    - 标签自动补全（`TagSuggestions.tsx` 输入 `#` 触发）与回车列表自动续行（`useListCompletion.ts`）。
    - 快捷键：`Ctrl/Cmd+B` 粗体、`Ctrl/Cmd+I` 斜体、`Ctrl/Cmd+K` 链接、选中文本粘贴 URL 自动包裹为 `[text](url)`（`Editor/shortcuts.ts`）、`Ctrl/Cmd+Enter` 提交保存（`hooks/useKeyboard.ts`）。
    - 附件上传：点击上传媒体/任意文件、拖拽上传（`useDragAndDrop.ts`）、剪贴板粘贴图片/文件（`EditorContent.tsx`）。
    - 语音录制与 AI 转写：`AudioRecorderPanel.tsx` + `VoiceWaveform.tsx` + `transcriptionService.ts`（需管理员配置 OpenAI/Gemini 转写模型，失败自动回退为音频附件）。
    - 扩展元数据：可见性切换（Private/Protected/Public）、自定义创建/修改时间（`TimestampPopover.tsx`）、关联其他笔记（`LinkMemoDialog.tsx`）、地理位置选择（`Leaflet` + 逆地理编码 `LocationDialog.tsx`）。
    - 本地草稿自动保存：`useAutoSave.ts` + `cacheService.ts`（500ms 防抖写入 `localStorage`）。
- **渲染器现状（`src/components/MemoContent/`，共 27 个文件）**：
  - 管线：`react-markdown` v10 + Remark 插件（`remarkDisableSetext`、`remarkMath`、`remarkGfm`、`remarkSplitMixedTaskLists`、`remarkBreaks`、`remarkMention`、`remarkTag`、`remarkPreserveType`）+ Rehype 插件（`rehypeRaw`、`rehypeSanitize(SANITIZE_SCHEMA)`、`rehypeHeadingId`、`rehypeKatex`）。
  - 富内容能力：GFM 表格（`Table.tsx`）、代码高亮与一键复制（`CodeBlock.tsx` + `highlight.js`）、Mermaid 图表（`MermaidBlock.tsx`）、KaTeX 数学公式、任务清单直接勾选写回（`TaskListItem.tsx` + `markdown-task-actions.ts`）、可信 iframe 白名单（`TrustedIframe.ts`）、链接预览卡片（`LinkMetadataCard.tsx`）、动态照片播放（`MotionPhotoPlayer.tsx`）、详情页标题大纲（`MemoOutline.tsx`）。
  - **发现的代码缺陷**：`CodeBlock.tsx` L39 使用 `resolvedTheme.includes("dark")` 判断暗色代码高亮主题，漏掉了自定义暗色主题 `"midnight"`（而 `utils/theme.ts` L221 使用 `EXPLICIT_DARK_THEMES` 显式包含了 `"midnight"`）。

### 2.5 核心业务功能核查（标签、搜索、日历、附件、分享、导入导出、设置）
- **标签体系**：左侧 `MemoExplorer/TagsSection.tsx` + `TagTree.tsx` 支持多级斜杠嵌套标签树（如 `work/project`）、按计数/名称排序、重命名与删除；管理员 `Settings/TagsSection.tsx` 支持按标签/正则配置卡片背景色与内容模糊遮罩（`blurContent`，常用于敏感/剧透内容）。
- **搜索与筛选**：`SearchBar.tsx` + `MemoFilters.tsx` 支持全文检索、标签、日期、置顶、可见性、含链接/任务/代码组合过滤；`pages/Shortcuts.tsx` 支持使用 CEL 表达式创建可复用筛选视图（含 `validateOnly` 服务端校验）。
- **日历与统计**：`StatisticsView.tsx` + `ActivityCalendar/MonthCalendar.tsx`、`YearCalendar.tsx` 提供月/年热力图，点击任意日期（含空日期）可按该日筛选并预填新建笔记的默认创建时间（`deriveDefaultCreateTime.ts`）；`UserMemoMap.tsx` 提供基于 Leaflet 的聚合地图视图。
- **归档与回收**：`MemoActionMenu.tsx` 支持置顶、编辑、复制链接/全文、任务一键全选/取消、归档/恢复、删除（含 `ConfirmDialog` 二次确认）。
- **附件管理**：`pages/Attachments.tsx` + `AttachmentLibrary/` 将附件分为 媒体（图片/视频/实况照片，支持 `PreviewImageDialog` 缩放灯箱）/ 文档 / 音频 三类，支持分页加载、单文件下载与按 `memo_id == null` 批量清理未使用孤儿附件（每批 100 条）。
- **分享功能**：
  1. **链接分享**（`MemoDetailSidebar/MemoSharePanel.tsx`）：支持创建 `never / 1d / 7d / 30d` 过期时间的分享 Token（`/memos/shares/:token`），支持复制与随时撤销。
  2. **分享图导出**（`MemoActionMenu/MemoShareImageDialog.tsx`、`memoShareImage.ts`）：基于 `html-to-image` 将单条笔记渲染为 PNG 图片并下载/复制。
- **导入导出核查结论**：经全仓正则检索与页面核查，**`old/mymemos/web` 不存在任何批量笔记/数据库导入或导出功能**。全站与导出/下载相关的交互仅限：单附件下载（`helpers/utils.ts` L33）、单条笔记分享长图 PNG 导出（`MemoShareImageDialog.tsx`）、2FA 恢复码 `.txt` 文本下载（`TwoFactorSection.tsx` L32）。
- **设置中心（12 个分区，`Settings/settingSections.ts`）**：
  - 普通用户（3）：`my-account`（资料/改密/关联身份/Access Token/2FA/注销账号）、`preference`（语言/主题/默认可见性）、`webhook`。
  - 管理员（9）：`member`、`system`（站点自定义标题/Logo/自定义 CSS 与 JS 注入 —— 注意 `App.tsx` L40-L46 直接注入 `<script>` 存在高 XSS 风险）、`memo`、`tags`、`storage`（DB/本地/S3）、`notification`、`sso`、`ai`、`resource-stats`。

### 2.6 主题系统（含 6 套自定义配色主题）
证据：`old/mymemos/web/src/utils/theme.ts`、`src/themes/*.css`、`src/components/ThemeSelect.tsx`
- 共提供 **10 个选项**（1 个 `system` 跟随系统 + 3 套上游内置 `default`/`default-dark`/`paper` + 6 套 `mymemos` 自定义主题 `ocean`/`forest`/`sakura`/`sunset`/`lavender`/`midnight`，commit `6598c2a6`）。
- 机制：通过 Vite `?raw` 导入主题 CSS 变量表，运行时动态插入 `<style id="instance-theme">`，设置 `<html data-theme="...">`、`colorScheme` 与 `<meta name="theme-color">`，并在 `main.tsx` 首屏渲染前调用 `applyThemeEarly()` 防止 FOUC 闪烁。优先级：`用户远端设置 > localStorage("memos-theme") > 系统偏好`。

### 2.7 2FA 登录与设置流程
证据：`old/mymemos/web/src/components/PasswordSignInForm.tsx`、`src/components/Settings/TwoFactorSection.tsx`
- **登录两步验证**：
  1. 提交用户名密码调用 `authServiceClient.signIn`。
  2. 若服务端返回 `Code.FailedPrecondition` 且消息含 `2fa_required`（commit `9ca7c0e1` 专门改用 `FailedPrecondition` 避免触发认证拦截器的 token 刷新循环），表单切换至二步验证视图。
  3. 支持 6 位 TOTP 验证码或一次性恢复码（`useRecoveryCode` 切换）；捕获 `Code.ResourceExhausted` 提示频率受限，捕获 `Code.InvalidArgument` 停留本页提示验证码错误。
  - **细节问题**：L162 使用 `type="number"` 输入 TOTP，在部分浏览器会渲染上下增减箭头且对前导零处理体验不如 `type="text" inputMode="numeric"`（设置弹窗中已采用后者）。
- **账户绑定与管理**（`TwoFactorSection.tsx`）：
  - 查询状态：`getTwoFactorStatus` 显示启用状态及剩余恢复码数量。
  - 启用流程：`startTwoFactorEnrollment` 获取 `secret` 与 `otpauthUri` -> `QRCodeSVG` 渲染二维码 + 展示手动密钥 -> 输入 6 位 TOTP 调用 `enableTwoFactor` -> 强制展示一次性恢复码并提供“复制”和“下载 `recovery-codes.txt`”。
  - 运维操作：输入当前 TOTP 可重新生成恢复码（`regenerateRecoveryCodes`）或关闭 2FA（`disableTwoFactor`）。

### 2.8 AI 写作助手
证据：`old/mymemos/web/src/components/AIAssistant/AIAssistantPanel.tsx`、`useAssistantStream.ts`、`src/utils/editorBridge.ts`、`src/components/Settings/AISection.tsx`
- **入口与布局**：挂载于 `MainLayout.tsx` L85；初始化调用 `aiServiceClient.getAssistantConfig({})`，默认关闭，启用后右下角出现悬浮按钮；桌面端展开为右侧 380px 固定停靠栏，移动端为右侧滑出 `Sheet`。
- **流式交互**：`useAssistantStream.ts` 使用原生 `fetch("/api/v1/ai/assist")` 发送 Bearer Token 与历史消息列表，手动解析 SSE `data: {delta, done, error}` 事件流，支持 `AbortController` 中断生成。
- **编辑器桥接**（`editorBridge.ts`）：每个 `MemoEditor` 在 textarea `focus` 时注册当前光标插入回调，点击助手消息的“插入”按钮直接写入最后聚焦的编辑器光标处；若无聚焦编辑器则自动降级复制到剪贴板并 Toast 提示。
- **后台配置**（`AISection.tsx`）：仅管理员可见，支持配置 BYOK 供应商（OpenAI / Gemini，密钥掩码回显）、语音转写配置、写作助手开关/模型/System Prompt（非管理员读取时后端脱敏）。

### 2.9 国际化与快捷键
- **国际化**：`src/i18n.ts` 注册 **33 种语言**（按需动态 `import('./locales/${lang}.json')`），支持 `zh -> zh-Hans`、`zh-HK/TW -> zh-Hant` 回退，启动前 `applyLocaleEarly()` 防语言闪烁。
- **快捷键核查**：
  - 编辑器级：`Ctrl/Cmd+B`、`Ctrl/Cmd+I`、`Ctrl/Cmd+K`、`Ctrl/Cmd+Enter` 保存、`/` 斜杠命令、`#` 标签提示、`Enter` 列表续行。
  - 全局级：**无全局快捷键系统**（无 `Cmd/Ctrl+K` 全局命令面板或全局新建/搜索快捷键；路由 `/shortcuts` 是 CEL 筛选视图而非键盘快捷键）。

---

## 3. `old/chouchou/web` 与 `old/chouchou/desktop` 全面审计

基于 `git diff --name-status dd55dba4..HEAD -- web/ desktop/` 与逐文件源码阅读，`chouchou` 相对 `mymemos` 的**全部新增、修改与删减**如下：

### 3.1 `old/chouchou/web` 相对 `old/mymemos/web` 变更清单

#### (A) 全新业务模块
1. **念念（Niannian）持久化多模态 AI 日记工作流**
   - 路由与入口：`ROUTES.NIANNIAN`（`/niannian`，独立全屏壳 `niannian-shell`，隐藏主导航与 `MemoExplorer`），位于 `Navigation.tsx` 第二位。
   - 核心文件：`pages/Niannian.tsx`、`hooks/useNiannian.ts`、`components/Niannian/{NiannianChat,NiannianComposer,NiannianDraft,NiannianGlow,NiannianPanels,NiannianStage}.tsx`、`niannian.css`、`types/proto/api/v1/niannian_service_pb.ts`。
   - 功能特征：
     - 多会话管理（创建/切换/删除会话，后端持久化会话与消息）。
     - 多模态对话：支持勾选历史消息上下文（上限 30 条）与上传会话图片（PNG/JPEG/WebP，单张 ≤ 2MB，上下文 ≤ 3 张），支持聊天模式与日记草稿生成模式双 SSE 流式输出。
     - **严谨的草稿确认状态机**（`NiannianDraft.tsx`）：带乐观锁 `expectedRevision` 保存草稿、生成幂等 `confirmationId` 调用 `confirmDraft` 将日记原子化转为私密笔记（含图片绑定）、网络不确定时锁定写操作并提供 `reconcile` 对账恢复。
     - **隐私与离开保护**：使用 `useBlocker` 与 `useBeforeUnload` 防止未保存草稿丢失；接入 `AuthContext.privateSessionSignal`，登出或切换账号前同步 `abort` 所有在途请求并立即卸载私有界面（`Niannian.tsx` L316-L334）。
2. **加密账本（Ledger）与加密备份恢复**
   - 路由与入口：`ROUTES.LEDGER`（`/ledger`）+ 设置页新增 `ledger`（普通用户）与 `ledger-encryption`（管理员只读加密状态/密钥版本/轮换时间）两个分区。
   - 核心文件：`pages/Ledger.tsx`、`hooks/useLedger.ts`、`hooks/useLedgerDisplayPreferences.ts`、`components/Ledger/{EntryForm,EntryList,SummaryChart,TagManager}.tsx`、`components/Settings/{LedgerSection,LedgerBackup,LedgerPreferences}.tsx`、`lib/{ledger,ledger-backup,ledger-operation}.ts`、`ledger_service_pb.ts`。
   - 功能特征：
     - 收支流水 CRUD（基于 BigInt `minor` 最小货币单位避免浮点精度误差）、日/月/年维度汇总、纯 SVG 环形图（`SummaryChart.tsx`）、自定义账目标签管理、显示偏好持久化。
     - **加密备份与冲突预检恢复**（`LedgerBackup.tsx`）：用户设密导出 `.chouchou-ledger` 加密文件；恢复前强制执行 **Preview 预检**（展示源/目标账号、时区、新增/跳过标签与流水数、冲突数及校验摘要 `backupDigest`），确认后带 `requestId` + `confirmationToken` 幂等提交，失败不确定态支持 `check` 查证恢复。
3. **2 套材质主题与私人响应式自定义背景**
   - 核心文件：`themes/gaussian-blur.css`、`themes/liquid-glass.css`、`components/BackgroundTheme.tsx`、`components/Settings/BackgroundThemeSection.tsx`、`hooks/useBackgroundTheme.ts`、`theme_service_pb.ts`。
   - 功能特征：
     - 主题扩展至 12 个选项：新增 `gaussian-blur`（高斯模糊）与 `liquid-glass`（液态玻璃），均通过 `data-material` + `data-appearance` 跟随系统明暗模式（`utils/theme.ts` L119-L121, L270-L280）。
     - 私人背景资产：上传受鉴权保护的 PNG/JPEG/WebP 背景图，支持实时预览、铺放方式（`cover/contain`）、焦点坐标（`focalX/focalY`）与暗色遮罩浓度（`overlay` 0~80%）滑块调节，支持 Apply / Discard / Reset / Reload 与并发冲突保护。
4. **实例级 IANA 时区体系**
   - 核心文件：`lib/timezone.ts`、`lib/instance-timezone.ts`，改造覆盖 `InstanceContext.tsx`、`InstanceSection.tsx`、`ActivityCalendar/*`、`DateTimeInput.tsx`、`MemoHeader.tsx`、`TimestampPopover.tsx`、`useDateFilterNavigation.ts`、`useFilteredMemoStats.ts`、`useMemoFilters.ts`、`UserMemoMap.tsx`、`MemoShareImagePreview.tsx` 等 15+ 消费者组件。
   - 功能特征：所有自然日边界（含夏令时 23/25 小时与跳日边界，见 `lib/timezone.ts` L48-L67）和日期显示统一服从服务端实例时区而非本地浏览器时区；时区加载失败时在 `main.tsx` 顶部渲染告警横幅并阻塞写敏感确认操作。
5. **桌面在线模式（Desktop Online Mode）Web 侧防落盘安全边界**
   - 核心文件：`utils/desktopMode.ts`、`lib/desktop-connection.ts`、`components/DesktopOnlineBoundary.tsx`，并改造 `connect.ts`、`main.tsx`、`cacheService.ts`、`useAutoSave.ts`、`useLiveMemoRefresh.ts`、`useAssistantStream.ts`。
   - 功能特征：通过 UA 标记 `ChouchouDesktop/1.0.1` 识别桌面外壳，启用后：
     - 每 15 秒及焦点/网络变化时探测 `/healthz`（严验 200 + 无重定向 + `text/plain` + `"Service ready."`），离线立即取消所有在途请求、清空 React Query 缓存并切至阻断遮罩页，严禁展示过期私密数据。
     - 彻底禁用 `MemoEditor` 的 `localStorage` 草稿自动保存并清理旧草稿（`cacheService.ts`、`useAutoSave.ts`）。
     - 所有私有请求附带 `cache: "no-store"` 与 epoch 校验（`desktop-connection.ts`）。

#### (B) 对既有功能的修改
- **AI 设置升级**（`Settings/AISection.tsx`、`settingSections.ts`）：
  - AI 供应商新增 **`ANTHROPIC`** 类型（原仅 OpenAI / Gemini）。
  - 设置入口作用域从 `admin` 改为 `basic`（普通用户可查看只读安全状态），管理员编辑 System Prompt 需先通过二次确认解锁（`promptUnlocked` / `confirmPromptEdit`），并修复未加载完配置前允许误改的问题。
- **AuthContext 安全生命周期增强**（`contexts/AuthContext.tsx`）：新增 `privateSessionSignal`（`AbortSignal`），在 `logout()` 的首个 `await` 之前或用户/角色变更时立即中止所有私有模块请求并重置 `InstanceContext` 鉴权配置。
- **品牌与移动端视口适配**（`index.html`、`site.webmanifest`、`pages/About.tsx`、`index.css`）：标题改为 `Chouchou`（v1.0.1），新增 `viewport-fit=cover`、`apple-mobile-web-app-title` 与 `app-viewport-min` 样式类；`MainLayout.tsx` 为内容区包裹实心背景卡片（适配背景图可读性），并对 `/niannian` 与 `/ledger` 隐藏 `MemoExplorer`。
- **测试覆盖大幅扩充**：新增 28 个前端 Vitest 测试文件（覆盖桌面在线边界、账本与备份传输、念念流式与隐私会话、时区边界、背景主题、材质主题等）。

#### (C) 明确删减项
- **删减 31 个语言包**：`git diff` 确认删除了 `web/src/locales/` 下除 `en.json` 和 `zh-Hans.json` 外的全部 31 个语言 JSON 文件（`ar`, `ca`, `cs`, `de`, `en-GB`, `es`, `fa`, `fr`, `gl`, `hi`, `hr`, `hu`, `id`, `it`, `ja`, `ka-GE`, `ko`, `mr`, `nb`, `nl`, `pl`, `pt-BR`, `pt-PT`, `ru`, `sl`, `sv`, `th`, `tr`, `uk`, `vi`, `zh-Hant`），`i18n.ts` 改为显式双语静态映射。
- **删减 `tests/about-page.test.tsx`**，替换为 `tests/About.test.tsx`。

### 3.2 `old/chouchou/desktop` 全面审计
证据：`old/chouchou/desktop/windows/`（12 个源码/配置文件）及 `windows.tests/`（7 个测试/配置文件）
- **技术栈**：C# / .NET 10（`net10.0-windows`，WPF）+ `Microsoft.Web.WebView2` `1.0.4191.47`，仅面向 `win-x64` 打包（`Chouchou.Desktop.csproj`）。
- **定位**：**纯粹的在线安全薄壳浏览器**（窗口标题 `念念 · 在线窗口`，`MainWindow.xaml`），不含任何本地数据库或离线业务能力。
- **核心模块与安全机制**：
  1. `ServerAddress.cs` / `ServerAddressSettings.cs`：仅允许合法 HTTPS 地址（禁止 userinfo、反斜杠、控制字符、query/fragment，长度 ≤ 4096 字节；仅 `#if DEBUG` 下可选本机 loopback HTTP），持久化至 `%LocalAppData%\Chouchou\server-url.txt`。
  2. `WebViewHost.cs`：禁止以管理员权限运行；强制 WebView2 `IsInPrivateModeEnabled = true`、`ExclusiveUserDataFolderAccess = true`、关闭扩展/DevTools/HostObjects/WebMessage/密码与表单自动填充；注入 UA 标记 `ChouchouDesktop/1.0.1`；拒绝无效服务器证书与外部 URI Scheme；对 `/api/v1/`、`/memos.api.v1.`、`/file/` 强制附加 `Cache-Control: no-store`。
  3. `WebViewCachePolicy.cs`：通过 Chrome DevTools Protocol 强制禁用 HTTP 缓存并绕过 Service Worker（`Network.setCacheDisabled` + `Network.setBypassServiceWorker`）。
  4. `NavigationPolicy.cs` / `LoginNavigation.cs`：同源站内导航允许在 WebView 内打开；普通外部 HTTPS 链接交由系统默认浏览器打开；OAuth 登录仅白名单放行实例声明的单一 HTTPS 授权源，禁止跨域联合登录。
  5. `ProfileLifecycle.cs`：为每次连接创建带严格 Windows ACL（仅当前用户与 SYSTEM 完全控制）的临时会话目录，使用 `owner.lock` 排他锁与重解析点（ReparsePoint/符号链接）全树防护，进程确认退出后（`.exited` 证据文件）彻底删除 `BrowserData`；若退出超时则标记 `Pending` 留待下次启动安全清理。

---

## 4. `mymemos` vs `chouchou` 前端功能对照表与分类建议

> **治理红线提示**：以下分类仅为 Phase 1 前端侧初步建议，**未经用户明确批准，不得删除任何旧项目已有功能**。所有标记为“删除建议”或“待确认”的条目均须在 Phase 1 末提交用户决策。

| 功能模块 | `old/mymemos/web` | `old/chouchou/web` & `desktop` | 初步分类建议 | 理由与 MokkiNote 重构说明 |
| :--- | :--- | :--- | :--- | :--- |
| 笔记流、置顶、归档、回收、评论、表情反应、排序基准 | 完整支持 | 完整保留 | **完整保留** | 核心笔记主干，MokkiNote 须独立重建 API 与数据模型 |
| 标签树（多级嵌套）、标签管理、标签配色与内容模糊 | 完整支持 | 完整保留 | **完整保留** | 强高频组织能力，需兼容导入 `mymemos` 标签规则 |
| 全文检索、URL 组合筛选、CEL 快捷筛选视图 | 完整支持 | 完整保留 | **优化重构** | 保留全部检索/筛选能力；`/shortcuts` 建议优化为可视条件构造器+高级表达式模式 |
| 活动日历热力图（月/年）与日期筛选联动 | 完整支持（本地时区） | 增强为实例 IANA 时区 | **优化重构** | 吸收 `chouchou` 时区确定性设计，避免跨时区日期偏移 |
| Markdown 渲染（GFM、代码高亮、KaTeX、Mermaid、任务勾选、大纲） | 完整支持（含 `midnight` 高亮小缺陷） | 完整保留 | **优化重构** | 修复暗色高亮判断，统一渲染管线并与新编辑器实时预览共用 |
| Markdown 编辑器（纯 textarea、斜杠命令、标签补全、附件拖拽粘贴） | 纯文本无实时预览 | 桌面端禁用本地草稿 | **优化重构** | **核心升级项**：升级为源码 + 实时预览 + 工具栏 + 表格/代码块/图片附件 + 移动端适配 |
| 附件媒体库（图片/视频/音频/文档分类、灯箱缩放、未使用清理） | 完整支持 | 完整保留 | **完整保留** | 配合 MokkiNote 可选附件静态加密，补齐加密状态展示与鉴权流式加载 |
| 语音录制 + AI 转写 | 完整支持（需配 AI） | 完整保留 | **待确认** | 若 MokkiNote 不默认内置外部 AI 依赖，可保留纯录音附件，转写作为可选插件/待确认 |
| 地理位置标注与聚合地图（Leaflet） | 完整支持 | 完整保留 | **待确认** | 依赖外部地图瓦片/逆地理编码服务，需确认私有化/离线场景是否保留或降级为纯文本坐标 |
| 分享链接（带过期时间/撤销）与分享长图 PNG | 完整支持 | 完整保留 | **完整保留** | 高实用价值，需注意静态加密附件在分享态的受控访问策略 |
| 6 套定制配色主题（Ocean/Forest/Sakura/Sunset/Lavender/Midnight）+ Light/Dark/Paper/System | 完整支持（10 选项） | 完整保留 | **完整保留** | 完整继承并按 MokkiNote 视觉系统重构 Design Token |
| 2 套材质主题（Gaussian Blur / Liquid Glass）+ 私人自定义背景 | 无 | 完整新增 | **待确认** | 视觉个性化增益明显，但涉及背景存储与毛玻璃性能开销，需用户确认是否纳入首版 |
| TOTP 2FA（二维码绑定、6 位验证码、一次性恢复码下载/重置） | 完整支持 | 完整保留 | **优化重构** | 必须保留；修复登录页 `type="number"` 缺陷，强化首次管理员初始化与 2FA 引导 |
| OAuth2 / SSO 外部身份提供商 | 完整支持 | 完整保留 | **待确认** | MokkiNote 首阶段定位个人/私密单实例优先，需确认是否首版保留 SSO 配置 |
| Webhook 与 Access Token 管理 | 完整支持 | 完整保留 | **优化重构** | Access Token 建议作为多端/第三方同步凭证体系保留；Webhook 待确认优先级 |
| 站内信 / 收件箱（评论与 @提及）与 Explore 广场 | 完整支持 | 完整保留 | **待确认** | 若 MokkiNote 偏重单人私密多端同步，需确认 Explore 与多用户协作通知的展示权重 |
| 自定义 CSS/JS 注入（`additionalStyle` / `additionalScript`） | 管理员可注入任意 `<script>` | 完整保留 | **删除建议** | **高安全风险（存储型 XSS 风险）**，建议禁用任意 JS 注入（须经用户批准） |
| 侧边栏 AI 写作助手（SSE 流式 + 插入编辑器） | 完整支持（OpenAI/Gemini） | 增强（+Anthropic + 只读态） | **待确认** | 涉及外部 LLM 隐私外发，需用户确认是否在 MokkiNote 保留或设为独立可选模块 |
| 念念（Niannian）多模态 AI 日记工作流 | 无 | 完整新增（`/niannian`） | **待确认** | 属于 `chouchou` 特色扩展，依赖外部多模态 AI，需用户决策是否迁入 MokkiNote |
| 加密账本（Ledger）+ 加密备份恢复 | 无 | 完整新增（`/ledger`） | **待确认** | 属于 `chouchou` 扩展记账域，与笔记/思维导图主域正交，需用户明确取舍 |
| 国际化语言包（33 语言 vs 2 语言） | 33 种语言 | 删减为 `en` + `zh-Hans` | **优化重构** | 首版以 `zh-Hans` + `en` 为一等公民保证 100% 翻译质量，保留 i18n 架构扩展性 |
| Windows WPF + WebView2 在线桌面客户端（`desktop/`） | 无 | 完整新增 | **删除建议** | MokkiNote 架构明确 Web 优先并预留统一版本化 API 给未来独立多端；若暂不维护 C#/.NET 10 栈建议不沿用（须经用户批准） |
| 批量数据迁移 / 导入导出向导 | **无** | 仅账本支持加密备份恢复 | **全新建设** | MokkiNote 核心新增：Web 端 `mymemos` 数据库 + 附件可视化迁移向导与校验报告 |
| XMind 风格传统层级思维导图 | **无** | **无** | **全新建设** | MokkiNote 核心新增模块 |

---

## 5. MokkiNote 新前端关键模块可行性与风险评估

### 5.1 Markdown 编辑器（源码 + 实时预览 + 表格/代码块/图片附件 + 移动端适配）
- **方案对比与推荐**：
  - **推荐方案：CodeMirror 6（源码编辑核心）+ 统一 `remark/rehype` 实时预览面板（桌面端支持“源码 / 分栏预览 / 纯预览”三态切换，移动端支持“编辑 / 预览”双 Tab + 底部悬浮快捷格式工具栏）**。
  - **为什么不优先选纯 `<textarea>`**：旧版 `<textarea>` 缺乏语法高亮、表格对齐辅助、撤销栈精细控制、代码围栏缩进、大文档性能及双向滚动同步锚点。
  - **为什么不优先选纯 WYSIWYG（TipTap/Milkdown）作为唯一模式**：用户明确要求“源码 + 实时预览”，且导入的 `mymemos` 历史笔记包含复杂 GFM 表格、KaTeX、Mermaid、自定义 `#tag` 与混合任务列表，所见即所得双向 AST 序列化容易破坏原始 Markdown 格式导致无意 Diff。
- **关键能力设计**：
  - 工具栏：标题/粗体/斜体/删除线/引用/列表/任务/代码块（选语言）/表格可视化插入器（选行列生成 GFM）/链接/图片附件上传/全屏专注/视图切换。
  - 附件无缝插入：支持拖拽、粘贴截图、点击上传 -> 自动上传并插入受鉴权的内部资源引用（支持静态加密附件解密流预览），上传中显示占位进度条，失败可重试。
- **主要技术风险与缓解**：
  1. **移动端虚拟键盘与 IME 组合输入**：中文拼音输入法在 `compositionstart/end` 期间严禁触发斜杠命令或强制改写选区；使用 `visualViewport` API 动态吸顶底部格式工具栏，避免被软键盘遮挡。
  2. **分栏滚动同步抖动**：通过 `remark` 节点行号映射（`data-source-line`）做分段插值同步，图片/Mermaid 异步加载完成后重算锚点，避免页面跳动。
  3. **渲染 XSS 风险**：保留 `rehype-sanitize` 严格白名单，绝不直接 `dangerouslySetInnerHTML` 渲染未清洗 HTML；Mermaid 开启 `securityLevel: 'strict'`。

### 5.2 XMind 风格传统层级思维导图模块
- **需求要点**：中心主题、多级分支、拖拽重组（调整父节点/兄弟排序）、节点折叠与展开、自动防重叠布局（逻辑结构图/左右均衡思维导图）、画布缩放与平移、键盘高效操作（`Tab` 新建子节点、`Enter` 新建同级节点、`Delete` 删除、`Space`/双击编辑、`Ctrl+Z/Y` 撤销重做）、与笔记双向/单向关联、导出预留（PNG/SVG/Markdown 大纲/JSON）。
- **技术选型评估**：
  - **候选 A：`simple-mind-map`（MIT 协议）**：专为类 XMind 传统层级思维导图打造，内置逻辑结构图/思维导图自动布局、拖拽重组、展开收起、缩放平移、小地图、快捷键、导出 PNG/SVG/MD/JSON，研发周期最短；风险在于默认包体偏大、UI 样式与 React 状态整合需封装适配层、移动端双指缩放与触控拖拽需重点实测与二次调优。
  - **候选 B：自研 SVG/Canvas 渲染 + `d3-flextree`（变宽树布局算法）+ React 节点/浮层编辑**：完全可控的数据结构（JSON Tree）、极佳的包体体积与主题 Token 融合度、易于深度定制“节点关联笔记卡片预览”；风险在于拖拽命中热区、连线贝塞尔曲线、导出高清图像/字体嵌入、大节点数（500+ 节点）虚拟化与移动端手势工程量显著更高。
  - **候选 C：React Flow / Cytoscape**：面向自由拓扑图而非 XMind 严格树形交互，键盘新建/自动树排版体验需大量重写，**不推荐作为 XMind 层级导图首选**。
- **可行性结论与建议**：
  - 在 Phase 2 架构评审时与 `@architect` 共同锁定：**采用独立、版本化的标准层级树 JSON Schema（与具体渲染库解耦，如 `{ schemaVersion, layout, root: { id, text, collapsed, style, linkedNoteIds[], children[] } }`）持久化**。
  - 渲染引擎建议先基于 **候选 A（`simple-mind-map` 核心，按需按插件引入）或轻量 `d3-flextree + SVG` 原型**做 1 天 PoC 对比（重点验证移动端触摸、中文 IME 编辑、主题变量跟随与 300+ 节点流畅度），因为数据格式完全独立，未来可零迁移成本替换渲染器。
- **关键风险**：
  1. **移动端触屏交互**：小屏上拖拽重排与画布平移极易手势冲突，移动端需提供“长按进入拖拽模式”或底部工具栏按钮（上移/下移/升级/降级/加子节点）作为确定性兜底。
  2. **并发同步冲突**：思维导图整树 JSON 若粗粒度覆盖容易丢节点，需至少做到基于 `revision` 的乐观锁冲突检测，并在冲突弹窗中展示节点级差异摘要或允许“另存为副本导图”。
  3. **与笔记关联完整性**：被关联笔记删除/归档时，导图节点上的引用芯片需优雅降级显示“已归档/已删除”，不可导致导图崩溃。

### 5.3 Web 端 `mymemos` 数据库 + 附件可视化迁移向导与校验报告页
- **交互流程设计（5 步状态机）**：
  1. **数据源接入与只读声明**：支持管理员上传 `memos_prod.db`（及可选 `-wal` / `-shm` 文件）与附件目录压缩包/服务器本地只读路径选择；页面明确提示“仅对只读快照解析，绝不修改原始文件”。
  2. **预检（Dry-Run）与账号映射**：展示后端预检结果（旧库 schema 版本、表记录统计、缺失附件清单、异常/损坏记录提示、未知扩展字段清单、重复导入幂等指纹检测）；提供“旧用户 -> MokkiNote 目标管理员/用户”的显式安全映射表单。
  3. **确认执行与实时进度**：二次确认后发起异步迁移任务，前端通过 SSE/轮询展示分阶段进度（Snapshots -> Users -> Notes -> Tags -> Relations -> Attachments -> Verify），支持页面刷新后按 `jobId` 断点重连恢复状态，严禁重复点击触发并发写入。
  4. **完整性校验报告页**：结构化展示导入成功/跳过/失败计数、附件 SHA-256 校验通过率、已无损保留的未知扩展字段清单（可展开查看或导出 JSON 校验报告）、失败项明细与回滚状态确认。
  5. **一键端到端冒烟跳转**：提供直达“查看已迁移笔记”、“检查附件库”快捷入口。
- **核心风险与缓解**：
  - **大文件上传超时与内存溢出**：旧库+附件可能达数百 MB~数 GB，前端严禁一次性 `arrayBuffer()` 读入内存，应采用**分片上传（Chunked Upload）+ SHA-256 校验**或支持服务端本地安全目录只读挂载路径模式。
  - **长任务中途断网/关页**：依赖后端持久化迁移任务状态机，前端持久化当前 `jobId` 于 `sessionStorage` 并在重进页面时自动接管进度视图。
  - **当前现实缺口**：`old/mymemos` 源码目录内**无真实 `.db`/`.sqlite` 数据文件**，前端迁移向导在开发与验收期需依托后端/QA 构造的多版本合成夹具及用户后续提供的脱敏真库完成联调。

### 5.4 多设备同步状态与冲突提示体验
- **同步状态可见性**：
  - 顶栏/侧栏常驻轻量同步状态胶囊：**已同步（绿色） / 同步中（旋转） / 离线只读或待同步（琥珀色） / 存在冲突需处理（红色）**，悬停/点击显示最近同步时间、SSE 连接状态与手动“立即刷新”按钮。
- **乐观锁冲突检测与解决体验**：
  - 每次编辑保存携带文档版本号 `expectedVersion`（或 `ETag` / `If-Match`）。当设备 A 提交时远端已被设备 B 更新（HTTP `409 Conflict`），**严禁静默覆盖**。
  - 弹出**冲突解决对话框**：并排对比（移动端上下切换）“本机未提交版本”与“服务器最新版本”（高亮变更行/时间/设备信息），提供三个安全选项：
    1. **采用服务器版本**（放弃本地修改）
    2. **强制保留本地版本覆盖**（显式二次确认）
    3. **保留双方（将本地版本另存为新笔记/副本导图）**（默认推荐最安全选项）
- **参考 `chouchou` 的正向经验**：
  - 借鉴 `AuthContext.privateSessionSignal` 机制：登出/切换账号时同步中止全部在途请求并清空客户端内存缓存，防止跨账号私有数据短暂串显。
  - 离线草稿落盘策略可配置（Web 浏览器默认仅在当前登录态做临时未提交保护，登出即彻底清空 `localStorage` / `IndexedDB`）。

### 5.5 基于 `mokkinote/app.png` 的 Favicon / PWA / UI 品牌集成
- **资产核验结果**：已实测 `mokkinote/app.png` 为 **`1254 × 1254` PNG，32bpp ARGB 透明底，707,927 字节**，分辨率充足且为正方形透明底，完全满足全套派生图标生成需求。
- **派生资产清单（Phase 3 工程化生成，严禁直接拿 700KB 原图当 Favicon）**：
  - `favicon.ico`（内嵌 16×16、32×32、48×48 多尺寸）
  - `favicon-32x32.png`、`favicon-16x16.png`
  - `apple-touch-icon.png`（180×180，建议为 iOS 圆角图标自动衬一层品牌底色避免透明底在深色桌面变黑）
  - `pwa-192x192.png`、`pwa-512x512.png`（标准透明图标）
  - `pwa-maskable-512x512.png`（预留 10%~20% 安全边距 + 实心品牌底色，适配 Android 自适应图标裁切）
  - UI 侧栏/登录页/关于页 Logo：`logo-64.webp` / `logo-128.webp`（大幅压缩首屏加载体积）
- **PWA 与移动端体验细节**：
  - `site.webmanifest` 统一品牌名 `MokkiNote` / `默栖`，`display: "standalone"`，配合动态 `<meta name="theme-color">` 与多套主题联动。
  - 吸收 `chouchou` 的 `viewport-fit=cover` 与动态安全区适配（`env(safe-area-inset-*)`），注意修正 `index.html` 中旧版的 `user-scalable=no`（违反 WCAG 无障碍缩放规范，建议移除 `user-scalable=no`）。
  - 注意安全边界：若启用 PWA Service Worker，**严禁缓存任何私有 API 响应与受加密保护的附件内容**，仅缓存静态 JS/CSS/字体/图标外壳。

---

## 6. 待用户确认的关键前端决策项（Phase 1 出口清单）

以下事项涉及功能取舍或产品边界，需在进入 Phase 2 设计前经用户明确拍板：

1. **旧功能取舍确认（严格遵守“未经批准不得删除”）**：
   - `old/chouchou` 新增的 **加密账本（`/ledger`）**、**念念多模态 AI 日记（`/niannian`）**、**私人自定义背景与 2 套材质主题（高斯模糊/液态玻璃）**，以及 `old/mymemos` 的 **AI 写作助手侧边栏**、**语音 AI 转写**、**Leaflet 地理位置地图**、**OAuth/SSO**、**Explore 广场/多用户通知**，哪些需纳入 MokkiNote 首版、哪些延后、哪些明确放弃？
2. **自定义 JS 注入（`additionalScript`）处理**：是否批准移除存在存储型 XSS 风险的任意自定义 `<script>` 注入功能？
3. **Windows 桌面薄壳（`old/chouchou/desktop`）处理**：首阶段聚焦 Web（含响应式移动端与 PWA）并预留多端 API，是否确认不沿用原 C#/WPF 在线外壳？
4. **思维导图首版边界**：首版是否聚焦“标准层级思维导图（中心主题 + 多级分支 + 逻辑/均衡布局 + 拖拽折叠缩放 + 关联笔记 + 导出 PNG/SVG/MD/JSON）”，暂不包含复杂甘特图/自由拓扑流程图/多人实时光标协同？
5. **真实 `mymemos` 数据库样例**：当前 `old/mymemos` 仅含源码而无真实 `.db` 文件，后续开发与验收期是否可提供一份脱敏真实库（及附件样本）用于 Web 迁移向导端到端实测？
