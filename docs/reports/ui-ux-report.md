# MokkiNote（默栖）Phase 1 UI/UX 审计与设计系统初期方向报告

> **阶段**：Phase 1（只读审计与初期规划）  
> **角色**：UI/UX Designer（`@ui-ux`）  
> **调度**：`@coordinator`  
> **审计范围**：  
> - 正式品牌图标：`c:\Users\auzasr\Documents\Projects\MokkiNote Project\mokkinote\app.png`（只读分析，严禁修改）  
> - 只读参考前端：`old/mymemos/web`、`old/chouchou/web`  

---

## 1. 核查范围与执行方法

本报告所有关于旧项目的事实均直接来自对只读源码与资源的检查，未修改任何受保护目录或品牌原图文件。核心核查命令与文件依据如下：

| 核查对象 | 路径 / 命令 | 核查目的 |
| --- | --- | --- |
| 品牌原图分析 | PowerShell `System.Drawing.Bitmap` 采样 `mokkinote/app.png` + 视觉读图 | 验证尺寸、像素格式、透明通道、主体包围盒留白与精准色值 |
| 旧项目前端清单 | `Get-ChildItem` 对比 `old/mymemos/web/src`（395 文件）与 `old/chouchou/web/src`（396 文件）（排除 `types/proto/`） | 识别页面、布局、主题、组件及语言包差异 |
| Git 提交历史 | `git -C old/mymemos log -n 20`、`git -C old/chouchou log -n 20`、`git show --stat c7f040f8` | 追溯定制提交（6 套主题、2FA、AI 助手、Chouchou 视觉刷新与材质主题） |
| 主题与样式源码 | `themes/COLOR_GUIDE.md`、`utils/theme.ts`、`index.css`、`themes/*.css` | 审计 OKLCH 色彩体系、材质层与无障碍降级规则 |
| 布局与核心交互 | `RootLayout.tsx`、`MainLayout.tsx`、`Navigation.tsx`、`MobileHeader.tsx`、`NavigationDrawer.tsx`、`PagedMemoList.tsx`、`MemoView.tsx`、`MemoEditor/*`、`MemoExplorer.tsx`、`AIAssistantPanel.tsx`、`PasswordSignInForm.tsx`、`TwoFactorSection.tsx`、`Setting.tsx`、`Attachments.tsx`、`Niannian.tsx`、`Ledger.tsx`、`BackgroundTheme*.tsx` | 审计信息架构、响应式断点、编辑器交互与扩展页面痛点 |

---

## 2. 品牌视觉资产审计（基于 `mokkinote/app.png`）

### 2.1 原图物理参数与构图特征

通过对 `c:\Users\auzasr\Documents\Projects\MokkiNote Project\mokkinote\app.png` 进行实测读取：

- **画布尺寸与格式**：`1254 × 1254 px`，`Format32bppArgb`（32 位 RGBA 透明背景 PNG，文件大小 707,927 bytes）。
- **主体包围盒与留白**：非透明像素（`Alpha > 10`）分布范围约为 `L=204, T=264, R=1048, B=1012`，主体实际宽高约 `844 × 748 px`，占画布宽度的 **67.3%**、高度的 **59.6%**。原图四周自带约 **16.3%–21.1%** 的透明呼吸留白。
- **视觉意象与品牌叙事**：温润细腻的 3D 黏土/哑光手办质感——一只睡眼弯弯的奶霜色小猫将前爪轻搭在一本翻开的厚书上；左页印有两片灰绿色嫩芽（象征灵感的萌芽与笔记生长），右页夹着一枚暖桃色燕尾书签（象征阅读锚点与思考停栖），底部为灰紫藕荷色硬壳书封。整体高度契合中文名 **“默栖（MokkiNote）”** 所传达的“安静栖息、温润记录、无压陪伴”气质。

### 2.2 原图色彩基调提取

通过像素聚类采样（均值与阴影深部采样），提炼出品牌原生色板：

| 视觉元素 | 采样均值 Hex | 阴影/描边深值 Hex | 品牌情绪角色 |
| --- | --- | --- | --- |
| 奶霜猫身与书页亮面 | `#F7F0EC` / `#F7EDEA` | `#EADEDA`（页缝暖影） | 浅色模式画布与阅读纸面基底（Warm Ivory） |
| 猫耳内侧柔粉 | `#E8BEB3` | — | 柔和亲和的辅助高光、微弱情绪点缀 |
| 睡眼弧线（深可可棕） | `#7A6260` | `#654C49` | 替代纯黑 `#000000` 的温润文字/图标墨色方向 |
| 左页灰绿嫩芽（Sage Sprout） | `#B3B4A0` | `#9DA086` | 品牌主强调色灵感来源：自然、生长、护眼 |
| 右页暖桃书签（Warm Peach） | `#EAB8A6` | `#D69E8C` | 次级强调色、收藏/书签/重要提醒与徽章点缀 |
| 灰紫藕荷书封（Dusty Mauve） | `#BAADB6` / `#C2B6BE` | `#998795` | 边框、暗色模式灰紫调中性底色参考 |

### 2.3 品牌图标使用红线与衍生尺寸/格式规范

> **红线声明**：`mokkinote/app.png` 为正式源资产，**严禁修改、覆盖、替换或重绘原图**。一切多端资源均应通过构建脚本或离线资产管线基于 `app.png` 衍生输出至独立资源目录。

需特别注意的构图处理策略：由于 `app.png` 主体占画布比例约为 67%×60%，若将整张 `1254×1254` 直接缩小至 `16×16` 或 `32×32` 的 Favicon，小猫与书本会显得过小、眼线和嫩芽模糊。因此衍生资产须区分**“紧致裁剪（用于极小识别尺寸）”**与**“安全区留白（用于带底板系统图标）”**：

| 目标平台 / 用途 | 产出文件名（建议） | 尺寸与格式 | 衍生处理规范（基于 `app.png`） |
| --- | --- | --- | --- |
| 浏览器标签 Favicon | `favicon.ico` | 多帧 ICO（16×16, 32×32, 48×48） | 基于主体包围盒裁切并保留约 6%–8% 边缘缓冲后下采样，确保小尺寸可辨识；保留透明底 |
| 现代浏览器 SVG/PNG Icon | `favicon-32x32.png` / `favicon-16x16.png` | 32×32、16×16 PNG | 同上紧致裁剪；避免额外加框 |
| Web 通用高清 Logo | `logo.webp` / `logo-256.png` | 256×256 WebP/PNG（透明底） | 保留约 10% 留白，用于登录卡、关于页、侧栏 Brand |
| Apple Touch Icon | `apple-touch-icon.png` | 180×180 PNG（不透明） | **必须填充实底**（推荐暖奶霜 `#FAF7F4`），主体缩至约 76% 居中（约 12% 留白），防止 iOS 自动将透明底变黑 |
| PWA Manifest（常规） | `icon-192.png`、`icon-512.png` | 192×192、512×512 PNG（`purpose: "any"`） | 透明底或圆角微底，主体占约 78%–82% |
| PWA Manifest（自适应遮罩） | `icon-512-maskable.png` | 512×512 PNG（`purpose: "maskable"`） | 必须有全画幅实底（`#FAF7F4`），主体严格缩放在中心 66%–72% 安全区（确保在圆形/水滴形裁切下耳朵与书角不被切掉） |
| App 内侧栏与顶栏 Logo | 前端直接引用或 64×64 `@2x` PNG | 28×28 ~ 56×56 显示尺寸 | 折叠侧栏 32×32；登录/初始化弹窗 56×56；禁止做圆形硬裁切（原图是书本+猫耳异形轮廓，加 `rounded-full` 会削去猫耳与书角） |
| 未来桌面端（Windows） | `mokkinote.ico` | 16/24/32/48/64/256px ICO | 16–32px 用紧致裁剪透明底；64–256px 保持标准 8%–10% 留白 |
| 未来桌面端（macOS） | `AppIcon.icns` | 16~1024px | 符合 macOS Big Sur+ Squircle 圆角背板规范：暖白微渐变哑光背板（`#FCF9F6`→`#F2ECE7`），主体在背板内占 ~70% |
| 未来移动端（iOS / Android） | iOS `1024×1024` / Android Adaptive Icon | iOS 不透明 PNG；Android 108dp 前景/背景分层 | Android 前景层将原图居中于 66dp 安全圈内，背景层使用单一温润实底 `#FAF7F4`（深色图标适配时可用 `#2A272B`） |

> **旧项目缺陷警示**：核查 `old/mymemos/web/src/pages/SignIn.tsx:77` 发现旧版对 Logo 使用了 `rounded-full shadow`，且 `NavigationDrawer.tsx:24` 使用 `rounded-md`。对 `app.png` 这类透明异形 3D 图标，MokkiNote 中禁止使用 `rounded-full` 裁切或硬边框包裹。

---

## 3. 旧项目 UI/UX 全面审计（`mymemos` vs `chouchou`）

### 3.1 总体架构对比

两个旧项目均基于 React 19 + Vite + Tailwind CSS v4 + Radix UI + Lucide Icons + TanStack Query + React Router v7，核心代码高度同源（`src/` 除去生成态 `types/proto/` 后均约 395 个文件），但在主题材质、扩展模块与移动端细节上出现了明显分支：

| 审计维度 | `old/mymemos/web` | `old/chouchou/web` |
| --- | --- | --- |
| **定位与模块** | 定制版 Memos：笔记流 + AI 写作助手右侧滑出面板 + TOTP 2FA + 6 套色彩主题 | 在 `mymemos` 基础上做了视觉刷新与独立功能扩展：保留 AI 助手与 2FA，新增 **念念（`/niannian` 独立全屏对话日记）** 与 **账本（`/ledger` 收支流水与图表）**、自定义背景图层 |
| **主题数量与机制** | 10 项（`system` / `default` / `default-dark` / `paper` + 6 套色板：`ocean`、`forest`、`sakura`、`sunset`、`lavender`、`midnight`） | 12 项：在 `mymemos` 基础上增加 `gaussian-blur` 与 `liquid-glass` 两套独立材质主题（`data-material` + `data-appearance="dark"`） |
| **语言覆盖** | 33 种语言（含 `zh-Hans`、`zh-Hant`、多语种） | 精简为 2 种（`en`、`zh-Hans`），删除了 31 个 locale 文件 |
| **移动端视口与安全区** | 基础 `min-h-svh`，无 `viewport-fit=cover` 与 `safe-area-inset-*` | 在 `index.html` 与 `index.css` 中新增 `viewport-fit=cover`、`100svh`/`100dvh` 回退、`env(safe-area-inset-*)` 适配、`app-shell`/`app-navigation`/`app-explorer` 类名 |
| **Desktop 桌面端标识** | 无 | 存在 `utils/desktopMode.ts`、`components/DesktopOnlineBoundary.tsx`（Windows 在线桌面宿主适配） |

### 3.2 信息架构与导航模式审计

1. **三段式桌面骨架（`RootLayout.tsx` + `MainLayout.tsx`）**：
   - 最左侧（`sm >= 640px`）：固定宽度的窄图标导航栏（`mymemos` 为 `w-16`，`chouchou` 为 `calc(4rem + env(safe-area-inset-left))`），`Navigation` 强制传入 `collapsed={true}`，所有一级导航项仅显示图标，依赖 `Tooltip` 悬停展示标题。
   - 中左侧（`md >= 768px`）：`MemoExplorer` 粘性侧栏（`w-64` = 256px），内置搜索框（`SearchBar`）、活跃热力月历（`StatisticsView`）、快捷筛选（`ShortcutsSection`）与标签树（`TagsSection`）。仅在 `/about`（`chouchou` 中还排除了 `/niannian` 和 `/ledger`）隐藏。
   - 主内容区：`PagedMemoList` 居中限制为 `max-w-2xl`（672px）。
   - **评价与痛点**：
     - **优点**：三栏分工清晰，“导航—检索筛选—时间流”路径极短，符合高频碎片化记录心智。
     - **痛点 A（桌面端窄图标盲区）**：`Navigation` 在 `sm` 以上强制 `collapsed={true}` 且无展开切换按钮，用户无法直观看到“探索/附件/收件箱/念念/账本”文字标签，新模块增多后图标识别成本升高。
     - **痛点 B（中等屏幕宽度挤压）**：在 `768px ~ 1024px`（如平板横屏或窄桌面窗口）下，左栏 `64px` + 探索栏 `256px` 已占去 `320px`，留给主栏仅剩四五百像素，如果再开启 `AIAssistantPanel`（`fixed w-[380px]`），主内容会被直接遮挡甚至无法阅读。
     - **痛点 C（`chouchou` 孤岛模式割裂）**：`/niannian` 在 `RootLayout.tsx:33` 中被设为 `independent` 模式，直接隐藏全局左侧导航栏，改用顶部自定义极简 `niannian-topnav` 返回主页，造成跨页面心智割裂。

2. **移动端导航（`< 640px` / `< 768px`）**：
   - `< 640px`：左侧固定栏消失，底部无 TabBar；由 `MobileHeader.tsx` 在顶部提供左抽屉按钮（`NavigationDrawer`）+ 右侧探索抽屉按钮（`MemoExplorerDrawer`）。
   - `640px ~ 767px`：左侧 `w-16` 窄图标栏出现，但 `MemoExplorer` 仍需从顶部 `MobileHeader` 右侧抽屉呼出，操作重心偏高。
   - **痛点 D（单手拇指热区不友好）**：手机端新建笔记、切换标签、打开搜索与导航全集中在屏幕顶部和右侧边角；而 `Setting.tsx:114-128` 在 `<640px` 时将设置目录变为一个 `<Select>` 下拉框，切换设置项需要点击两次且看不到全貌。

### 3.3 主题体系与玻璃材质审计

1. **`mymemos` 的 6 套主题与 OKLCH 体系**：
   - `default.css` 定义了语义完整的 OKLCH 令牌（`--background`、`--foreground`、`--card`、`--popover`、`--primary`、`--secondary`、`--muted`、`--accent`、`--destructive`、`--border`、`--input`、`--ring`、`--sidebar*`），并由 Tailwind v4 `@theme inline` 映射。
   - 6 套定制主题（`ocean`/`forest`/`sakura`/`sunset`/`lavender`/`midnight`）通过替换色相 Hue（240/150/350/45/285/255）快速衍生，但存在两点不足：**其一**，前 5 套均为浅色主题，仅 `midnight` 为深色，用户选“樱粉/森林”后无法一键切换对应色系的深色模式；**其二**，主题文件中直接注入 `<style id="instance-theme">` 字符串，无材质透明度层级。

2. **`chouchou` 的视觉刷新与双材质主题（重要参考资产）**：
   - `chouchou` 在 `index.css:98-208`、`themes/gaussian-blur.css`、`themes/liquid-glass.css` 中做了一套非常克制且严谨的材质实验：
     - **局部模糊而非全局糊化**：仅对 `.app-navigation`、`.app-mobile-header`、`.material-panel` 及 Radix 弹层（`sheet-content`/`popover-content`/`select-content`/`dropdown-menu-content`）施加 `backdrop-filter: blur(20px~26px)`，保持阅读卡片层不透明（`--material-panel: rgb(251 250 247 / 98%)`）。
     - **完整的无障碍兜底**：在 `@media (prefers-reduced-transparency: reduce), (prefers-contrast: more), (forced-colors: active)` 和 `prefers-reduced-motion: reduce` 下自动移除 `backdrop-filter` 与发光阴影，回退为实色高对比面板，这是极其优秀的工程实践，MokkiNote 应直接继承此原则。
   - **发现的遗留问题与痛点**：
     - **材质未作用于主内容卡片**：`chouchou` 的 `MainLayout.tsx:83` 使用 `<div className="rounded-xl bg-background text-foreground">` 包裹 `<Outlet />`，而 `Home.tsx:25` 内部又嵌套了 `bg-background`，`MemoView` 卡片使用实色 `bg-card`。这导致当用户上传自定义背景图（`BackgroundTheme.tsx`）时，主栏是一整块不透明矩形直接盖住背景，只有导航条和弹层透出玻璃质感，整体视觉上出现“外透内闷”的割裂感。
     - **材质与颜色强耦合**：`gaussian-blur` 绑定暖米灰青（`#F0EDE5`/`#435C62`），`liquid-glass` 绑定冷青灰（`#EDF1F0`/`#385D69`），与 6 套色彩主题平铺在同一个下拉菜单（12 选 1），无法自由组合“喜欢某种颜色 + 启用/关闭磨砂玻璃”。

### 3.4 编辑器、卡片与核心交互审计

1. **Markdown 编辑器（`MemoEditor/`）**：
   - **实现机制**：基于原生 `<textarea>` + `textarea-caret` 光标坐标追踪，支持 `/` 斜杠命令（`SlashCommands`）、`#` 标签联想（`TagSuggestions`）、列表自动续行（`useListCompletion`）、链接粘贴自动转 Markdown 链接（`getMarkdownLinkForPastedUrl`）、文件拖拽上传、草稿自动缓存（`useAutoSave`）、录音/AI 转写（`AudioRecorderPanel`）及专注模式全屏遮罩（`FocusModeOverlay`：`max-w-5xl` + `bg-black/20 backdrop-blur-sm`）。
   - **交互痛点**：
     - 无即时格式化辅助栏（加粗、标题、代码块、表格、引用、撤回/重做），纯手敲语法对轻度用户和移动端不友好。
     - 无实时预览（Live Preview）或分栏预览切换：长文本、数学公式（KaTeX）、Mermaid 图表在编辑态完全不可见，必须保存后才渲染。
     - `EDITOR_HEIGHT.normal` 限制为 `max-h-[50vh]`，列表页内嵌行内编辑长笔记时容易触发内部滚动与页面滚动的双重滚动条冲突。
     - `AIAssistantPanel` 悬浮按钮固定在 `fixed bottom-4 right-4`（`AIAssistantPanel.tsx:257`），且打开后通过全局单例 `editorBridge.ts` 仅凭“最后一次获得焦点的 textarea”插入内容，多编辑器或失去焦点后提示“请先聚焦编辑器”，心智脆弱。

2. **笔记卡片与阅读（`MemoView/`）**：
   - `MEMO_CARD_BASE_CLASSES` 采用 `px-4 py-3 mb-2 gap-2 rounded-lg border border-border bg-card`。
   - **优点**：支持通过标签元数据控制内容模糊（`blurContent`，点击解锁查看隐私内容）、图片灯箱预览（`PreviewImageDialog`）、长笔记折叠（`compact`）、卡片内联切换编辑。
   - **痛点**：
     - `MemoHeader.tsx:64` 中 `ReactionSelector` 在桌面端为 `sm:hidden sm:group-hover:block`，触控板或键盘用户易误触或不易发现，且卡片悬停显隐会导致右侧元素位置轻微跳动（`visibility` 布局占位缺失）。
     - 详情页与流页面没有统一的“阅读舒适模式”（缺少正文字号/行宽调节、目录大纲锚点）。

3. **其他页面（2FA、附件库、账本、念念）**：
   - **2FA（`PasswordSignInForm.tsx` + `TwoFactorSection.tsx`）**：登录两步态（账密通过后在原卡片原地切换为 6 位验证码 / 恢复码输入）、绑定态弹窗展示 QRCode + 明文 Secret 复制 + 一次性恢复码复制/下载及红色警告条，流程清晰；但缺乏对“管理员首次初始化”的独立向导界面。
   - **附件库（`Attachments.tsx`）**：按 Media / Documents / Audio 三类 Tab 分组，支持时间线分组与“未引用附件”集中清理面板；痛点是缺少基于静态加密状态、大文件进度、以及按关联笔记快速跳转的统一视觉标识。
   - **Chouchou 特有页面（`Niannian.tsx` / `Ledger.tsx`）**：`Niannian` 拥有极佳的情绪化细节（呼吸微光球 `niannian-glow`、离线/未保存路由拦截 `useBlocker`、`useBeforeUnload`）；`Ledger` 具备时区感知、日/月/年筛选与图表，但表单样式较为工程化（`Ledger.tsx:34` 使用大量局部 `[&_button:focus-visible]` 覆盖，未完全收敛到设计系统组件原语）。

---

## 4. MokkiNote 统一设计系统初期方向

基于用户指定的默认 **【现代磨砂玻璃（Glassmorphism）】** 风格，并深度融合 `mokkinote/app.png` 的温润书房气质，提出以下**克制、通透、高可读性**的初期设计系统规范。

### 4.1 视觉原则：“温润栖息、克制通透”

1. **拒绝浮夸与过度渐变**：不使用高饱和霓虹背景、大面积彩虹渐变、强拟态光晕或高对比彩色描边；画布背景保持低对比度、微温润质感，让视线聚焦于笔记内容。
2. **玻璃只服务于层级分离，不牺牲文字可读性**：磨砂透叠主要用于导航轨、侧边栏、悬浮工具条、Popover 与模态框；卡片正文与编辑器保持高不透明度（88%–95%），保证长时间阅读与写作零视觉疲劳。
3. **精细 1px 边缘替代厚重投影**：借鉴 `liquid-glass` 的顶部内高光（`inset 0 1px 0`）与微半透明边框（`hairline border`），投影保持轻柔扩散。

### 4.2 色彩令牌体系（OKLCH + 品牌派生）

建议以 `app.png` 的**灰绿嫩芽（Sage）**为主强调色、**暖桃书签（Peach）**为辅助点缀，替代旧版默认冷蓝与纯白高反差：

#### A. 默认主题：栖息浅色（Mokki Glass Light）& 栖息深色（Mokki Glass Dark）

| 语义令牌 | 浅色模式（Light）建议值 | 深色模式（Dark）建议值 | 设计依据与用途 |
| --- | --- | --- | --- |
| `--bg-canvas` | `#F5F2EE` / `oklch(0.958 0.007 75)` | `#18191B` / `oklch(0.21 0.008 260)` | 呼应书页暖白与夜读炭灰；可叠加微弱径向柔光或自定义壁纸 |
| `--surface-nav` | `rgb(245 242 238 / 76%)` | `rgb(26 27 30 / 78%)` | L1 左侧导航与移动端顶栏（配 `blur(20px)`） |
| `--surface-sidebar` | `rgb(249 247 244 / 72%)` | `rgb(30 32 36 / 74%)` | L1 探索侧栏（日历/标签）与辅助面板 |
| `--surface-card` | `rgb(253 252 250 / 90%)` | `rgb(38 40 45 / 88%)` | L2 笔记卡片、编辑器容器（高不透保证对比度，配 `blur(14px)`） |
| `--surface-popover` | `rgb(255 254 252 / 96%)` | `rgb(46 49 56 / 95%)` | L3 菜单、弹窗、冲突解决浮层（配 `blur(24px)`） |
| `--ink-primary` | `#322B2A` / `oklch(0.29 0.015 35)` | `#EFECE8` / `oklch(0.935 0.006 75)` | 承接猫眼深可可棕的柔和墨色，降低刺眼感 |
| `--ink-secondary` | `#6B6361` / `oklch(0.50 0.012 40)` | `#A8A4A0` / `oklch(0.72 0.008 70)` | 时间戳、元数据、占位提示 |
| `--brand-primary` | `#5F745B` / `oklch(0.53 0.055 140)` | `#95AB8E` / `oklch(0.71 0.055 140)` | 派生自左页嫩芽 `#9DA086` 加深提纯，确保白字对比度 ≥ 4.5:1 |
| `--brand-accent-warm` | `#D68D78` / `oklch(0.70 0.095 35)` | `#EAB8A6` / `oklch(0.80 0.065 40)` | 派生自暖桃书签 `#EAB8A6`，用于置顶书签、未读徽章、轻量提醒 |
| `--glass-border` | `rgb(153 135 149 / 22%)` | `rgb(255 255 255 / 11%)` | 派生自藕荷书封 `#998795` 的低饱和细边框 |
| `--glass-highlight` | `inset 0 1px 0 rgb(255 255 255 / 80%)` | `inset 0 1px 0 rgb(255 255 255 / 8%)` | 玻璃顶缘微光 |
| `--status-success` | `#4E7A56` | `#7DB587` | 同步完成、迁移校验通过 |
| `--status-warning` | `#B7792B` | `#E3A956` | 待同步队列、低空间、冲突提示 |
| `--status-danger` | `#B54343` | `#F08782` | 校验失败、删除确认、密钥风险警告 |

> **关键对比度校正**：`app.png` 原生嫩芽均值 `#B3B4A0` 偏浅，直接作为按钮底色搭配白字对比度不足 2.3:1。因此在 UI 交互令牌 `--brand-primary` 中，我们在保持同一灰绿色相（`Hue ≈ 140°`）的前提下将浅色模式明度降至 `L=0.53`（`#5F745B`，配纯白文字对比度 ≈ **5.1:1**，满足 WCAG AA），而将 `#B3B4A0` / `#EAB8A6` 保留在轻底标签（Tint Badge）与插画氛围装饰上。

#### B. 主题扩展机制：二维正交模型（材质 × 色板）

为解决旧版 12 个主题混排的问题，建议设计为两层正交开关：
1. **外观模式（Appearance）**：跟随系统 / 浅色 / 深色。
2. **材质质感（Surface Material）**：
   - `glass`（默认）：现代磨砂玻璃（分层透明度 + 模糊 + 顶缘微高光）。
   - `solid`（纯净纸感/实体）：关闭背景穿透与 `backdrop-filter`，适合低功耗设备或追求极致纯色纸张感的用户。
3. **色彩情绪（Color Palette）**：
   - 默认：`Mokki 默栖`（灰绿嫩芽 + 暖桃书签 + 奶霜纸底）。
   - 可选继承（兼容 `mymemos` 6 套经典情绪色板，并同时补全对应的深色映射与玻璃透明度映射）：`Forest`、`Ocean`、`Sakura`、`Sunset`、`Lavender`、`Midnight`（或合并为各色系的 Light/Dark 完整支持）。

### 4.3 玻璃层级、圆角、排版、间距与动效规范

- **4 级玻璃层级模型**：
  - `L0 Backdrop`：纯色或极柔和静态微底（可选 1%~2% 噪点纹理增强磨砂物理感），不加动态流光动画。
  - `L1 Shell`（导航/侧栏）：`backdrop-filter: blur(20px) saturate(115%)`，背景 72%–78%。
  - `L2 Content`（卡片/编辑器）：`backdrop-filter: blur(12px)`，背景 88%–92%，禁止在滚动长列表里对上百张卡片同时叠加高半径 `blur(30px)` 以免移动端 GPU 掉帧。
  - `L3 Overlay`（Dialog / Sheet / Command Palette / Conflict Modal）：`backdrop-filter: blur(24px) saturate(120%)`，背景 94%–97%，遮罩层 `bg-black/25 backdrop-blur-[2px]`。
- **圆角（Radius Scale）**：
  - `--radius-xs: 6px`（标签、复选框、小型徽章）
  - `--radius-sm: 8px`（按钮、输入框、下拉选项）
  - `--radius-md: 12px`（笔记卡片、编辑器卡片、设置分组）
  - `--radius-lg: 16px`（导航容器、侧栏面板、模态弹窗）
  - `--radius-xl: 20px`（向导容器、全屏专注写作卡）
- **排版与阅读尺（Typography）**：
  - 中西文混排系统无衬线栈：`"Inter", -apple-system, BlinkMacSystemFont, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Noto Sans SC", sans-serif`。
  - 代码与数据数字栈：`"JetBrains Mono", "SF Mono", ui-monospace, monospace`（全站时间戳、统计数字、账目/大小计数强制启用 `font-variant-numeric: tabular-nums`）。
  - 笔记流阅读正文：`15px`（`0.9375rem`），行高 `1.65`–`1.75`，单栏最优行宽 `680px`（约 38–44 个中文字符）。
- **间距基准（4px 网格）**：卡片内边距 `16px 20px`，卡片间距 `12px`，区块间距 `24px`，触摸目标最小热区 `40×40 px`（移动端主操作 `44×44 px`）。
- **动效原则**：统一轻柔微阻尼曲线 `cubic-bezier(0.22, 1, 0.36, 1)`，微交互 `150ms`，面板展开/弹窗 `200ms`；严格响应 `prefers-reduced-motion: reduce`。
- **无障碍底线**：
  - 普通文本对比度 ≥ `4.5:1`，大标题与 UI 边框/图标 ≥ `3:1`。
  - 强制继承并完善 `prefers-reduced-transparency`、`prefers-contrast: more`、`forced-colors: active` 降级规则（自动回退不透明表面与高对比边框）。
  - 全站保留显式 `:focus-visible` `2px` 轮廓环（禁止全局 `outline-none` 吞掉键盘焦点）。

---

## 5. 核心页面信息架构与三端响应式策略

响应式断点以 `640px`（手机/小平板分界）、`1024px`（平板/桌面分界）、`1280px`（宽屏双/三栏分界）为基准。

### 5.1 全局导航壳层（App Shell）

- **桌面端（≥1024px）**：左侧主导航支持 **展开（`216px` 图标+文字） / 极简折叠（`64px` 仅图标）** 一键切换并持久化偏好。顶部或侧栏底部常驻“同步状态微胶囊”与用户菜单。
- **平板端（640px–1023px）**：主导航默认折叠为 `64px` 磨砂窄轨；探索侧栏（日历/标签）默认收起为顶部抽屉触发按钮，释放主内容阅读宽度（解决旧版 `768px` 双侧栏挤压问题）。
- **手机端（<640px）**：顶部采用紧凑吸顶磨砂栏（标题/当前视图 + 搜索 + 同步状态小图标 + 侧栏抽屉），底部采用半透明磨砂 **Bottom Tab Bar**（最多 4–5 个核心入口：笔记 / 导图 / 附件 / 更多或快捷新建 FAB），适配 `env(safe-area-inset-bottom)` 与 `100dvh`。

### 5.2 七大核心工作区与关键流程设计

| 核心工作区 | 信息架构要点 | 桌面端布局（≥1024px） | 平板 / 手机端响应式策略 |
| --- | --- | --- | --- |
| **1. 笔记流与阅读编辑**（Home / Detail / Explore / Archived） | 顶部轻筛选条（标签/时间/置顶/状态）+ 顶部快速输入卡 + 时间流卡片；详情页增加面包屑、子笔记/评论树与右置目录大纲 | 左侧导航 + 可收起 `260px` 探索栏 + 中央 `680px–720px` 玻璃卡片流；支持快捷键 `N` 聚焦新建 | 手机端卡片横跨全宽（左右 `12px` 边距）；Reaction/操作菜单默认常显但收纳进清晰轻量化底栏，避免悬停依赖；探索日历放入顶部下拉/抽屉 |
| **2. Markdown 编辑器** | **双态可选**：① 轻量即时撰写态（保留 `/` 斜杠命令、`#` 标签联想、列表续行、粘贴转链，并新增可折叠顶部精简格式工具条）；② 专注/分栏模式（左写右实时渲染 KaTeX/Mermaid/表格） | 行内编辑自动撑高不产生内嵌双滚动条；专注模式采用 `max-w-5xl` 磨砂玻璃工作台，支持分栏实时预览与字数/保存状态底栏 | 手机端编辑器顶部固定轻量工具栏（H/B/List/Code/Check/Image），配合 `visualViewport` 监听使底栏贴合软键盘上方，避免保存按钮被键盘遮挡；分栏切换为“编辑 / 预览”单 Tab 切换 |
| **3. 传统层级式思维导图工作区**（`/mindmap`） | **经典中心主题→分支子节点树状层级结构**（非自由涂鸦白板）。左侧/浮层大纲树 + 中央可缩放平滑贝塞尔连线画布 + 节点笔记双向关联徽章；支持 `Tab` 添子节点、`Enter` 添同级节点、折叠/展开分支、一键居中与导出 PNG/Markdown | 隐藏常规笔记探索栏，进入全画布沉浸模式（保留左侧窄导航）。顶部浮动磨砂工具胶囊（新建/缩放/自适应居中/布局方向：向右或左右均衡/大纲联动开关/导出）；右侧可选滑出“节点关联笔记预览卡” | **平板**：支持双指捏合缩放、拖拽平移、点击节点弹出悬浮气泡编辑。<br>**手机端**：默认展示**可折叠层级大纲视图（Tree Outline）**完成快速增删改，同时提供“画布预览”切换用于双指缩放查看全景，避免小屏误触拖拽连线 |
| **4. 附件 / 媒体库**（`/attachments`） | 按类型（图片视频 / 文档 / 音频）与时间分组；卡片/行内明确展示关联笔记链接、文件体积与 **静态加密状态标识**（锁形微标表示已启用附件加密存储）；独立“未引用清理”折叠区 | 响应式自适应网格（3–5 列），顶部筛选与批量多选操作条；支持灯箱预览、音频波形试听与原文件下载 | 手机端 2–3 列紧致方格（图片）与单行摘要（文档/音频）；批量操作条固定于底部安全区上方 |
| **5. 首次初始化与 TOTP 2FA 登录** | **首次初始化向导（Setup Wizard）**：单页居中玻璃卡片，分步引导管理员账号创建、站点基础名称确认、数据库静态加密/密钥备份提醒（若开启），完成即自动锁定初始化入口。<br>**TOTP 2FA 登录**：沿用并美化两步态——Step 1 账密验证；Step 2 原卡片平滑过渡至 6 位分格验证码输入（支持一键粘贴）与“改用恢复码”切换；个人设置中支持二维码 + Secret + 一次性恢复码下载与强警告 | 居中单卡（`max-w-[420px]`），背景为宁静微磨砂画布，顶部呈现原比例 `app.png` 图标（56×56）与“MokkiNote · 默栖”温润排版 | 手机端自动上移留出键盘空间，6 位验证码支持 `inputMode="numeric"` 与 `autocomplete="one-time-code"` 自动填充 |
| **6. Web 数据迁移向导**（`/settings#migration` 或独立向导入口） | 面向 `mymemos`（最高优先）与 `chouchou` 数据的引导式 4 步弹窗/页面：<br>Step 1：选择/校验旧数据库快照与附件目录（明示“仅只读读取，不修改原文件”）；<br>Step 2：盘点预览（识别到的笔记数、标签数、附件数、2FA/扩展字段及用户→新管理员映射确认）；<br>Step 3：迁移执行进度（分阶段进度条 + 不中断提示）；<br>Step 4：完整性校验报告（成功/跳过/缺失附件清单 + 可下载 JSON/TXT 报告） | 居中宽向导卡（`max-w-3xl`），顶部横向 4 步进度条，Step 4 提供清晰的分类折叠明细与一键复制校验摘要 | 手机端步骤条简化为“步骤 2/4 · 用户映射”，明细表格转为堆叠摘要卡，确保单手可浏览核对 |
| **7. 多设备同步状态与冲突解决弹窗** | **状态常驻指示**：在主导航与顶栏提供轻量胶囊徽章，清晰区分 4 种状态——`已同步`（灰绿静默点）、`同步中`（柔和旋转）、`离线/待同步 N 条`（琥珀微标）、`存在冲突`（暖桃/警示徽标，可点击直达处理）。<br>**冲突解决弹窗**：当服务端版本与本地修改冲突时弹出模态决策框，清晰展示双版本时间戳、设备来源、Markdown 差异对比（高亮新增/删减行），提供 3 个明确按钮：`保留我的本地版本`、`采纳服务端版本`、`保留双方（将本地另存为新笔记）` | 冲突弹窗采用 `max-w-4xl` 左右双栏 Diff 对比视图，支持“仅看差异 / 查看全文”切换与统一滚动条 | 手机端转为上下分段对比或“本地 / 服务端”标签页对比，底部操作按钮垂直全宽堆叠并标注清晰后果说明，防止误点覆盖 |

---

## 6. 重点设计风险与待用户确认决策清单

### 6.1 重点 UI/UX 风险

1. **玻璃性能与可读性平衡风险**：若对滚动笔记流中的大量动态卡片均施加高半径 `backdrop-filter`，在低端 Android 与 Safari 上易造成掉帧；必须坚持“外层静态导航/抽屉用磨砂，内容卡片用高不透明微透+细腻边框”的分层策略。
2. **自定义背景图下的对比度失控风险**：若允许用户上传高对比/高亮度自定义背景图（如 `chouchou` 机制），必须强制叠加受控半透明暗化/柔化遮罩并限定最大通透度，确保文字始终满足 WCAG AA。
3. **小尺寸品牌图标辨识度风险**：`app.png` 原画布四周有约 20% 透明留白，若直接 1:1 缩放生成 `16×16`/`32×32` Favicon，细节会不可辨识；必须对 `≤48px` 衍生图标做紧致居中裁切（不改动源 `app.png`）。

### 6.2 需在 Phase 1 末向用户确认的设计取舍

1. **默认强调色倾向**：
   - **选项 A（推荐）**：以 `app.png` 左页嫩芽**灰绿鼠尾草（`#5F745B`）**为主强调色、右页**暖桃书签（`#D68D78`/`#EAB8A6`）**为轻量点缀，整体呈温润书房感。
   - **选项 B**：沿用类似 `liquid-glass` 的冷青灰蓝（`#385D69`），仅将图标暖色限制在 Logo 自身。
2. **主题系统与自定义背景边界**：
   - **选项 A（推荐）**：采用“材质（磨砂玻璃 / 纯净实体）× 色彩方案（默认默栖 + 兼容扩展 `mymemos` 6 套经典色板并补全深色）”的二维组合，并把 `chouchou` 的自定义背景功能作为可选外观项评估保留。
   - **选项 B**：首期仅精简交付默认“磨砂玻璃（浅/深）”与“纯净纸感（浅/深）”，延后多色板与背景图上传。
3. **Markdown 编辑器形态**：
   - **选项 A（推荐）**：在 `mymemos` 轻快 Markdown 原生文本流基础上，补充“精简格式工具栏 + 一键分栏/即时预览 + 移动端键盘吸底工具条”，保证极快输入响应与纯文本可控性。
   - **选项 B**：引入重型富文本/块级所见即所得编辑器（如 TipTap / Milkdown）。
4. **桌面端主导航与辅助栏行为**：
   - 桌面端是否支持左侧导航在“64px 仅图标”与“216px 图标+文字”之间切换？（推荐支持）。
   - 未来右侧辅助面板（思维导图节点详情、AI 助手等）采用挤压主栏的 **Split Pane**，还是保留旧版覆盖主栏的 **Overlay Drawer**？（推荐大屏 Split Pane，中/小屏 Drawer）。
5. **移动端思维导图编辑范围**：
   - 手机端（`<640px`）是否接受“默认层级大纲树编辑 + 画布双指缩放只读浏览”的务实交互？（小屏强行自由拖拽节点体验通常较差，推荐大纲+缩放预览组合）。
6. **旧项目特定模块 UI 的去留**：
   - `old/chouchou` 的 `Niannian`（念念 AI 对话日记）与 `Ledger`（账本）、`old/mymemos` 的 `AIAssistantPanel`（AI 写作助手）：MokkiNote 首期 UI 是否剔除 `Ledger`/`Niannian`，以及是否保留独立 AI 助手入口，需产品侧明确。

---

*报告完成，等待 `@coordinator` 汇总并向用户确认以上设计取舍。*


---

## 7. Phase 2 设计阶段执行摘要（追加记录）

> **更新时间**：2026-11-22（Phase 2 T2-03 完成）  
> **核心交付物**：[UI_DESIGN_SPEC.md](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/UI_DESIGN_SPEC.md)（v1.0 Draft）

1. **设计决策全面落地（对齐 `DECISIONS.md` DEC-009）**：
   - 将三维正交外观架构（`data-appearance` × `data-material` × `data-palette`）转化为可直接嵌入 Tailwind v4 的完整 OKLCH CSS 变量表，涵盖默栖默认浅/深两套主题以及 `forest`/`ocean`/`sakura`/`sunset`/`lavender`/`midnight` 6 套扩展色板的双态补全。
   - 对所有核心前背景组合执行了精确 WCAG 2.1 对比度计算验证（正文 12.42:1–14.94:1，主按钮与暖桃文本 4.91:1–8.58:1，100% 满足 AA/AAA；同步校深旧版 `sakura`/`sunset` 过浅主色）。
   - 定义 L0–L3 四级玻璃材质与 `solid` 实体回退、4px 网格、`tabular-nums`、圆角、动效时长以及完整的 `prefers-reduced-transparency` / `prefers-contrast: more` / `forced-colors: active` / `prefers-reduced-motion: reduce` 无障碍降级规则。
2. **品牌资产与基础组件规格化**：
   - 固化 `mokkinote/app.png`（1254×1254、包围盒 `L=204, T=264, R=1048, B=1012`）的零改动与禁圆形硬裁切红线，明确 `≤48px` Favicon 紧致裁剪、Apple Touch `#FAF7F4` 实底、PWA `maskable` 66% 安全区及未来多端衍生规格。
   - 统一 9 类基础组件（含修复旧版 `type="number"` 缺陷的 6 位 OTP 框、防窥模糊 Tag Chip、4 态 Sync Status Pill）。
3. **7 大核心页面三端线框与交互闭环**：
   - 完成 App Shell（桌面可展开/折叠导航 + 平板窄轨释放宽度 + 手机 Bottom Tab Bar + `100dvh`/安全区 + 移除 `user-scalable=no`）、笔记流与详情页、CodeMirror 6 + `remark/rehype` 实时分栏编辑器（含 `visualViewport` 吸底条）、传统层级式思维导图工作区（全画布胶囊、快捷键、关联笔记抽屉、手机大纲树降级）、附件媒体库（静态加密状态微标与流式解密预览边界）、首次管理员初始化与 TOTP 2FA、以及 Web 端 5 步 `mymemos` 迁移向导与 `409 Conflict` 双栏 Diff 三选一弹窗设计。
4. **严格边界核查**：未修改 `mokkinote/app.png`、`old/*` 或其他团队成员负责的设计文档。


---

## 8. MokkiNote v1.1.0「念念（Niannian）」暗夜星尘剧场视觉与交互规范（追加记录）

> **更新时间**：2026-11-24（v1.1.0 Phase A `T-NN-UI` 完成）  
> **参考依据**：用户提供参考视频 `media_1795439782685_5bb1da27.mp4`（`niannian.mp4`）、`DEC-014`  
> **样式产出**：[niannian.css](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/web/src/styles/niannian.css)（严格限定在 `.niannian-theater` 命名空间，零污染主站 `tokens.css` / `components.css`）

### 8.1 视觉气质与色板设计（复刻 `niannian.mp4`）

1. **命名空间绝对隔离**：所有 Token 与样式规则全部封装于 `.niannian-theater` 作用域内，独立于 MokkiNote 主站的浅/深磨砂玻璃（Sage + Peach）系统。
2. **暗夜琥珀星尘色板**：
   - 背景基底：`--nn-bg-deep: #070606` / `--nn-bg-stage: #0C0B0A` + 中心极克制暗暖琥珀散景晕光（`--nn-bg-radial-warm`）。
   - 文字与强调：`--nn-ink-primary: #F4EFE6`（暖象牙）、`--nn-ink-secondary: #A59C8E`（次级暖灰）、`--nn-amber: #D9A76A` / `--nn-amber-bright: #E7BC82`（琥珀金强调）、`--nn-cta-ivory: #F4EFE6` 配 `--nn-cta-ink: #11100E`（亮象牙主 CTA）。

### 8.2 类名契约清单（供 `@frontend` 直接对接）

| 模块 | 核心 CSS 类名 | 交互与状态属性约定 |
| --- | --- | --- |
| **剧场根容器** | `.niannian-theater` | 全屏 `100dvh` 暗夜基底、安全区 `env(safe-area-inset-*)`、`:focus-visible` 2px `#D9A76A` 焦点环 |
| **顶部导航与胶囊** | `.nn-topbar`、`.nn-back-link`、`.nn-brand-title`、`.nn-mode-tabs` / `.nn-mode-tab`、`.nn-view-switcher` / `.nn-view-btn`、`.nn-upload-pill`、`.nn-avatar-btn` / `.nn-avatar-menu` | `.nn-mode-tab` 与 `.nn-view-btn` 通过 `[aria-pressed="true"]` 或 `[data-active="true"]` 激活磨砂亮态 |
| **空态星尘入口** | `.nn-empty-stage`、`.nn-stardust-ring`、`.nn-empty-heading`、`.nn-btn-ivory`、`.nn-btn-ghost` | 居中微光星尘环 + “今天过得怎么样” +「上传一张照片」/「随便聊聊」 |
| **三视图画廊** | `.nn-gallery-stage`、`.nn-gallery-corridor` / `.nn-corridor-item`、`.nn-gallery-stack` / `.nn-stack-item`、`.nn-gallery-grid` / `.nn-grid-item`、`.nn-moment-card` | 长廊通过 `data-offset="-2|-1|0|1|2"` 驱动 3D CoverFlow 透视与居中放大；叠影通过 `--nn-stack-idx` 与 `data-active="true"` 驱动斜向层叠与浮起 |
| **星芒拖放上传卡** | `.nn-drop-card`、`.nn-drop-card-title`、`.nn-drop-card-sub` | 拖入图片悬停态添加 `data-drag-over="true"` 或 `.nn-drop-card--active` 触发琥珀金脉冲边框 |
| **居中磨砂详情弹卡** | `.nn-modal-backdrop`、`.nn-detail-modal`、`.nn-detail-media`、`.nn-detail-badge`、`.nn-detail-body`、`.nn-detail-title`、`.nn-detail-date` | 桌面左右双栏（左图带页码徽章，右文含标题/日期/气泡摘录/日记预览 + `.nn-btn-ivory`「查看这一天」） |
| **3D 粒子现场（对话+语音）** | `.nn-particle-stage`、`.nn-particle-canvas-wrap`、`.nn-chat-overlay`、`.nn-chat-stream`、`.nn-bubble-ai`、`.nn-bubble-user`、`.nn-voice-capsule`、`.nn-voice-wave` / `.nn-voice-wave-bar` | 底部渐隐遮罩保证不遮挡中央 WebGL 粒子；录音中设置 `.nn-voice-capsule[data-recording="true"]` 激活琥珀金发光与声波动画 |
| **电影感衬线体日记** | `.nn-diary-overlay`、`.nn-diary-paper`、`.nn-diary-title`、`.nn-diary-meta`、`.nn-diary-content`、`.nn-diary-actions`、`.nn-saved-badge` | `Noto Serif SC / Songti SC / Georgia` 宽字距标题与暗角渐隐可读性遮罩；支持「保存为私密笔记」与 `.nn-saved-badge` 已保存状态 |
| **「小念记得」记忆弹窗** | `.nn-memory-modal`、`.nn-memory-header`、`.nn-memory-eyebrow`、`.nn-memory-title`、`.nn-memory-list`、`.nn-memory-item`、`.nn-memory-source`、`.nn-memory-forget-btn`、`.nn-memory-footer`、`.nn-memory-input-row` / `.nn-memory-input` / `.nn-memory-submit` | 记忆条支持 `[data-expanded="true"]` 展开溯源卡片（`来自「...」`、`去看看那天 →`、`.nn-memory-forget-btn`「遗忘 · 让它忘掉」） |

### 8.3 移动端与无障碍保障

- **手机端（`<640px`）**：`.nn-topbar` 自适应双行紧凑排版；长廊自动降级为横向 `scroll-snap-type: x mandatory` 滑动卡片；叠影降级为 2 列网格；详情弹卡转为单栏上下结构（最大 `90dvh`）。
- **无障碍降级**：完整覆盖 `prefers-reduced-transparency: reduce`、`prefers-contrast: more`、`forced-colors: active`（回退为 `#141312` 实底与清晰边框）及 `prefers-reduced-motion: reduce`（停止星尘呼吸旋转、CoverFlow 弹性位移与声波动画）。
