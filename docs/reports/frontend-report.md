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


---

## 7. Phase 2 前端技术架构与模块详细设计（v1.0 Draft）

> **阶段依据**：基于用户书面批准的 `DECISIONS.md`（DEC-009 Q1–Q8）、`PROJECT_SPEC.md` v0.2、`MIGRATION_SPEC.md` v0.1、`SECURITY.md` v0.1 及 `ui-ux-report.md` 品牌与视觉规范编写。本章节作为 Phase 3 跨角色契约评审与 Phase 4 编码落地的直接前端技术蓝图。

### 7.1 独立前端技术栈、本地工具链实测与工程目录规范

#### 7.1.1 技术栈选型与本机工具链实测
- **本机只读实测结果**（2026-11-22）：
  - `node`: `v26.13.1`
  - `npm`: `11.20.0`（本机可直接运行）
  - `pnpm`: 本机未全局安装（`CommandNotFoundException`）；需在 Phase 3 与 `@architect` 统一确认采用 `npm`（零环境依赖，开箱即用）或通过 `corepack enable` 固定 `pnpm` 版本。
  - `python`: `3.15.2`
- **前端核心技术栈（100% 独立新建，不复制旧项目代码）**：
  - **运行时与构建**：React 19 + TypeScript 5.8+（`strict: true`、`noUncheckedIndexedAccess: true`）+ Vite 6+
  - **样式与组件基座**：Tailwind CSS v4（CSS-first `@theme` 对接 OKLCH Design Token）+ Radix UI Primitives（无障碍 Dialog/Sheet/Popover/Dropdown/Tooltip/Tabs/Switch）+ Lucide React 图标
  - **代码编辑器**：CodeMirror 6（`@codemirror/state`, `@codemirror/view`, `@codemirror/lang-markdown`, `@codemirror/language-data`, `@codemirror/commands`, `@codemirror/autocomplete`, `@codemirror/search`）
  - **Markdown 渲染与安全清洗**：`unified` + `remark-parse` + `remark-gfm` + `remark-math` + `remark-breaks` + `remark-rehype` + `rehype-sanitize` + `rehype-katex` + `rehype-slug` + `shiki` 或 `highlight.js` + `mermaid`（`securityLevel: 'strict'`）
  - **状态与通信**：TanStack React Query v5（服务端权威数据缓存）+ Zustand v5（轻量客户端 UI/同步状态）+ `openapi-typescript` & `openapi-fetch`（统一 REST `/api/v1` 强类型 SDK）
  - **路由与国际化**：React Router v7（Data Router，支持 `useBlocker` 离开拦截）+ `i18next` / `react-i18next`（`zh-Hans` / `en`）
  - **质量与测试**：Biome（Lint/Format）+ Vitest + React Testing Library + MSW（Mock Service Worker，API 契约测试）+ Playwright（三端响应式与 E2E）

#### 7.1.2 独立前端工程目录规范（`mokkinote/web/`）
```text
mokkinote/web/
├── index.html                      # 入口 HTML（viewport-fit=cover，无 user-scalable=no，含防 FOUC 内联引导脚本）
├── package.json
├── vite.config.ts
├── tsconfig.json
├── biome.json
├── scripts/
│   └── generate-brand-assets.mjs   # 基于 ../../app.png 只读生成全套 Favicon / Apple Touch / PWA 图标
├── public/
│   ├── site.webmanifest            # PWA 清单（MokkiNote / 默栖）
│   └── brand/                      # 脚本衍生的全套图标资产（源 app.png 永不修改）
└── src/
    ├── main.tsx                    # 入口、早期主题/语言初始化、ErrorBoundary、Providers
    ├── app/
    │   ├── router.tsx              # 路由树与守卫（RequireSetup / RequireAuth / RequireGuest）
    │   ├── layouts/                # AppShell（桌面可展开导航 + 平板窄轨 + 手机 Bottom Tab Bar）
    │   └── providers/              # QueryProvider / AuthProvider / ThemeProvider / SyncProvider
    ├── api/
    │   ├── schema.d.ts             # openapi-typescript 从 docs/openapi.yaml 自动生成（严禁手改）
    │   ├── client.ts               # openapi-fetch 实例 + 统一鉴权/刷新/幂等/409/2FA 拦截器
    │   ├── auth-token.ts           # 内存 Access Token + BroadcastChannel 跨标签刷新同步
    │   └── sse.ts                  # 带 Bearer Header 的 Fetch-SSE 客户端（指数退避 + AbortSignal）
    ├── styles/
    │   ├── index.css               # Tailwind v4 入口 + L0–L3 玻璃材质类 + 无障碍降级媒体查询
    │   └── tokens/                 # 默栖默认 OKLCH 色板 + 6 套 mymemos 兼容色板（均含浅/深双映射）
    ├── locales/
    │   ├── index.ts                # i18next 初始化 + 强类型 key 推导
    │   ├── zh-Hans.json
    │   └── en.json
    ├── lib/
    │   ├── timezone.ts             # 实例级 IANA 时区自然日边界与格式化工具
    │   ├── session-signal.ts       # privateSessionSignal 全局私密会话中止控制器
    │   ├── diff.ts                 # 冲突对比文本/树形 Diff 工具
    │   └── sha256.ts               # Web Crypto 流式分片 SHA-256 工具
    ├── components/
    │   ├── ui/                     # 统一基础组件（GlassCard, Button, OtpInput, TagChip, SyncPill 等）
    │   └── feedback/               # EmptyState / ErrorBoundary / ConflictModalHost / SetupBanner
    ├── features/
    │   ├── setup/                  # 首次管理员初始化向导（Setup Token + 恢复密钥强制确认）
    │   ├── auth/                   # 登录、TOTP 2FA 两步验证、恢复码管理、会话/PAT 管理
    │   ├── notes/                  # 笔记流、详情页、评论树、双链引用、反应、分享链接与 PNG 分享图
    │   ├── editor/                 # CodeMirror 6 源码 + 实时分栏预览 Markdown 编辑器
    │   ├── mindmap/                # 传统层级思维导图（权威 Tree Schema + 渲染适配层 + 移动端大纲）
    │   ├── attachments/            # 附件媒体库、录音组件、灯箱缩放、加密状态微标、未使用清理
    │   ├── tags/                   # 多级标签树、配色与防窥模糊（blurContent）管理
    │   ├── calendar/               # 实例时区月/年活动热力图与按日补记
    │   ├── sync/                   # 多设备同步引擎（sync_seq + SSE + 409 Conflict 三选一解决弹窗）
    │   ├── migration/              # Web 端 mymemos 5 步可视化迁移向导与完整性报告页
    │   └── settings/               # 个人偏好（外观×材质×色板）、账号安全、系统与附件加密开关
    └── sw.ts                       # 保守策略 Service Worker（严格禁止缓存私有 API 与附件）
```

#### 7.1.3 状态管理与缓存分层规范
| 层级 | 载体 | 职责范围 | 持久化与登出清理策略 |
| :--- | :--- | :--- | :--- |
| **L1 服务端权威缓存** | TanStack Query v5 | 笔记、评论、思维导图、标签、附件列表、设置、用户信息、同步游标 | 仅驻留内存；**登出或切号时同步 `cancelQueries()` + `clear()`** |
| **L2 客户端全局状态** | Zustand v5 | 认证态与 `privateSessionSignal`、同步状态胶囊、全局冲突队列、导航展开态、主题三维偏好 | 仅“主题三维偏好/语言/导航折叠态”写 `localStorage`（非敏感）；所有业务态随登出同步 `reset()` |
| **L3 路由与临时草稿** | URL SearchParams + 受控 `sessionStorage` | 筛选/搜索/标签条件（URL 可分享回退）；编辑中未提交文本草稿与迁移 `jobId`（`sessionStorage` 按 `userId` 命名空间隔离） | **登出时强制清空所有草稿与 `jobId`；严禁将密码、恢复密钥、Setup Token、2FA 密钥写入任何 Web Storage** |

#### 7.1.4 统一 REST `/api/v1` TypeScript SDK 与拦截器设计
- **单一事实来源**：由 `@backend` 维护 `mokkinote/docs/openapi.yaml`，前端通过 `npm run api:gen` 调用 `openapi-typescript` 生成 `src/api/schema.d.ts`，结合 `openapi-fetch` 实现编译期零漂移校验。
- **统一客户端中间件栈**：
  1. **私密会话守卫**：除公开端点（`/api/v1/system/status`、`/api/v1/auth/login`、`/api/v1/setup/*`、`/api/v1/shares/:token`）外，请求自动绑定 `AbortSignal.any([requestSignal, getPrivateSessionSignal()])`，并强制 `cache: "no-store"`、`credentials: "include"`。
  2. **Access Token 管理与单飞刷新**：Access Token **优先驻留内存**（配合 `HttpOnly; SameSite=Lax/Strict` Refresh Cookie 在刷新页面后静默换取新 Access Token，**彻底消除旧版将 Access Token 存入 `localStorage` 的 XSS 窃取面**）；跨标签通过 `BroadcastChannel("mokki_auth_sync")` 同步刷新结果与登出广播；请求前 30s 预刷新 + 401 单飞去重重试一次。
  3. **写操作安全头注入**：`POST`/`PUT`/`PATCH` 自动附加 `Idempotency-Key`（由调用方或操作实例生成）；受版本控制实体更新自动附加 `If-Match: "<expectedRevision>"`。
  4. **统一错误语义解构**：将后端统一错误信封映射为强类型 `ApiError`（特别识别 `409 CONFLICT` 携带的 `server_snapshot`、`412/428 TWO_FACTOR_REQUIRED` 携带的 `challenge_token`、`429 RATE_LIMITED` 携带的 `retry_after_seconds`）。

#### 7.1.5 `privateSessionSignal` 登出强中断与内存清理机制
吸收并强化 `old/chouchou` 的 `privateSessionSignal` 设计，封装于 `src/lib/session-signal.ts`：
1. **同步先斩后奏**：当用户点击登出、检测到 401 刷新彻底失败、或 `BroadcastChannel` 收到另一标签页登出事件时，**在发起 `POST /api/v1/auth/logout` 首个 `await` 之前**，立即同步执行：
   - `privateSessionController.abort(new DOMException("Session invalidated", "AbortError"))`（瞬时中止所有在途 API、分片上传、SSE 连接、预览图 Blob 拉取）。
   - `queryClient.cancelQueries()` & `queryClient.clear()`。
   - 重置所有业务 Zustand Store（含同步引擎、冲突队列、编辑器状态、迁移向导状态）。
   - 清理全部 `sessionStorage` 临时草稿与 `activeBlobUrlRegistry.revokeAll()`（防止加密附件解密后的 `blob:` URL 残留在内存中）。
   - 通知 Service Worker 清空任何运行时非外壳缓存。
2. **UI 零闪现卸载**：受保护私有页面容器订阅 `privateSessionSignal.aborted`，中止瞬间同步卸载子树并跳回 `/auth`，杜绝登出网络延迟期间私有内容滞留屏幕。

#### 7.1.6 主题三维正交引擎与双语 i18n
- **主题三维状态模型**（完全对齐 `@ui-ux` 方案与 DEC-009 Q8）：
  - `appearance`: `"system" | "light" | "dark"`
  - `material`: `"glass" | "solid"`（默认 `"glass"`；命中 `@media (prefers-reduced-transparency: reduce), (prefers-contrast: more), (forced-colors: active)` 时 CSS 自动强制降级为高对比 `solid`）
  - `palette`: `"mokki" | "ocean" | "forest" | "sakura" | "sunset" | "lavender" | "midnight"`（默认 `"mokki"` 灰绿嫩芽 `#5F745B` + 暖桃书签 `#D68D78`，且全部 7 套色板均提供完整浅/深双映射）
  - HTML 根属性：`<html data-appearance="light|dark" data-material="glass|solid" data-palette="mokki|...">`，动态同步 `colorScheme`、`<meta name="theme-color">` 以及代码块语法高亮主题（**彻底修复旧版 `CodeBlock.tsx` 漏判 `midnight` 暗色主题的 Bug**）。
- **双语 i18n（`zh-Hans` / `en`）**：
  - 首版保证 `zh-Hans` 与 `en` 100% 键对齐（CI 增加脚本断言双语 Key 集合完全相等且无空值）。
  - 通过 TypeScript 递归键类型提供 `t("editor.toolbar.table")` 编译期校验；日期、日历与热力图统一经过 `lib/timezone.ts` 按服务端实例 IANA 时区渲染。

---

### 7.2 Markdown 编辑器详细技术设计

#### 7.2.1 CodeMirror 6 扩展清单与架构分层
编辑器拆分为三层：`EditorController`（受控内容、版本与自动保存草稿）→ `CodeMirrorSurface`（CM6 源码视图与扩展）→ `MarkdownPreviewPane`（统一 `remark/rehype` 实时预览）。

| 扩展模块 | 技术实现 | 核心行为 |
| :--- | :--- | :--- |
| 语法与语言 | `@codemirror/lang-markdown` + `@codemirror/language-data` | GFM 语法高亮、围栏代码块多语言内嵌高亮、绑定 OKLCH CSS 变量 |
| 历史与基础编辑 | `history()`、`drawSelection()`、`bracketMatching()`、`closeBrackets()`（IME 时禁用） | 精细 Undo/Redo 栈、多光标、括弧高亮 |
| 快捷键映射 | `keymap.of([...])` | `Mod-b` 粗体、`Mod-i` 斜体、`Mod-k` 链接、`Mod-e` 行内代码、`Mod-Shift-x` 删除线、`Mod-Enter` 保存、`Mod-s` 立即保存、`Mod-/` 切换预览模式 |
| 斜杠命令 | `@codemirror/autocomplete` 自定义 `CompletionSource` | 行首或空格后输入 `/` 触发：`/h1`~`/h3`、`/todo`、`/code`、`/table`（呼出可视化行列选择器）、`/quote`、`/hr`、`/image`、`/file` |
| `#tag` 自动补全 | 自定义 `CompletionSource` | 输入 `#` 检索已缓存多级标签树（模糊匹配），选中自动补全并后置空格 |
| `[[` 双链补全 | 自定义异步 `CompletionSource` | 输入 `[[` 防抖 200ms 检索笔记标题/摘要，选中插入内部引用语法并建立 `note_links` |
| 列表与表格辅助 | 自定义 `keymap` 扩展 | 回车自动延续 `- ` / `1. ` / `- [ ] `；空列表项回车清除前缀；`Tab`/`Shift-Tab` 调整列表缩进或在 GFM 表格单元格间跳转 |
| URL 粘贴包裹 | `EditorView.domEventHandlers({ paste })` | 选中非 URL 文本时粘贴合法 `http(s)://` 自动转为 `[selected](url)` |
| 附件拖拽/粘贴占位与重试 | `StateField<Map<uploadId, Decoration>>` + `WidgetType` | 见下方原子占位状态机 |

#### 7.2.2 粘贴/拖拽附件上传占位与失败重试状态机
为避免旧版“上传期间用户继续打字导致替换错位”的问题，采用 CM6 `RangeSet / Decoration` 跟踪占位区间：
1. 用户粘贴图片或拖入文件（支持多文件，单文件校验大小与 MIME），生成前端 `uploadId = crypto.randomUUID()`，在光标处插入唯一占位文本 `<!-- mokki-upload:${uploadId} -->` 并挂载内联上传进度 Widget（显示文件名、进度百分比与取消按钮）。
2. 调用 `POST /api/v1/attachments`（`multipart/form-data`，绑定 `privateSessionSignal`）。
3. **成功**：通过 `StateField` 实时映射后的最新文档区间 `[from, to]`，派发单个 CM6 `Transaction` 原子替换为 `![filename](mokki-attachment://<attachment_uid>)`（非图片文件替换为 `[filename](mokki-attachment://<attachment_uid>)`），同时将 `attachment_uid` 写入当前笔记的附件关联列表。
4. **失败**：区间保留并切换为红色内联失败 Widget，提供**“重试”**（复用内存 `File` 引用重新上传）与**“移除占位”**按钮；若文档存在未完成/失败占位，点击保存时友好提示并阻断提交，防止脏占位符入库。

#### 7.2.3 实时分栏预览与双向行号同步算法
- **渲染管线**（预览区与阅读区 100% 共用同一套 `MarkdownRenderer` 组件）：
  ```text
  Markdown 源码
    → remark-parse
    → remark-disable-setext
    → remark-gfm + remark-math + remark-breaks
    → remark-mokki-tag（忽略链接与代码块内 #tag）
    → remark-mokki-wikilink（解析 [[note_uid|label]]）
    → remark-source-line（给每个块级 AST 节点写入 hProperties: { "data-line-start", "data-line-end" }）
    → remark-rehype（allowDangerousHtml: false；仅针对受控安全标签白名单做扩展，禁用任意 raw HTML）
    → rehype-sanitize(MOKKI_STRICT_SCHEMA)
    → rehype-slug + rehype-katex({ throwOnError: false, strict: false })
    → React 组件映射（CodeBlock / MermaidBlock / Table / TaskCheckbox / AuthenticatedMediaImg）
  ```
- **双向滚动同步算法**：
  1. **源码 → 预览**：监听 CM6 `scrollDOM.scrollTop`（经 `requestAnimationFrame` 节流），调用 `view.lineBlockAtHeight(scrollTop)` 得到当前顶行号 $L$（精确到浮点行占比 $L + f$）。在预览容器中预先采集所有 `[data-line-start]` 元素的有序数组 `anchors = [{ line, top, bottom }]`。使用二分查找定位包围 $L$ 的相邻锚点 $(l_a, y_a)$ 与 $(l_b, y_b)$，线性插值计算目标位置：
     $$y_{\text{target}} = y_a + \frac{L - l_a}{l_b - l_a} \cdot (y_b - y_a)$$
     调用 `previewEl.scrollTo({ top: y_target, behavior: "auto" })`。
  2. **预览 → 源码**：同理反查 `previewEl.scrollTop` 所在锚点区间并映射到 CM6 行号像素高度。
  3. **防递归抖动与异步高度校正**：维护 `activeScrollDriver: "editor" | "preview" | null` 与 120ms 定时器锁；预览区内通过 `ResizeObserver` 监听图片加载与 Mermaid SVG 渲染完成，自动标记 `anchorsDirty = true` 并在下次滚动前重建锚点表。
  4. **大文档性能保护**：源码更新到预览默认防抖 120ms；当文档长度超过 25,000 字符时动态提至 280ms 并使用 React `useDeferredValue`，确保输入帧率稳定 ≥ 60fps。

#### 7.2.4 中文 IME 组合输入保护与移动端 `visualViewport` 吸底工具条
- **IME 强保护**：
  - 所有斜杠命令、标签补全、智能列表回车、快捷键拦截均统一检查 `view.composing || isComposingRef.current`。
  - 针对 macOS Safari / iOS WebKit 在 `compositionend` 同事件循环中紧跟触发 `Enter` 导致误提交或误插换行的经典 Bug，在 `compositionend` 后设置 `justEndedComposition` 标志维持 1 帧（`requestAnimationFrame` 清除），期间放行默认行为不触发自定义 Enter 拦截。
- **移动端适配（`<640px`）**：
  - 顶部双 Tab 切换“编辑 / 预览”，避免窄屏硬分栏。
  - 监听 `window.visualViewport` 的 `resize` 与 `scroll` 事件，计算软键盘占位：
    `offset = Math.max(0, window.innerHeight - visualViewport.height - visualViewport.offsetTop)`，写入编辑器容器变量 `--editor-kb-offset`，将可横向滑动的 44px 触控格式工具条（标题/粗体/清单/代码/表格/图片/录音/收起键盘）精准吸附于软键盘顶缘。
  - 工具条所有按钮在 `onPointerDown` 调用 `e.preventDefault()` 并在 `onClick` 派发 CM6 命令，确保点击加粗/插图时**不丢失编辑器焦点、不引起软键盘反复弹出收起**。

#### 7.2.5 严格 XSS 防护边界
- `MOKKI_STRICT_SCHEMA` 仅允许标准 Markdown 语义标签、`data-line-start/end`、`data-tag`、`data-note-link` 及 KaTeX 所需 `className`；严禁 `script`、`style`、`iframe`（除受控外链显式白名单外首期默认禁止）、`object`、`embed`、`form`、`on*` 事件属性与 `javascript:` / `vbscript:` / `data:text/html` URL。
- `MermaidBlock` 强制初始化 `mermaid.initialize({ startOnLoad: false, securityLevel: "strict", htmlLabels: false })`，输出 SVG 经严格 DOM 清洗后再挂载。
- **遵循 DEC-009 Q2**：彻底移除旧版 `additionalScript` 任意 JS 注入能力。

---

### 7.3 传统层级思维导图详细技术设计

#### 7.3.1 权威 Mindmap Tree JSON Schema v1（与渲染库解耦）
思维导图作为 MokkiNote 独立一等文档类型持久化在 `mindmaps` 表中，客户端与服务端严格遵循以下版本化契约：

```typescript
export type MindmapLayoutType =
  | "mindmap_balanced" // XMind 经典左右均衡导图（默认）
  | "logic_right"      // 向右逻辑结构图
  | "logic_left"       // 向左逻辑结构图
  | "org_down";        // 向下组织架构图

export interface MindmapNodeStyle {
  shape?: "rounded" | "pill" | "underline" | "rectangle";
  fill?: string;       // 语义色 Token 名（如 "sage" | "peach" | "ocean"）或合法 #RRGGBB
  stroke?: string;
  textColor?: string;
  fontSize?: "sm" | "md" | "lg" | "xl";
  bold?: boolean;
  italic?: boolean;
}

export interface MindmapNode {
  /** 稳定节点主键（UUIDv7，创建后跨拖拽/重排永不改变，供双链与 Diff 锚定） */
  nodeId: string;
  /** 节点标题纯文本（严禁 HTML，1..2000 字符） */
  text: string;
  /** 可选节点备注（纯文本/轻量 Markdown，上限 10000 字符） */
  note?: string;
  /** 是否折叠子节点（根节点固定 false） */
  collapsed: boolean;
  /** 节点视觉样式覆盖（可选，未设则继承当前主题层级样式） */
  style?: MindmapNodeStyle;
  /** 关联的 MokkiNote 笔记 UID 列表（去重，最多 50 个/节点） */
  linkedNoteIds: string[];
  /** 有序子节点列表 */
  children: MindmapNode[];
}

export interface MindmapDocumentV1 {
  schemaVersion: 1;
  layout: MindmapLayoutType;
  /** 仅文档级默认配色覆盖，空则跟随全局主题 */
  paletteOverride?: string;
  /** 严格单一根节点 */
  root: MindmapNode;
}
```

- **客户端与服务端双重结构护栏**（`validateMindmapDocument(doc)`）：
  1. `schemaVersion === 1`，`layout` 属于白名单枚举。
  2. **无环路与唯一性校验**：深度优先遍历全树，使用 `Set<string>` 校验 `nodeId` 全局唯一且无引用环路；根节点 `collapsed` 必须为 `false`。
  3. **硬容量护栏**：最大树深度 `MAX_DEPTH = 32`、单导图总节点数 `MAX_NODES = 2000`、单节点 `text.length <= 2000`、`note.length <= 10000`、序列化 UTF-8 JSON 体积 `<= 2 MiB`。超限时前端提前禁用新增并清晰提示，服务端同步拒收（`422 Unprocessable Entity`）。
  4. **视口状态隔离**：画布缩放/平移坐标 `{ x, y, zoom }` 仅存本机 `sessionStorage`，**不写入 `MindmapDocumentV1`**，防止多设备仅拖动查看就触发无意义版本递增与同步冲突。

#### 7.3.2 渲染器对比决策与适配层接口设计

| 评估维度 | 候选 A：`simple-mind-map`（MIT） | 候选 B：自研 `d3-flextree` + SVG 连线 + React 节点层 |
| :--- | :--- | :--- |
| **XMind 传统层级体验** | 开箱具备均衡导图/逻辑图/组织图、拖拽重排、折叠、小地图 | 需自研拖拽热区判定、连线贝塞尔路径与缩放平移 |
| **主题与磨砂玻璃融合度** | 内部自带 SVG 渲染与主题系统，深度融合 OKLCH CSS 变量和无障碍降级需二次覆盖 | **极佳**：直接复用 Tailwind/OKLCH Token 与 Radix 浮层，浅/深/高对比无损切换 |
| **节点关联笔记与扩展交互** | 节点内嵌 React 关联笔记徽章/悬浮卡片较别扭，依赖事件桥接 | **极佳**：节点可原生渲染关联计数徽章、焦点轮廓、IME 安全编辑框 |
| **包体与可控性** | 核心+插件体积较大（压缩前 >500KB），第三方大包升级与 React 19 生命周期桥接有维护风险 | **轻量可控**（`d3-flextree` 仅数 KB + `d3-zoom` 或自定义 pointer 矩阵），无黑盒 Bug |
| **500~1000 节点性能** | 成熟，但全量重绘偶发卡顿 | 采用视口裁剪（Viewport Culling）+ React.memo 按 `nodeId` 局部更新，1000 节点拖拽/缩放稳定 60fps |
| **开发工期风险** | 初期快，后期定制与移动端修 Bug 慢 | 初期需投入约 4~5 天完成核心画布/拖拽/导出，后期完全可控 |

- **Phase 2 技术结论**：
  - **推荐首期采用候选 B（`d3-flextree` 变宽树布局算法 + SVG 贝塞尔连线 + 视口裁剪节点层）** 作为默认引擎（更契合 MokkiNote 独立实现原则、磨砂玻璃 OKLCH 主题体系、稳定 `nodeId` 与笔记双链交互及 0 黑盒依赖风险）；若在 Phase 4 首周原型压测中发现特定交互工期超预期，因已封装统一引擎接口 `IMindmapEngine`，可零成本切换为 `simple-mind-map` 适配实现，**持久化 JSON Schema 与后端 API 零改动**。
- **渲染器解耦接口 `IMindmapEngine`**：
  ```typescript
  export interface IMindmapEngine {
    mount(container: HTMLElement, options: MindmapMountOptions): void;
    setDocument(doc: MindmapDocumentV1, selection?: string): void;
    setLayout(layout: MindmapLayoutType): void;
    selectNode(nodeId: string | null): void;
    startInlineEdit(nodeId: string): void;
    zoomIn(): void;
    zoomOut(): void;
    zoomToFit(): void;
    centerOnNode(nodeId: string): void;
    exportToSVG(): Promise<string>;
    exportToPNG(scale?: number): Promise<Blob>;
    destroy(): void;
  }
  ```

#### 7.3.3 键盘快捷键、命令栈撤销重做与笔记双向关联
- **标准 XMind 快捷键矩阵**（非编辑态画布激活时生效）：
  - `Tab`：新建子节点并进入编辑 | `Enter`：新建同级兄弟节点（根节点按 `Enter` 新建子节点）
  - `F2` / `Space` / 双击：进入节点文本内联编辑（编辑态 `Enter` 确认，`Shift+Enter` 换行，`Esc` 取消并还原；全程遵守 IME 组合保护）
  - `Delete` / `Backspace`：删除选中节点及其子树（根节点不可删；删除多节点子树通过命令栈可一键撤销）
  - `ArrowUp/Down/Left/Right`：按拓扑空间方向切换选中节点
  - `Alt+ArrowUp` / `Alt+ArrowDown`：在同父级下上移/下移兄弟排序
  - `.` 或 `Mod+/`：折叠/展开当前节点分支
  - `Mod+z` / `Mod+Shift+z`（或 `Mod+y`）：撤销/重做
  - `Mod+0` / `Mod+=` / `Mod+-`：适配全图 / 放大 / 缩小
- **撤销/重做命令栈（`MindmapHistoryStack`）**：
  - 每次树操作（`ADD_CHILD`、`ADD_SIBLING`、`RENAME`、`UPDATE_NOTE`、`MOVE_SUBTREE`、`REORDER`、`DELETE_SUBTREE`、`TOGGLE_COLLAPSE`、`CHANGE_LAYOUT`、`LINK_NOTE`、`UNLINK_NOTE`）抽象为可逆不可变变换，最大保留 100 步历史；任意实质树变更标记 `isDirty = true`，触发 1.5s 防抖自动保存（`PUT /api/v1/mindmaps/:id` 携带 `If-Match` / `expected_revision`），同步维护未保存离开拦截（`useBlocker` + `beforeunload`）。
- **与普通笔记双向关联**：
  - 导图侧：选中节点点击“关联笔记”图标打开右侧抽屉（桌面 ≥1024px 侧栏 / 平板覆盖抽屉 / 手机 Bottom Sheet），支持搜索绑定多个笔记 UID；服务端同步维护规范化关系表 `mindmap_note_links(mindmap_id, node_id, note_id)`。
  - 优雅降级：若关联笔记已被归档或删除，关联卡片降级显示“已归档”/“笔记已删除”状态标签及一键解除绑定操作，绝不阻断导图加载。
  - 笔记侧：笔记详情页侧栏自动展示“引用本笔记的思维导图”反链列表，点击直达对应导图并自动展开路径居中高亮该 `nodeId`。

#### 7.3.4 手机端双模式与导出抽象接口
- **手机端（`<640px`）确定性体验**（与 `@ui-ux` 完全对齐）：
  - 默认进入**层级大纲树编辑模式**：与 `MindmapDocumentV1` 共用同一份内存树与历史栈，以可折叠缩进树展示节点，点击节点弹出底部确定性工具条（`+子节点` / `+同级` / `上移` / `下移` / `升级` / `降级` / `备注` / `关联笔记` / `删除`），彻底消除小屏拖拽误触。
  - 顶栏一键切换**画布缩放预览模式**：双指捏合缩放、单指平移、点击节点查看底部只读信息卡与关联笔记跳转，并支持“定位到大纲编辑”。
- **导出预留接口（`IMindmapExporter`）**：
  - `exportJSON(doc)`：规范化 `MindmapDocumentV1` 文本下载（`.mokkimap.json`）。
  - `exportMarkdownOutline(doc)`：根节点为 `# Title`，1~5 级分支可选输出 `##`~`######` 或缩进无序列表 `- Node`（附带节点备注引用块）。
  - `exportSVG(engine)`：序列化 SVG 并将当前计算后的 CSS 自定义属性值内联到 `<svg>` 根样式中，确保脱离浏览器打开仍保持正确配色与圆角。
  - `exportPNG(engine, dpr = 2)`：将内联后的纯安全 SVG（无外部跨域资源，防 Tainted Canvas）绘制到离屏 Canvas 输出高清 PNG Blob。

---

### 7.4 Web 端 `mymemos` 5 步迁移向导前端状态机

严格对齐 `MIGRATION_SPEC.md` 与 `SECURITY.md` S16（永不原地打开旧库、强制三件套快照复制与 SHA-256 校验）。

#### 7.4.1 前端有限状态机（FSM）
```text
[STEP 1: SOURCE_SELECT]
   ├── (客户端文件头探测: byte[18..19] == 2 且缺少 -wal) ──> [WAL_WARNING_MODAL]
   ├── (Web 分片上传模式) ──> [STEP 1B: CHUNK_UPLOADING] (4MB/片, 3路并发, SHA-256, 可取消/续传)
   └── (服务端本地只读路径模式) ──┐
                                 ▼
[STEP 2: PREFLIGHT_LOADING] ──> [STEP 2B: PREFLIGHT_REVIEW & MAPPING]
                                 │  (展示版本/统计/孤儿/缺失附件/未知字段/幂等指纹)
                                 │  (管理员配置: 旧用户映射策略 + 旧分享默认禁用开关)
                                 ▼ (显式二次确认 + Idempotency-Key)
[STEP 3: EXECUTING] <═══════(刷新/断网通过 sessionStorage jobId 自动重连)═══════╗
   │  (SSE 实时进度流 + 3s 轮询兜底: 7 阶段状态机)                                ║
   ├── (成功) ──> [STEP 4: INTEGRITY_REPORT] (恒等式对账 + SHA-256 徽章 + 导出 JSON/MD + 冒烟跳转)
   └── (失败) ──> [STEP 4_ERR: FAILED_ROLLED_BACK] (展示失败阶段、已回滚确认、无脏数据保证与日志摘要)
```

#### 7.4.2 关键前端工程设计要点
1. **客户端 SQLite WAL 文件头预检**：
   - 用户选择 `.db` 文件瞬间，前端仅读取前 32 字节（`const header = new Uint8Array(await dbFile.slice(0, 32).arrayBuffer())`）：
     - 校验前 16 字节魔数是否为 `"SQLite format 3\0"`，非合法 SQLite 文件当场拦截提示。
     - 检测 `header[18] === 2 || header[19] === 2`（WAL 日志模式标志）。若处于 WAL 模式且用户未同时放入匹配的 `-wal` 文件，强制弹出**高危警告弹窗**：说明“检测到数据库处于 WAL 模式，未同步提供 `-wal` 文件可能导致最近写入的笔记丢失”，提供“补充选择 `-wal`/`-shm`”主按钮，仅在勾选“我已确认原库已执行过 checkpoint 或自愿承担未落盘数据缺失风险”后方可继续。
2. **大文件分片上传引擎（`ChunkedUploader`）**：
   - 严禁将数百 MB 的 `.db` 或数 GB 的 `assets.zip` 整文件读入内存；按固定 `4 MiB` 分片（`file.slice(start, end)`），通过增量哈希或分片 `SubtleCrypto.digest("SHA-256", chunk)` 计算每片校验和并附带 `X-Chunk-Index`、`X-Chunk-SHA256`。
   - 并发度固定 ≤ 3，单片指数退避重试 3 次，支持基于已上传分片位图的断点续传；同时支持管理员切换至**服务端受限只读路径模式**（输入服务端允许白名单根目录下的子路径），覆盖超大附件库场景。
3. **Dry-Run 预览与显式安全映射表单（Step 2）**：
   - 展示只读预检结果：源库指纹、识别出的 `schemaVersion`（覆盖 `v0.22`~`v0.28.1` 及 `chouchou 0.28.5`）、核心实体计数、孤儿记录数、缺失磁盘附件列表、未知表/列/JSON 扩展归档清单、幂等重复导入检测提示（若曾导入同源库，明确提示默认 `skip-existing` 绝不覆盖现网已编辑内容）。
   - **安全映射表单**（遵循 DEC-009 Q7）：
     - 明确告知“旧会话、PAT、密码哈希与明文外部密钥一律不迁移，绝不覆盖当前管理员凭据”。
     - 单用户源库默认映射至当前已登录管理员（保留原创建者元数据）；多用户源库逐行选择“归集至当前管理员”或“创建锁定态受限用户”。
     - 旧 `memo_share` 链接默认勾选“**禁用态导入**”（防意外暴露历史私密分享），可由管理员显式取消勾选以保留有效链接。
4. **`jobId` 断网重连与完整性报告导出（Step 3 & 4）**：
   - 启动执行后立即写入 `sessionStorage.setItem("mokki:migration:active_job", jobId)`；进入 `/settings/migration` 页面时若检测到活跃 `jobId`（或后端 `GET /api/v1/migrations/jobs/active` 返回进行中任务），直接无缝接入进度监控视图，避免二次触发。
   - 完整性报告页强制渲染**计数恒等式看板**（`源总数 == 新导入 + 幂等跳过 + 孤儿隔离`）、**原件零修改 SHA-256 核验对比**、**附件校验通过率与缺失明细**、**未知扩展无损归档清单**，并提供纯客户端一键下载脱敏 `mokkinote-migration-report-<jobId>.json` 与 `.md` 文件。

---

### 7.5 多设备同步客户端与 `409 Conflict` 冲突解决模块

#### 7.5.1 `SyncEngine` 增量同步与断网对账流程
1. **同步状态模型**：`synced`（已同步）| `syncing`（同步中）| `offline`（离线只读/待恢复）| `conflict`（存在 N 项冲突待解决）| `error`（同步异常可手动重试），驱动顶栏/侧栏 `SyncStatusPill`。
2. **双通道协同（SSE 唤醒 + `sync_seq` 权威拉取）**：
   - 登录初始化完成时拉取当前服务端最新 `cursor = sync_seq`，开启 `GET /api/v1/sync/events` SSE 长连接（`fetch` + `ReadableStream`，携带 Bearer Token 与 `privateSessionSignal`，断线按 `1s -> 2s -> 4s -> ... -> 30s` 指数退避加抖动重连）。
   - SSE 仅作为**轻量变更通知信号**（含 `latest_seq` 与实体类型）；收到通知后经 200ms 合并防抖调用 `GET /api/v1/sync/changes?since={lastSyncSeq}&limit=200` 循环拉取直到 `has_more === false`。
   - 逐条应用变更事件：更新/插入实体缓存、处理软删除墓碑（`deleted_at != null` 时从活动列表移除并清理详情缓存），原子推进 `lastSyncSeq`。
   - **断网与后台恢复对账**：监听 `window.online` 与 `document.visibilitychange`（切回前台超过 10s）主动触发一次增量拉取；若服务端因日志保留窗口返回 `410 GONE`，清空本地游标并执行受控活跃查询全量重拉。
3. **编辑中实时预警**：若当前在编辑器或思维导图中打开了实体 `X`（本地基线版本 `vN` 且 `isDirty === true`），`SyncEngine` 收到 `X` 变为 `vN+1` 的远端变更时，**绝不强行覆盖编辑器内容**，而是弹出非阻断顶部横幅“其他设备已更新此文档（vN+1），保存时将进入对比合并”。

#### 7.5.2 乐观锁提交与 `409 Conflict` 三选一解决状态流
- **提交契约**：更新笔记（`PUT/PATCH /api/v1/notes/:id`）或思维导图（`PUT /api/v1/mindmaps/:id`）必带 `If-Match: "<baseRevision>"`（及请求体 `expected_revision`）与 `Idempotency-Key`。
- **命中 `HTTP 409 CONFLICT` 时**：
  - 后端返回 `{ code: "CONFLICT", details: { entity_type, entity_id, expected_revision, current_revision, server_snapshot, server_updated_at } }`。
  - 前端将该冲突推入 Zustand `conflictQueue` 并唤起 **冲突解决弹窗（`ConflictResolutionModal`）**：
    - **笔记冲突视图**：桌面端左右双栏行级 Diff（绿色新增/红色删除高亮），移动端顶部“本机版本 / 服务端版本 / 差异对比”三 Tab；展示双方的修改时间与版本号。
    - **思维导图冲突视图**：展示按 `nodeId` 对齐的结构化变更摘要（新增节点列表、修改文本节点对照、删除/移动节点提示），避免用户直面原始 JSON 墙。
  - **三选一安全决议**：
    1. **保留双方（另存本地为副本，推荐默认）**：先调用 `POST` 以新 ID 创建副本（标题/首行自动追加 `[冲突副本 YYYY-MM-DD HH:mm]`），副本落库成功后再将当前编辑器刷新为 `server_snapshot`（版本 `current_revision`）并移除冲突项。
    2. **采纳服务端版本**：确认后放弃本地未提交变更，编辑器重置为 `server_snapshot` 并同步 `baseRevision = current_revision`。
    3. **以本地版本覆盖服务端**：显式二次确认后，以 `If-Match: "<current_revision>"` 重试提交本地内容（若期间再次被第三方修改则再次进入 409 循环，永不静默丢数据）。

---

### 7.6 PWA、安全边界与 `app.png` 衍生图标构建流水线

#### 7.6.1 `mokkinote/app.png` 自动化衍生流水线规格
遵循 `DEC-002` 与 `@ui-ux` 裁切参数，在 `mokkinote/web/scripts/generate-brand-assets.mjs` 实现可重复、幂等、只读源图的构建脚本：
1. **源图完整性前置断言**：读取 `../../app.png` 前先计算其 SHA-256 并校验等于 `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A`；脚本仅以只读方式读取，绝不触碰原文件。
2. **主体包围盒紧致裁切与安全区映射**（基于实测非透明包围盒 `L=204, T=264, R=1048, B=1012`）：

| 目标产物（`web/public/brand/`） | 尺寸与格式 | 裁切与底色策略 | 用途 |
| :--- | :--- | :--- | :--- |
| `favicon-16x16.png`、`favicon-32x32.png` | 16×16 / 32×32 PNG | 紧致裁切包围盒（保留 ~7% 透明缓冲），Lanczos3 下采样 | 现代浏览器标签页 |
| `favicon.ico` | 多帧 ICO（16/32/48） | 同上紧致裁切，透明底 | 通用与旧浏览器兜底 |
| `logo-128.webp`、`logo-256.webp` | 128×128 / 256×256 WebP | 保留 ~10% 透明留白，无损/高质压缩 | 侧栏/登录/初始化/关于页 UI（**严禁 `rounded-full` 硬裁切**） |
| `apple-touch-icon.png` | 180×180 不透明 PNG | **暖奶霜实底 `#FAF7F4`**，主体缩放居中占 ~76%（~12% 留白） | iOS Safari 主屏幕图标 |
| `icon-192.png`、`icon-512.png` | 192×192 / 512×512 PNG | 透明底，主体占 ~80%，`purpose: "any"` | PWA 常规应用图标 |
| `icon-512-maskable.png` | 512×512 不透明 PNG | **暖奶霜实底 `#FAF7F4`**，主体严格居中于 **68% 安全圆内**，`purpose: "maskable"` | Android 自适应遮罩图标 |

#### 7.6.2 `index.html`、`site.webmanifest` 与无障碍视口
- `index.html`：
  - `<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover" />`（**移除旧版 `user-scalable=no`**，满足 WCAG 2.1 AA 200% 文本/页面缩放要求）。
  - 声明全套 `<link rel="icon">`、`<link rel="apple-touch-icon">`、`<link rel="manifest" href="/site.webmanifest">`，以及受主题引擎实时更新的 `<meta name="theme-color">`。
  - 内联极简防 FOUC 启动脚本（读取非敏感 `mokki:theme` 预设立即设置 `data-appearance` / `data-material` / `data-palette`，严禁内联任何用户数据）。
- `site.webmanifest`：`name: "MokkiNote · 默栖"`、`short_name: "MokkiNote"`、`display: "standalone"`、`start_url: "/"`、`scope: "/"`，同时声明 `any` 与 `maskable` 图标。

#### 7.6.3 PWA Service Worker 严苛安全红线（对应 `SECURITY.md` S11）
- 采用 Workbox `injectManifest` 显式编写 `src/sw.ts`，实行**“白名单静态外壳 + 黑名单私密零缓存”**：
  1. **允许缓存（Precache 仅限带内容哈希的构建产物）**：`/assets/*.js`、`/assets/*.css`、`/assets/*.woff2`、`/brand/*`。
  2. **绝对禁止缓存（强制 `NetworkOnly`，不经过任何 CacheStorage）**：
     - 所有 `/api/*` 请求（含认证、笔记、思维导图、同步、迁移接口）
     - 所有 `/attachments/*`、`/files/*`、`/shares/*`（尤其是开启静态加密后的附件与音视频 Range 流）
     - 所有携带 `Authorization` 请求头或响应含 `Cache-Control: no-store` / `private` 的请求
  3. **版本升级与登出清理**：新 SW 检测到更新时以非打扰 Toast 提示用户刷新；用户登出时主线程向 SW 发送 `postMessage({ type: "PURGE_RUNTIME" })` 清空全部非 precache 运行时缓存。

---

### 7.7 Phase 3 跨角色契约对齐清单

在 Phase 3 交叉评审阶段，前端需与 `@architect`、`@backend`、`@ui-ux`、`@qa` 逐项锁定的具体接口与规格边界如下：

| 对齐对象 | 需锁定的具体契约点 |
| :--- | :--- |
| **`@architect` & `@backend`** | 1. **包管理工具统一**：本机实测仅预装 `npm 11.20.0`（无全局 `pnpm`），确认 `mokkinote/web` 统一用 `npm` 还是 `corepack pnpm`。<br>2. **OpenAPI 权威文件位置与生成约定**：锁定 `mokkinote/docs/openapi.yaml` 作为 `openapi-typescript` 唯一输入，确认认证刷新 Cookie 路径（`Path=/api/v1/auth`）、CSRF 防护策略（`SameSite=Lax` + 自定义头 `X-Requested-With` 或 Double-Submit Cookie）。<br>3. **`409 Conflict` 统一错误信封结构**：确认 `details.current_revision`、`details.server_snapshot`、`details.server_updated_at` 精确字段名。<br>4. **Sync 增量协议**：锁定 `GET /api/v1/sync/events` SSE 事件载荷格式、`GET /api/v1/sync/changes?since=&limit=` 返回结构及 `410 GONE` 全量重置语义。<br>5. **Mindmap JSON Schema v1 校验边界**：对齐 `schemaVersion: 1`、`MAX_DEPTH=32`、`MAX_NODES=2000`、`2 MiB` 上限，以及 `PUT /api/v1/mindmaps/:id` 同步提取 `linkedNoteIds` 更新 `mindmap_note_links` 反向索引表。<br>6. **附件加密与 Range 播放**：确认内部引用协议（如 `mokki-attachment://<uid>` 或 `/api/v1/attachments/<uid>/content`）、加密附件图片/音视频加载方式（Cookie 鉴权直链 `<img/video src>` 支持 HTTP `206 Range`，避免把大视频读进 JS Blob 导致 OOM；若用 Header 鉴权则需确认短期受限媒体 Cookie 或 Range 方案）。<br>7. **Web 迁移向导契约**：锁定分片上传端点（`4 MiB` 分片 + `X-Chunk-SHA256`）、本地只读路径模式开关与白名单错误码、Dry-Run 响应 Schema、迁移进度 SSE/轮询契约及脱敏报告 JSON Schema。 |
| **`@ui-ux`** | 1. **三维主题根属性与 CSS 变量名完全一致**：锁定 `<html data-appearance data-material data-palette>` 与 `UI_DESIGN_SPEC.md` 中的精确 OKLCH Token 命名。<br>2. **衍生图标产出目录与尺寸参数**：锁定 `web/public/brand/` 文件名与 `apple-touch-icon` / `maskable` 底色 `#FAF7F4` 及 68% 安全区参数。<br>3. **编辑器与导图移动端交互细节**：锁定 `<640px` 底部 TabBar 与编辑器软键盘吸底工具条的显隐互斥规则（编辑器聚焦时隐藏全局 Bottom TabBar 释放视口）。 |
| **`@qa`** | 1. **稳定测试钩子规范**：约定所有核心交互元素（Setup Token 输入、2FA OTP 输入、编辑器工具栏、思维导图节点与大纲按钮、迁移向导 5 步按钮、冲突三选一按钮、同步胶囊）统一提供语义化 `aria-label` 与稳定 `data-testid`。<br>2. **性能与安全可测断言**：对齐 500~1000 节点导图帧率基准、SW 零私有缓存 Playwright 断言、登出后内存与 Storage 零残留断言。 |


---

## 8. Phase 3 跨角色交叉评审结论与前端侧对齐修订（v1.0 Cross-Reviewed）

> **评审对象**：`API_SPEC.md`（v1.0 Draft）、`UI_DESIGN_SPEC.md`（v1.0 Draft）、`ARCHITECTURE.md`（v1.0 Draft）、`TEST_PLAN.md`（v1.0 Draft）  
> **评审角色**：前端工程师（`@frontend`）  
> **总体结论**：**有条件通过（0 个架构级 Blocker）**。四份文档在核心技术选型、安全红线（S1–S17）、三维主题体系、Markdown/思维导图/迁移向导/多端同步模型上高度一致；发现若干细粒度命名、枚举与门禁命令偏差，已完成前端侧对齐修订并列出需其他文档收口的小项清单。

### 8.1 前端侧主动对齐修订清单（同步更新第 7 节实现基线）
基于跨文档交叉核查，前端工程在 Phase 4 实施时统一按以下**收敛后的单一真源口径**执行（取代第 7 节草案中的个别命名差异）：

1. **包管理器锁定为 `npm`**：对齐 `ARCHITECTURE.md` 与本机实测（`node v26.13.1`、`npm 11.20.0`，无全局 `pnpm`），`mokkinote/web` 统一使用 `npm` 与 `package-lock.json`（不强制依赖 `pnpm`）。
2. **衍生图标输出路径与安全区参数锁定**：
   - 输出目录由 `web/public/brand/` 统一对齐为 **`web/public/icons/`**（脚本可放 `assets/branding/` 并在 `web/package.json` 暴露 `npm run assets:icons`）。
   - PWA `icon-512-maskable.png` 安全区比例由 68% 精确对齐 `UI_DESIGN_SPEC.md` 的 **66%**（底色 `#FAF7F4`）。
3. **API 路径、查询参数与 JSON 命名 100% 对齐 `API_SPEC.md`**：
   - 所有 HTTP JSON 请求/响应字段统一 **`camelCase`**，查询参数统一 **`snake_case`**（同步拉取对齐为 `GET /api/v1/sync/changes?since_seq=&limit=`）。
   - 引导初始化端点对齐 `/api/v1/bootstrap/status` & `/api/v1/bootstrap/init`；公开分享端点对齐 `/api/v1/public/shares/{shareToken}`；迁移端点统一对齐 **`/api/v1/admin/migrations/jobs/...`**；思维导图更新动词对齐 **`PATCH /api/v1/mindmaps/{mindmapId}`**；节点 `text` 上限对齐 `<= 1000` 字符。
   - 2FA 两步验证状态码锁定 **`428 TWO_FACTOR_REQUIRED`** + `challengeToken`（5 分钟单用途），调用 `POST /api/v1/auth/2fa/verify`。
4. **流式媒体票据（`media-ticket`）前端安全消费策略**：
   - `<video>` / `<audio>` 需 HTTP `206 Range` 拖动播放时，临播放前调用 `POST /api/v1/attachments/{attachmentId}/media-ticket` 获取 120s 短期票据拼接至 `/api/v1/attachments/{attachmentId}/content?media_ticket=...`；页面全局强制 `<meta name="referrer" content="no-referrer" />` 防 Referer 泄漏；若长视频播放跨越 120s 后拖动触发 `401`，播放器捕获错误自动静默重签一次票据并恢复播放进度（`currentTime`）。
   - 加密态静态图片预览/灯箱优先走 `fetch(Bearer)` → `Blob` → `URL.createObjectURL`，并在组件卸载或 `privateSessionSignal.abort()` 瞬间全量 `revokeObjectURL`，避免媒体票据暴露在 DOM URL 中。
5. **前端路由与 `<html>` 属性对齐 `UI_DESIGN_SPEC.md`**：
   - 根元素同步维护 `data-appearance="light|dark"`、`data-material="glass|solid"`、`data-palette="mokki|forest|ocean|sakura|sunset|lavender|midnight"` 与 `class="dark"`。
   - 一级路由规范为：`/setup`、`/auth/signin`（`/auth` 重定向至 `/auth/signin`）、`/`（笔记流）、`/notes/:id`、`/mindmap`、`/mindmap/:id`、`/attachments`、`/archived`、`/settings`、`/shares/:token`。
   - 手机端（`<640px`）当 CodeMirror 编辑器聚焦或 `visualViewport` 检测到软键盘弹出（`kbOffset > 80px`）时，自动隐藏全局 Bottom Tab Bar（`data-keyboard-open="true"`），避免双底栏挤压 360px 视口。

### 8.2 发现的跨文档细粒度分歧（建议在 Phase 3 定稿前收口）

| 编号 | 涉及文档 | 发现的具体分歧 | 建议收口方案 |
| :--- | :--- | :--- | :--- |
| **CR-FE-01** | `API_SPEC.md` 内部（L62/L84 vs L331/L334） | 409 冲突错误详情字段在 L62/L84 为 `details.serverRevision`，在 L331/L334 写为 `details.currentRevision` | 统一锁定为 **`details.serverRevision`** 与 **`details.serverSnapshot`**（同时与 `ARCHITECTURE.md` 对齐） |
| **CR-FE-02** | `API_SPEC.md`（L268/L275）vs `UI_DESIGN_SPEC.md` / `frontend-report.md` | 思维导图 `layout` 枚举在 `API_SPEC.md` 示例为 `"right-balanced"`，前端方案为 `"mindmap_balanced" \| "logic_right" \| "logic_left" \| "org_down"`；`style` 示例为 `{color, shape}` | 在 `API_SPEC.md` 2.3 明确冻结 `layout` 枚举为 `"mindmap_balanced" \| "logic_right" \| "logic_left" \| "org_down"`，并补全 `style` 可选白名单字段 `{shape, fill, stroke, textColor, fontSize, bold, italic}` |
| **CR-FE-03** | `API_SPEC.md`（2.6 节） | 已有 `GET /api/v1/admin/migrations/jobs/{jobId}`，但缺少列表/活跃任务查询接口；若管理员换浏览器或清 `sessionStorage`，无法自动发现并接管运行中的迁移任务 | 建议补充 **`GET /api/v1/admin/migrations/jobs`**（支持 `?status=active` 或返回最近任务列表），供前端进入迁移页时自动恢复追踪 |
| **CR-FE-04** | `API_SPEC.md`（2.1 节 L154）vs `UI_DESIGN_SPEC.md`（5.6 A Step 3）& `TEST_PLAN.md`（`TC-SEC-S06-A`） | `POST /api/v1/bootstrap/init` 返回 `recoveryKeyFingerprint` 与 `recoveryKeyAcknowledgementRequired: true`，但未明确向导 Step 3 中恢复密钥的获取与确认接口（或服务端是否在控制台输出、前端如何校验用户已完成恢复密钥确认） | 提请 `@backend` / `@architect` 明确 Step 3 交互闭环：是 `init` 一次性返回受保护恢复密钥材料 + `POST /api/v1/bootstrap/acknowledge-recovery` 确认，还是由 CLI 展示指纹并在向导中输入指纹后四位核验 |
| **CR-FE-05** | `ARCHITECTURE.md`（L169–170）vs `UI_DESIGN_SPEC.md`（L372–377） | 衍生图标命名与安全区微差：`ARCHITECTURE.md` 写 `pwa-192x192.png`/`pwa-512x512.png`/`pwa-maskable-512x512.png`（68%）；`UI_DESIGN_SPEC.md` 写 `icon-192.png`/`icon-512.png`/`icon-512-maskable.png`（66%） | 建议统一为 `UI_DESIGN_SPEC.md` 规格：**`web/public/icons/` 下 `icon-192.png`、`icon-512.png`、`icon-512-maskable.png`（66% 安全区）** |
| **CR-FE-06** | `TEST_PLAN.md`（L69–71、L102、L118、L209、L229） | ① `GATE-06`~`GATE-08` 仍写 `pnpm run ...`（本机仅装 `npm`）；② `TC-SEC-S14-A` 写 `202/428`；③ `TC-SEC-06-MINDMAP-DEPTH` 写 `>50 层 / >5000 节点`；④ `TC-MM-03` 写 `PUT`；⑤ `TC-UI-04` 误写“小鸟头顶嫩芽” | 建议 `@qa` 同步更新为：`npm run ...`、`428`、`depth <= 32 / nodes <= 2000`、`PATCH /api/v1/mindmaps/{mindmapId}` 及“奶霜小猫与书本嫩芽” |
