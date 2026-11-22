# MokkiNote（默栖）UI/UX 与设计系统规范 (`UI_DESIGN_SPEC.md`)

> **文档版本**：v1.0 Cross-Reviewed（Phase 3 跨角色交叉评审定稿，已与 `ARCHITECTURE.md` / `API_SPEC.md` / `TEST_PLAN.md` / `frontend-report.md §7` 对齐）  
> **主笔人**：UI/UX Designer（`@ui-ux`）  
> **评审方**：`@frontend`、`@architect`、`@backend`、`@qa`、`@coordinator`  
> **基准依据**：[PROJECT_SPEC.md](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/PROJECT_SPEC.md)、[DECISIONS.md](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/DECISIONS.md)（DEC-002 / DEC-008 / DEC-009）、[SECURITY.md](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/SECURITY.md)、[API_SPEC.md](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/API_SPEC.md)、品牌原图 [app.png](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/app.png)

---

## 1. 设计哲学与视觉原则

MokkiNote（默栖）定位于“安静栖息、温润专注、长期可靠的个人知识空间”。所有界面决策遵循以下四条基本原则：

1. **温润克制，拒绝浮夸装饰**：默认采用**现代磨砂玻璃（Glassmorphism）**作为空间材质语言，但严禁高饱和霓虹渐变、大面积动态光斑、厚重多色阴影或过度发光描边；以柔和奶霜底、灰绿嫩芽（Sage）与暖桃书签（Peach）构建平静专注的阅读氛围。
2. **玻璃服务于层级分离，绝不牺牲文本可读性**：半透明模糊仅施加于 L1 导航轨/侧栏与 L3 浮层/弹窗；L2 笔记阅读卡片与 Markdown 编辑器表面维持 **88%–94% 高不透明度**，避免背景干扰长文阅读与代码块辨识。
3. **以精细 1px 边缘替代厚重投影**：借鉴并升级自旧版 `chouchou` 的材质工程实践，利用 `1px` 低饱和细边框与 `inset 0 1px 0` 顶缘柔光区分前后层，控制投影扩散半径。
4. **无障碍与低性能设备一等公民**：任何玻璃半透明、模糊与动效必须拥有面向 `prefers-reduced-transparency`、`prefers-contrast: more`、`forced-colors: active` 与 `prefers-reduced-motion: reduce` 的原生 CSS 实体回退规则。

---

## 2. 完整 Design Token 规范（Tailwind v4 / CSS Variables）

### 2.1 三维正交外观控制模型

根元素 `<html>` 通过三个正交 HTML 属性控制全局外观，彻底解除旧版“材质与颜色强绑定”的耦合问题：

- `data-appearance="light" | "dark"`：由用户偏好（`system` / `light` / `dark`）解析得到，同步设置 `class="dark"`（兼容组件库）与 `<meta name="theme-color">`。
- `data-material="glass" | "solid"`：
  - `glass`（**默认**）：启用四级磨砂玻璃材质分层（L0–L3）。
  - `solid`：纯净实体纸感模式，关闭半透明叠加与 `backdrop-filter`，适合低功耗设备或偏好纯粹实体纸面质感的用户。
- `data-palette="mokki" | "forest" | "ocean" | "sakura" | "sunset" | "lavender" | "midnight"`：色彩情绪方案，默认 `mokki`（默栖原色）。
- **后端个人偏好精确字段对齐（`/api/v1/me/preferences`）**：`appearance`（`system|light|dark`）、`material`（`glass|solid`）、`palette`（`mokki|ocean|forest|sakura|sunset|lavender|midnight`）、`editorMode`（`split|source|preview`）、`locale`（`zh-Hans|en`）。
- **防 FOUC 规则**：首屏加载由内联启动脚本从非敏感 `mokki:theme` 读取并写入 `<html data-appearance data-material data-palette>`，同步更新 `color-scheme` 与 `<meta name="theme-color">`。

### 2.2 默栖默认语义色板（`data-palette="mokki"`）

以下色值均由 `mokkinote/app.png` 原生色板校深/提纯并经 WCAG 2.1 数学验证（详见 2.6 节），可直接在全局样式中作为 `:root` 变量定义：

```css
/* ==========================================================================
   MokkiNote Default Palette ("mokki") - Light Mode
   ========================================================================== */
:root,
:root[data-palette="mokki"][data-appearance="light"] {
  /* 基础画布与文本 */
  --background: oklch(0.962 0.006 75.4);        /* #F5F2EE 奶霜暖米画布 */
  --foreground: oklch(0.296 0.010 27.4);        /* #322B2A 温润深可可正文（非刺眼纯黑） */

  /* 卡片与浮层表面（Solid 基准值，Glass 模式下叠加透明度） */
  --card: oklch(0.991 0.003 84.6);              /* #FDFCFA 书页暖白 */
  --card-foreground: oklch(0.296 0.010 27.4);   /* #322B2A */
  --popover: oklch(0.996 0.002 85.0);           /* #FFFEFC */
  --popover-foreground: oklch(0.296 0.010 27.4);

  /* 品牌主色（源自左页灰绿嫩芽 #9DA086 校深达标） */
  --primary: oklch(0.535 0.046 140.6);          /* #5F745B */
  --primary-foreground: oklch(1 0 0);           /* #FFFFFF */

  /* 品牌辅助暖强调（源自右页暖桃书签 #EAB8A6） */
  --accent-warm: oklch(0.712 0.095 36.8);       /* #D68D78 图标/置顶书签/高光线 */
  --accent-warm-soft: oklch(0.823 0.063 40.7);  /* #EAB8A6 浅底徽章背景 */
  --accent-warm-ink: oklch(0.539 0.099 36.6);   /* #9F5844 浅底上的暖桃可读文本 */
  --accent-warm-badge-ink: oklch(0.295 0.045 30.0); /* #3D241D #EAB8A6 底色上的文字 */

  /* 次级、柔和与悬停 */
  --secondary: oklch(0.928 0.009 80.0);         /* #EAE6E0 */
  --secondary-foreground: oklch(0.360 0.012 35.0);
  --muted: oklch(0.922 0.008 78.0);             /* #E8E4DE 代码块/骨架屏 */
  --muted-foreground: oklch(0.507 0.011 34.3);  /* #6B6361 时间戳/元数据 */
  --accent: oklch(0.905 0.018 140.0);           /* 嫩芽极浅雾绿悬停态 */
  --accent-foreground: oklch(0.270 0.020 140.0);

  /* 语义状态色 */
  --destructive: oklch(0.540 0.149 23.5);       /* #B54343 */
  --destructive-foreground: oklch(1 0 0);
  --success: oklch(0.485 0.076 149.3);          /* #3E6B47 */
  --success-foreground: oklch(1 0 0);
  --warning: oklch(0.581 0.117 67.1);           /* #A86B1D */
  --warning-foreground: oklch(1 0 0);

  /* 边框、输入与聚焦环（参考藕荷书封 #998795） */
  --border: oklch(0.865 0.012 333.5);           /* #D9D2D7 */
  --input: oklch(0.750 0.014 333.5);
  --ring: oklch(0.535 0.046 140.6);             /* #5F745B */

  /* 侧边栏语义 */
  --sidebar: oklch(0.948 0.007 78.0);
  --sidebar-foreground: oklch(0.340 0.012 35.0);
  --sidebar-accent: oklch(0.900 0.018 140.0);
  --sidebar-accent-foreground: oklch(0.270 0.020 140.0);
  --sidebar-border: oklch(0.865 0.012 333.5);
}

/* ==========================================================================
   MokkiNote Default Palette ("mokki") - Dark Mode
   ========================================================================== */
:root.dark,
:root[data-palette="mokki"][data-appearance="dark"] {
  --background: oklch(0.213 0.004 264.5);        /* #18191B 静谧炭黑 */
  --foreground: oklch(0.944 0.006 75.4);         /* #EFECE8 柔和暖白正文 */

  --card: oklch(0.277 0.010 268.3);              /* #26282D */
  --card-foreground: oklch(0.944 0.006 75.4);
  --popover: oklch(0.312 0.011 268.3);           /* #2E3138 */
  --popover-foreground: oklch(0.955 0.005 75.4);

  --primary: oklch(0.716 0.048 138.2);           /* #95AB8E 柔亮灰绿嫩芽 */
  --primary-foreground: oklch(0.213 0.004 264.5);/* #18191B */

  --accent-warm: oklch(0.823 0.063 40.7);        /* #EAB8A6 暖桃书签 */
  --accent-warm-soft: oklch(0.360 0.045 35.0);   /* 深底暖桃微底 */
  --accent-warm-ink: oklch(0.823 0.063 40.7);    /* #EAB8A6 */
  --accent-warm-badge-ink: oklch(0.944 0.006 75.4);

  --secondary: oklch(0.330 0.011 268.0);
  --secondary-foreground: oklch(0.910 0.006 75.4);
  --muted: oklch(0.320 0.010 268.0);
  --muted-foreground: oklch(0.721 0.007 67.7);   /* #A8A4A0 */
  --accent: oklch(0.370 0.022 140.0);
  --accent-foreground: oklch(0.944 0.006 75.4);

  --destructive: oklch(0.736 0.129 23.6);        /* #F08782 */
  --destructive-foreground: oklch(0.200 0.030 20.0); /* #2B1111 */
  --success: oklch(0.722 0.089 149.3);           /* #7DB587 */
  --success-foreground: oklch(0.200 0.030 149.0);
  --warning: oklch(0.773 0.121 74.1);            /* #E3A956 */
  --warning-foreground: oklch(0.210 0.030 70.0);

  --border: oklch(0.380 0.012 275.0);
  --input: oklch(0.450 0.014 275.0);
  --ring: oklch(0.716 0.048 138.2);

  --sidebar: oklch(0.240 0.008 266.0);
  --sidebar-foreground: oklch(0.860 0.008 75.0);
  --sidebar-accent: oklch(0.350 0.020 140.0);
  --sidebar-accent-foreground: oklch(0.944 0.006 75.4);
  --sidebar-border: oklch(0.360 0.012 275.0);
}
```

### 2.3 六套兼容扩展色板（Light / Dark 全双态映射）

完整承接并修复 `old/mymemos/web/src/themes/` 的 6 套扩展色板，为前 5 套补齐深色映射、为 `midnight` 补齐浅色对应映射（或保留其标志性深蓝夜读主调并给出高对比浅蓝雾昼间对应）：

| Palette ID | 中文名 | 色相 H | Light `--background` | Light `--primary` | Dark `--background` | Dark `--primary` | 玻璃底色微光适配要点 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `forest` | 林间森绿 | `150°` | `oklch(0.965 0.010 150)` | `oklch(0.500 0.105 152)` | `oklch(0.215 0.014 155)` | `oklch(0.720 0.100 152)` | 浅绿雾底配白底玻璃高光 |
| `ocean` | 静海晴蓝 | `240°` | `oklch(0.965 0.010 240)` | `oklch(0.510 0.125 245)` | `oklch(0.215 0.016 245)` | `oklch(0.710 0.115 240)` | 呼应 `liquid-glass` 冷调清澈感 |
| `sakura` | 樱粉柔暮 | `350°` | `oklch(0.968 0.010 350)` | `oklch(0.540 0.135 350)` | `oklch(0.220 0.014 345)` | `oklch(0.760 0.110 350)` | Light `--primary` 由旧版 `0.62` 降至 `0.54` 保证白字 ≥ 4.5:1 |
| `sunset` | 落日余晖 | `45°` | `oklch(0.966 0.011 45)` | `oklch(0.530 0.140 38)` | `oklch(0.220 0.014 42)` | `oklch(0.750 0.120 45)` | Light `--primary` 由旧版 `0.62` 降至 `0.53` 保证白字 ≥ 4.5:1 |
| `lavender` | 暮紫熏衣 | `295°` | `oklch(0.966 0.010 295)` | `oklch(0.520 0.125 295)` | `oklch(0.218 0.016 292)` | `oklch(0.740 0.115 295)` | 极搭 `app.png` 藕荷色硬壳书封 `#BAADB6` |
| `midnight` | 午夜星蓝 | `255°` | `oklch(0.955 0.012 250)` | `oklch(0.480 0.115 235)` | `oklch(0.210 0.018 255)` | `oklch(0.700 0.110 220)` | 选 `midnight` 时默认首选 Dark 极客夜读，同时支持切换浅色雾蓝 |

> 注：旧版 `sakura.css` (`L=0.62`) 与 `sunset.css` (`L=0.62`) 主按钮在浅底配白字仅约 `3.4:1` 未达 WCAG AA，本次规范已显式校深至 `L=0.53~0.54`。

### 2.4 四级玻璃材质分层（L0–L3）与实体模式映射

```css
/* ==========================================================================
   Material Tiering: Glass (Default) vs Solid
   ========================================================================== */
:root[data-material="glass"][data-appearance="light"] {
  /* L0：画布基底（极轻柔静止氛围径向微光，禁止高对比霓虹渐变） */
  --canvas-backdrop:
    radial-gradient(60% 50% at 15% 10%, oklch(0.940 0.016 140 / 0.45) 0%, transparent 70%),
    radial-gradient(50% 45% at 88% 85%, oklch(0.935 0.022 38 / 0.38) 0%, transparent 72%),
    var(--background);

  /* L1：导航轨 / 侧边栏 / 移动端顶底栏 */
  --glass-l1-bg: oklch(0.962 0.006 75.4 / 0.76);
  --glass-l1-blur: blur(20px) saturate(115%);
  --glass-l1-border: oklch(0.644 0.029 333.5 / 0.22);
  --glass-l1-shadow: inset 0 1px 0 oklch(1 0 0 / 0.75), 0 4px 16px oklch(0.25 0.01 30 / 0.05);

  /* L2：笔记卡片 / 编辑器容器（高不透明度保证文字对比度，控制模糊开销） */
  --glass-l2-bg: oklch(0.991 0.003 84.6 / 0.90);
  --glass-l2-blur: blur(12px);
  --glass-l2-border: oklch(0.644 0.029 333.5 / 0.20);
  --glass-l2-shadow: inset 0 1px 0 oklch(1 0 0 / 0.85), 0 2px 10px oklch(0.25 0.01 30 / 0.04);

  /* L3：弹窗 / 抽屉 / Popover / 冲突解决框 */
  --glass-l3-bg: oklch(0.996 0.002 85.0 / 0.95);
  --glass-l3-blur: blur(24px) saturate(120%);
  --glass-l3-border: oklch(0.644 0.029 333.5 / 0.28);
  --glass-l3-shadow: inset 0 1px 0 oklch(1 0 0 / 0.92), 0 12px 32px oklch(0.22 0.01 30 / 0.12);
}

:root[data-material="glass"][data-appearance="dark"] {
  --canvas-backdrop:
    radial-gradient(55% 45% at 15% 12%, oklch(0.280 0.022 140 / 0.26) 0%, transparent 70%),
    radial-gradient(50% 45% at 85% 88%, oklch(0.270 0.024 35 / 0.20) 0%, transparent 72%),
    var(--background);

  --glass-l1-bg: oklch(0.235 0.006 266.0 / 0.78);
  --glass-l1-blur: blur(20px) saturate(115%);
  --glass-l1-border: oklch(1 0 0 / 0.10);
  --glass-l1-shadow: inset 0 1px 0 oklch(1 0 0 / 0.08), 0 4px 18px oklch(0 0 0 / 0.24);

  --glass-l2-bg: oklch(0.277 0.010 268.3 / 0.88);
  --glass-l2-blur: blur(12px);
  --glass-l2-border: oklch(1 0 0 / 0.09);
  --glass-l2-shadow: inset 0 1px 0 oklch(1 0 0 / 0.06), 0 2px 12px oklch(0 0 0 / 0.18);

  --glass-l3-bg: oklch(0.312 0.011 268.3 / 0.94);
  --glass-l3-blur: blur(24px) saturate(120%);
  --glass-l3-border: oklch(1 0 0 / 0.14);
  --glass-l3-shadow: inset 0 1px 0 oklch(1 0 0 / 0.10), 0 14px 36px oklch(0 0 0 / 0.38);
}

/* Solid 纯净纸感模式：完全去模糊、零半透明 */
:root[data-material="solid"] {
  --canvas-backdrop: var(--background);
  --glass-l1-bg: var(--sidebar);
  --glass-l1-blur: none;
  --glass-l1-border: var(--border);
  --glass-l1-shadow: none;

  --glass-l2-bg: var(--card);
  --glass-l2-blur: none;
  --glass-l2-border: var(--border);
  --glass-l2-shadow: 0 1px 2px oklch(0 0 0 / 0.04);

  --glass-l3-bg: var(--popover);
  --glass-l3-blur: none;
  --glass-l3-border: var(--border);
  --glass-l3-shadow: 0 10px 28px oklch(0 0 0 / 0.14);
}
```

> **渲染性能底线**：长列表笔记流中超过首屏可视范围的折叠态卡片，避免在滚动容器内部再嵌套过多独立 `backdrop-filter` 合成层；仅对**当前处于编辑态的卡片**、**L1 外壳**、**浮动胶囊**与 **L3 弹层**启用真实 `backdrop-filter`，普通静止卡片使用高不透 `--glass-l2-bg` 或 `content-visibility: auto` 优化滚动帧率。

### 2.5 排版、间距网格、圆角、层级与动效规范

```css
:root {
  /* 字体栈 */
  --font-sans: "Inter", -apple-system, BlinkMacSystemFont, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Noto Sans SC", system-ui, sans-serif;
  --font-serif: "Noto Serif SC", "Songti SC", Georgia, Cambria, serif;
  --font-mono: "JetBrains Mono", "SF Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;

  /* 圆角阶梯 */
  --radius-xs: 6px;      /* 标签 Chip、复选框、微徽章 */
  --radius-sm: 8px;      /* 按钮、输入框、菜单项 */
  --radius-md: 12px;     /* 笔记卡片、行内编辑器、设置分组 */
  --radius-lg: 16px;     /* 侧边栏容器、抽屉、浮层卡片 */
  --radius-xl: 20px;     /* 向导卡片、专注模式工作台、冲突弹窗 */
  --radius-pill: 9999px; /* 同步状态胶囊、浮动工具条 */

  /* 4px 基准间距 */
  --space-1: 4px;
  --space-2: 8px;
  --space-3: 12px;
  --space-4: 16px;
  --space-5: 20px;
  --space-6: 24px;
  --space-8: 32px;

  /* Z-Index 分层标准 */
  --z-base: 0;
  --z-sticky: 10;        /* 吸顶筛选栏、Explore 侧栏 */
  --z-nav: 20;           /* 桌面主导航、手机顶底栏 */
  --z-floating: 30;      /* 导图浮动胶囊、吸底编辑工具栏 */
  --z-backdrop: 40;      /* 专注模式/Modal 遮罩 */
  --z-overlay: 50;       /* Dialog / Sheet / Popover */
  --z-toast: 60;         /* 全局 Toast 通知 */

  /* 动效曲线与时长 */
  --ease-gentle: cubic-bezier(0.22, 1, 0.36, 1);
  --duration-fast: 150ms;
  --duration-normal: 200ms;
  --duration-panel: 240ms;
}
```

- **字号阶梯（Type Scale）**：
  - `Display / 向导主标题`：`24px / 1.35`（`font-semibold tracking-tight`）
  - `Page H1`：`20px / 1.4`（`font-semibold`）
  - `Section H2`：`16px / 1.45`（`font-medium`）
  - `Body（笔记阅读与输入正文）`：`15px / 1.7`（单栏推荐行宽 `680px`，`max-width: 70ch`）
  - `UI Control / 菜单 / 按钮`：`14px / 1.4`
  - `Meta / 时间戳 / 统计计数`：`12px / 1.35`（强制启用 `font-variant-numeric: tabular-nums`）

### 2.6 无障碍降级 CSS 规则与 WCAG AA 对比度核验

#### 强制无障碍降级 CSS

```css
/* 清晰聚焦环：严禁全局 * { outline: none } 隐藏键盘焦点 */
:focus-visible {
  outline: 2px solid var(--ring);
  outline-offset: 2px;
}

/* 降低透明度 / 增强对比度 / 强制色彩系统偏好兜底 */
@media (prefers-reduced-transparency: reduce), (prefers-contrast: more), (forced-colors: active) {
  :root[data-material="glass"] {
    --canvas-backdrop: var(--background);
    --glass-l1-bg: var(--sidebar);
    --glass-l2-bg: var(--card);
    --glass-l3-bg: var(--popover);
    --glass-l1-blur: none;
    --glass-l2-blur: none;
    --glass-l3-blur: none;
    --glass-l1-border: var(--input);
    --glass-l2-border: var(--input);
    --glass-l3-border: var(--input);
    --glass-l1-shadow: none;
    --glass-l2-shadow: none;
    --glass-l3-shadow: none;
  }
}

/* 高对比度偏好：边框加粗实线、文本对比度统一提升至 WCAG AAA (>= 7:1) */
@media (prefers-contrast: more) {
  :root[data-appearance="light"] {
    --foreground: oklch(0.180 0.005 30);      /* ~16:1 */
    --muted-foreground: oklch(0.360 0.010 30); /* >= 7.5:1 */
    --border: oklch(0.550 0.015 333);
    --input: oklch(0.450 0.015 333);
  }
  :root[data-appearance="dark"] {
    --foreground: oklch(0.980 0.002 75);      /* ~16:1 */
    --muted-foreground: oklch(0.840 0.006 70); /* >= 8.5:1 */
    --border: oklch(0.650 0.010 275);
    --input: oklch(0.750 0.012 275);
  }
}

@media (forced-colors: active) {
  .glass-surface {
    background-color: Canvas;
    color: CanvasText;
    border-color: CanvasText;
  }
  :focus-visible {
    outline-color: Highlight;
  }
}

@media (prefers-reduced-motion: reduce) {
  *, *::before, *::after {
    animation-duration: 0.01ms !important;
    animation-iteration-count: 1 !important;
    transition-duration: 0.01ms !important;
    scroll-behavior: auto !important;
  }
}
```

#### WCAG 2.1 AA 实测对比度核验表（标准：正文 ≥ 4.5:1，大文本/图标 ≥ 3.0:1）

| 组合场景 | 前景色 Hex | 合成背景色 Hex | 实测对比度 | 达标判定 |
| --- | --- | --- | --- | --- |
| 浅色正文 on 画布 | `#322B2A` | `#F5F2EE` | **12.42 : 1** | AAA 通过 |
| 浅色正文 on L2 玻璃卡 (90%) | `#322B2A` | `#FCFBF9`（合成） | **13.41 : 1** | AAA 通过 |
| 浅色次要元数据 on L2 卡 | `#6B6361` | `#FCFBF9` | **5.67 : 1** | AA 通过 |
| 浅色主按钮白字 on 灰绿嫩芽 | `#FFFFFF` | `#5F745B` | **5.08 : 1** | AA 通过 |
| 浅色嫩芽链接/图标 on L2 卡 | `#5F745B` | `#FCFBF9` | **4.91 : 1** | AA 通过 |
| 浅色暖桃文本（深值）on L2 卡 | `#9F5844` | `#FCFBF9` | **5.14 : 1** | AA 通过 |
| 浅色暖桃徽章深字 on `#EAB8A6` | `#3D241D` | `#EAB8A6` | **8.11 : 1** | AAA 通过 |
| 浅色危险按钮白字 | `#FFFFFF` | `#B54343` | **5.46 : 1** | AA 通过 |
| 浅色成功提示文本 on L2 卡 | `#3E6B47` | `#FCFBF9` | **5.97 : 1** | AA 通过 |
| 深色正文 on 画布 | `#EFECE8` | `#18191B` | **14.94 : 1** | AAA 通过 |
| 深色正文 on L2 玻璃卡 (88%) | `#EFECE8` | `#24262B`（合成） | **12.86 : 1** | AAA 通过 |
| 深色次要元数据 on L2 卡 | `#A8A4A0` | `#24262B` | **6.12 : 1** | AA 通过 |
| 深色主按钮黑字 on 柔绿嫩芽 | `#18191B` | `#95AB8E` | **7.12 : 1** | AAA 通过 |
| 深色嫩芽图标/链接 on L2 卡 | `#95AB8E` | `#24262B` | **6.12 : 1** | AA 通过 |
| 深色暖桃强调 on L2 卡 | `#EAB8A6` | `#24262B` | **8.58 : 1** | AAA 通过 |
| 深色危险按钮深字 on 柔红 | `#2B1111` | `#F08782` | **7.13 : 1** | AAA 通过 |

---

## 3. 品牌图标（`mokkinote/app.png`）与衍生资产工程规格

### 3.1 源图资产保护规范

- **唯一源文件**：`mokkinote/app.png`（`1254 × 1254 px`，`Format32bppArgb` 透明底，707,927 bytes，SHA-256 `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A`）。
- **物理主体实测边界**：非透明区域 `L=204, T=264, R=1048, B=1012`，有效内容宽 `844px`、高 `748px`（外围自带 16%–21% 透明留白）。
- **绝对禁令**：
  1. 严禁修改、覆盖、压缩或重绘 `mokkinote/app.png`。
  2. 严禁在 UI 中使用 `rounded-full`、`overflow-hidden` 圆形框或强阴影硬切出边缘（会削去猫耳尖与书本底角）。
  3. 严禁在 `≤48px` 小尺寸 Favicon 中直接 1:1 缩小整张 `1254×1254` 画布（会导致主体过小难以辨识）。

### 3.2 全端衍生图标规格表

所有衍生文件应由 `assets/branding/` 下的构建脚本从 `mokkinote/app.png`（只读前置校验 SHA-256）自动派生至唯一静态产出目录 **`web/public/icons/`**（同步对齐 `ARCHITECTURE.md` §4.4；建议 `@frontend` 在 `frontend-report.md §7.6` 将 `web/public/brand/` 统一收口为 `web/public/icons/`）：

| 资产名称 | 产出路径（`web/public/icons/`） | 尺寸与格式 | 裁剪 / 缩放 / 底色精确规格 |
| --- | --- | --- | --- |
| 浏览器多帧图标 | `favicon.ico` | 16×16 + 32×32 + 48×48（ICO） | **紧致裁剪**：取主体包围盒外扩 5% 正方形区域（约 `928×928` 居中裁剪，保留约 6% 边际）→ Lanczos3 下采样；**透明底** |
| 现代 PNG Favicon | `favicon-16x16.png`、`favicon-32x32.png` | 16×16、32×32 PNG-32 | 同上紧致裁剪；透明底 |
| Web UI 高清 Logo | `logo-128.webp`、`logo-256.webp` | 128×128、256×256 WebP | 保留约 10% 留白（主体占 ~80% 宽）；透明底；用于导航栏（32px）、登录/向导头（56px）、关于页（48px） |
| Apple Touch Icon | `apple-touch-icon.png` | 180×180 PNG-24（**无透明通道**） | 实底填充暖奶霜 `#FAF7F4`；主体占画布宽 76%（四边留白约 12%），防止 iOS 自动填黑底 |
| PWA 常规图标 | `pwa-192x192.png`、`pwa-512x512.png` | 192×192、512×512 PNG-32 | 透明底（或同色浅雾卡底），主体占画布宽 80%；`site.webmanifest` 声明 `"purpose": "any"` |
| PWA 自适应图标 | `pwa-maskable-512x512.png` | 512×512 PNG-24（**全幅实底**） | 实底填充 `#FAF7F4`；主体严控缩放在中心 **66%–68% 宽**（完全落于 W3C 80% 安全内切圆内）；`site.webmanifest` 声明 `"purpose": "maskable"` |
| 未来 Windows 端 | `mokkinote.ico` | 16/24/32/48/64/256px ICO | 16–32px 用紧致裁剪版，64–256px 用 8% 留白版；透明底 |
| 未来 macOS 端 | `AppIcon.icns` | 16~1024px | 符合 macOS Squircle 圆角背板：哑光暖白渐变背板（`#FCF9F6`→`#F1EBE5`），主体在背板内占 70% |
| 未来 Android 端 | `ic_launcher_foreground.png` / `background` | 108dp × 108dp（432×432px @xxxhdpi） | 前景层透明底，主体落于中心 `66dp` 安全圈内；背景层纯色 `#FAF7F4`（或夜间主题 `#24262B`） |
| 未来 iOS 端 | `AppIcon-1024.png` | 1024×1024 不透明 PNG | 同 `apple-touch-icon.png` 规范，实底 `#FAF7F4`，主体占 ~74% |

---

## 4. 统一基础组件规范

所有基础组件均基于 Radix UI 原语 + Tailwind CSS 变量构建，严格禁止页面内手写局部硬编码色值或 `outline-none` 覆盖：

| 组件 | 变体与尺寸 | 交互与无障碍规格 |
| --- | --- | --- |
| **Button** | `primary`（灰绿嫩芽实底）、`secondary`（柔和灰底）、`outline`（`--glass-l2-border` 描边）、`ghost`、`destructive`；尺寸 `sm(32px)` / `md(36px)` / `lg(40px)` / `icon(36/40px)` | 移动端主动作按钮最小高度/触控热区 `40px–44px`；支持 `loading` 态内嵌微旋图标并自动 `disabled` 防重复提交 |
| **Input & OTP Input** | 标准单行框（`h-10`，圆角 `8px`）、密码框（带安全显隐切换）、**6 位分格 OTP 输入框**（`40×48px` × 6 格，`tabular-nums`） | OTP 框必须使用 `type="text"` + `inputMode="numeric"` + `pattern="[0-9]*"` + `autocomplete="one-time-code"`（彻底修复旧版 `type="number"` 滚轮误改与前导零丢失），支持整串粘贴自动拆分与退格回跳 |
| **Glass Card** | `L2` 卡片（`padding: 16px 20px`、`radius: 12px`、`border: 1px solid var(--glass-l2-border)`） | 置顶笔记右上角显示暖桃书签角标（`--accent-warm`）；卡片仅在编辑或聚焦时加深边框至 `--primary/50`，不因悬停大幅位移 |
| **Modal / Sheet / Drawer** | `L3` 表面（`--glass-l3-bg` + `backdrop-filter: var(--glass-l3-blur)`），背景遮罩 `bg-black/25 backdrop-blur-[2px]` | 支持 `ESC` 关闭与焦点陷阱（Focus Trap）；不可丢弃的重要向导（如首次初始化恢复密钥确认）禁用点击遮罩误关 |
| **Popover / Dropdown** | `L3` 表面，最小内边距 `6px`，选项圆角 `6px`、高 `34px`（触控端 `40px`） | 完整上下键与 `Enter` 键盘选择；高危删除菜单项使用 `--destructive` 色文字并在顶部加分隔线 |
| **Tag Chip** | 默认胶囊底 + `#标签` 文案；支持旧版自定义正则配色（Tint 底色自动校准文本对比度） | **防窥模糊态（`blurContent`）**：受保护笔记正文施加 `filter: blur(8px)` 与半透明磨砂锁定浮标（“隐私标签保护 · 点击临时查看”），再次点击或切页自动恢复模糊 |
| **Toast / Banner** | 顶部居中浮动玻璃胶囊 Toast；页内警示 Banner（`info` / `warning` / `danger`） | 含 `role="status"`（提示）与 `role="alert"`（错误/离线/WAL 警告），长错误允许手动关闭与复制诊断细节 |
| **Sync Status Pill** | 常驻导航底部（桌面）或顶栏（移动）的微胶囊按钮（`data-testid="sync-status-pill"`） | **5 态明确视觉区分**：① `synced` 已同步（`--success` 静默小圆点）；② `syncing` 同步中（`--primary` 轻旋箭头）；③ `resyncing` 基线全量重建中（命中 `410 SYNC_CURSOR_EXPIRED` 时触发，展示旋转箭头 + “正在重建同步基线…”非阻断微提示）；④ `offline / pending` 离线或待传 N 条（`--warning` 计数徽章）；⑤ `conflict` 存在冲突 (N)（`--accent-warm` / `--destructive` 脉冲徽章，点击直接打开冲突解决弹窗队列） |
| **Empty / Loading / Error** | 统一容器，空状态可配极简线条小猫或嫩芽插画（单色 `currentColor`，不喧宾夺主）；Loading 采用静态柔和骨架屏；Error 带“重试”与“查看详情”按钮 | 禁止白屏或无提示卡死；离线读缓存或写失败给出明确可操作引导 |

---

## 5. 七大核心页面信息架构与三端响应式规范

断点标准（对齐 Tailwind 与 `useMediaQuery`）：
- **Mobile（手机端）**：`< 640px`（基准测试宽 `360px` / `390px`）
- **Tablet（平板端）**：`640px ~ 1023px`（基准测试宽 `768px`）
- **Desktop（桌面端）**：`≥ 1024px`（标准 `1024px`/`1280px`，宽屏 `≥ 1440px`/`1920px`）

### 5.1 全局外壳（App Shell）

- **Desktop（≥ 1024px）**：
  - 左侧主导航轨（`L1` 磨砂玻璃）：支持用户一键在 **展开态（`216px`，图标+中文/英文名称）** 与 **折叠态（`64px`，仅图标+Tooltip）** 间切换并持久化；底部常驻 `Sync Status Pill` + 个人头像菜单。
  - 一级导航收敛为首期核心模块：**全部笔记（Home）**、**思维导图（Mindmap）**、**附件媒体库（Attachments）**、**已归档（Archived）**、**系统设置（Settings）**；回收站/快捷筛选收于探索栏或次级入口。
- **Tablet（640px–1023px）**：
  - 主导航固定为 `64px` 折叠磨砂窄轨，释放水平宽度；探索栏（日历/标签/搜索）默认收纳至顶部抽屉触发钮，不再强占 `256px` 挤窄笔记流（彻底解决旧版 `768px` 双栏挤压痛点）。
- **Mobile（< 640px）**：
  - **顶部吸顶磨砂栏（`h-14` + `env(safe-area-inset-top)`）**：左侧当前页面标题（或品牌图标）+ 全局搜索按钮；右侧 `Sync Status Pill`（紧凑圆点/计数）+ 探索筛选抽屉按钮（日历/标签树）。
  - **底部固定磨砂 Tab Bar（`h-14` + `env(safe-area-inset-bottom)`）**：4 项固定入口——`笔记`、`导图`、`附件`、`设置`，或中央轻量暖绿 `+ 新建` 快捷按钮（遵循“单手拇指热区优先”）。
  - **移动端编辑器聚焦与 Bottom Tab Bar 互斥规则**：当 `<640px` 视口下 Markdown 编辑器、内联输入或大纲节点编辑框获得焦点（或检测到 `visualViewport.height` 因软键盘收窄超过 `120px`）时，**全局 Bottom Tab Bar 自动平滑隐藏（`display: none` / 移出视口）**，将底部热区完全让渡给软键盘吸底工具条，杜绝双底栏叠压；失焦/收起键盘后自动恢复显示。
  - **视口高度**：全面采用 `100dvh`（回退 `100svh`）与 `safe-area-inset-*`，移除旧版 `index.html` 中阻碍缩放的 `user-scalable=no`（保障无障碍双指放大需求）。

### 5.2 笔记流、详情页、标签树与活动日历

- **桌面布局**：`左侧导航` + `可收起 256px 探索栏（搜索框 + 实例级 IANA 时区活动热力日历 + 快捷筛选 + 多级嵌套标签树）` + `主阅读流（居中 max-w-[700px]）`。
- **卡片交互改进**：
  - 修复旧版 `MemoHeader` 悬停才出现 Reaction 按钮导致的触控盲区与横向跳动问题：将 Reaction 计数、双链计数、评论数与“编辑 / 分享 / 更多”收拢到**固定高度（`32px`）的轻量化卡片底栏**（桌面端保持柔和 60% 透明度，悬停提亮至 100%，不改变元素布局占位）。
  - 详情页（`/notes/:id`）：宽屏下主文居左（`max-w-[700px]`），右侧可选悬浮固定 `220px` **标题目录（TOC）+ 双向关联笔记与导图节点反链卡片**；下方挂载结构化评论树（严格区分主笔记与评论，不污染顶层笔记流）。
- **多端响应式**：平板与手机端隐藏固定探索栏，改由顶部搜索图标与筛选抽屉呼出日历/标签；卡片横向全宽（左右 `12px` 内边距）。

### 5.3 Markdown 编辑器（CodeMirror 6 + 实时分栏预览）

- **桌面端（≥ 1024px）**：
  - **顶部轻撰写卡片**：默认显示简洁精干格式工具条（标题、加粗、斜体、删除线、清单/任务、引用、代码块、表格模板、链接、图片/附件上传、录音按钮）+ **视图模式三态开关（`纯源码` / `左右分栏预览` / `纯预览`）** + 专注全屏按钮。
  - 保留旧版高效键盘习惯：`Ctrl/Cmd + Enter` 快速保存、`/` 斜杠命令浮层、`#` 标签联想弹窗、列表自动续行、粘贴 URL 自动转 Markdown 链接、拖拽上传占位与失败重传。
  - **专注模式（Focus Mode）**：居中 `max-w-5xl`（`1024px`）`L2/L3` 磨砂玻璃双栏工作台，支持左写右实时渲染 GFM 表格、KaTeX 公式、Mermaid 图表（同步跟随滚动），底部状态栏显示字数、`tabular-nums` 时间与自动草稿状态。
- **平板 / 手机端（< 1024px / < 640px）**：
  - 分栏模式自动退化为顶部的 **`编辑 | 预览`** 双 Tab 切换。
  - 监听 `window.visualViewport`：手机端软键盘弹出时，全局 Bottom Tab Bar 自动让位隐藏，将轻量横向滚动快捷条（`#`、`[]`、`**`、`` ` ``、图片、录音、完成/保存）紧贴吸底于软键盘正上方；所有格式按钮采用 `onPointerDown={e => e.preventDefault()}`，点击时不失焦、不引起软键盘反复闪烁。
  - **编辑中远端变更非阻断预警**：当本地存在未保存修改（`isDirty === true`）且 `SyncEngine` 收到同一文档的远端更新事件时，编辑器顶部展示柔和的 `--warning` 提示条（“其他设备已更新此文档，保存时将进入对比合并”），绝不静默覆盖用户正在敲击的内容。

### 5.4 传统层级式思维导图工作区（`/mindmap`）

严格定位为**类 XMind 传统层级树状思维导图**（非自由无限涂鸦白板），作为独立文档列表与全画布工作区运行：

- **工作区入口与列表态**：支持新建导图、搜索、重命名、关联笔记计数预览、删除（进回收站）与导出菜单。
- **桌面端全画布工作区（≥ 1024px）**：
  - 进入具体导图编辑态时**隐藏笔记探索侧栏**，保留 `64px` 极简主导航（可折叠为全屏），释放最大画布空间。
  - **顶部浮动磨砂工具胶囊（L3）**：返回列表 / 导图标题（行内改名） / 自动保存与 `revision` 同步状态 / 布局方向切换（`向右展开` | `左右均衡`） / 缩放滑块（25%–200% + 一键适应画布居中） / `大纲视图` 抽屉开关 / `导出（PNG / SVG / Markdown 大纲 / JSON）`。
  - **画布交互**：经典圆角节点卡片 + 平滑三次贝塞尔连线；中心根节点（微放大 + `--primary` 柔绿边框）；子节点折叠计数徽章（如 `+4`）；支持**鼠标拖拽节点重组父子/同级排序**（实时显示柔和虚线投放落点预览）。
  - **核心键盘快捷键（高效率基线）**：
    - `Tab`：为选中节点添加子节点
    - `Enter`：添加同级节点（在编辑态确认提交）
    - `F2` / 双击：进入节点文本编辑（纯文本 DOM 绑定，防 XSS）
    - `Space`：折叠/展开当前分支
    - `Delete / Backspace`：删除节点（带撤销支持）
    - `Ctrl/Cmd + Z` / `Ctrl/Cmd + Shift + Z`：多步撤销 / 重做
  - **节点关联笔记侧抽屉**：节点右上角如有关联笔记则显示暖桃小书签徽章（如 `📎2`）；点击徽章从右侧滑出 `340px` `L3` 磨砂抽屉，支持搜索绑定已有笔记、预览笔记摘要、或点击跳转至笔记详情。
    - **失效关联笔记降级徽章样式**：若关联笔记已归档（`status === "archived"`），摘要卡右上角展示灰雾胶囊标签 **`已归档`**；若关联笔记已软删或彻底删除（`deleted`），卡片降级展示虚线边框 + 删除线标题 + `--muted-foreground` **`笔记已删除`** 标记及一键 **`解除关联`** 按钮，绝不报错阻断导图加载。
- **平板与手机端降级策略**：
  - **平板端（640–1023px）**：支持触控拖拽平移画布、双指捏合缩放、点击节点弹出紧凑悬浮操作条（+子级 / +同级 / 编辑 / 折叠 / 关联笔记 / 删除）。
  - **手机端（< 640px）**：默认直接渲染 **可折叠传统层级大纲树视图（Hierarchical Outline Tree）**，支持缩进按钮、一键添子/同级节点、上下调序、编辑备注与绑定笔记；顶部提供 **`大纲 | 画布预览`** 切换开关，切至画布时支持流畅的双指缩放与拖拽只读浏览全景，避开小屏拖拽连线的极高误操作率。

### 5.5 附件与媒体库（`/attachments`）

- **结构布局**：顶部筛选条（Tab：`全部` / `图片视频` / `文档` / `录音与音频` + 搜索 + “清理未引用附件”触发按钮），主体按月份时间线分组。
- **静态加密状态可视规范（对应 `SECURITY.md` S8–S11）**：
  - 默认未加密态下，卡片保持清爽无多余锁标；当管理员开启附件静态加密或存在已加密附件时，媒体缩略图右下角与文档行右侧展示统一 **加密状态微标**：
    - `encrypted`：小巧实心锁图标（`--primary` 灰绿，提示“已静态加密”）
    - `encrypting` / `decrypting`：微旋转同步锁（`--warning` 琥珀，提示“正在迁移中”）
    - `plain`（混合过渡期）：浅灰开锁徽标
  - 开启静态加密后，图片预览与音频播放器通过受权流式端点（短期单附件 `mediaTicket` 或鉴权请求）与内存管理渲染（`Blob` 卸载即释放），页面不展示任何本地明文缩略图缓存路径提示。
  - **缺失文件降级标识（`blobStatus === "missing_blob"`）**：对迁移后底层文件缺失的记录，缩略图槽位显示柔和灰虚线占位框 + 断链图标 + **`原文件缺失`** 警示徽章（支持查看元数据或手动清理），绝不显示浏览器破图图标。
- **三端布局**：桌面 `3–5` 列自适应瀑布/等高方格；平板 `3` 列；手机 `2` 列方格（文档与音频为单行卡片）。音频行内嵌紧凑波形进度条（支持开启加密后的 HTTP `206 Range` 拖动进度）。
- **系统设置内的“附件静态加密开关”UI**：位于管理员设置 → 存储与安全。切换开关时弹出**二次确认框**（明示耗时与中断续跑安全机制）；执行期间卡片内显示持久化进度条（已完成数 / 总数 / 失败重试按钮），刷新页面可恢复查看进度。

### 5.6 首次管理员初始化向导 & TOTP 2FA 登录/设置

#### A. 首次管理员初始化向导（`/setup`）

当服务端检测到实例尚未初始化（`instance_bootstrap` 为空）时，全局路由守卫自动拦截并引导进入居中单卡磨砂向导（`max-w-[460px]`，顶部居中呈现原比例 `app.png` 56×56 + “欢迎来到默栖 MokkiNote”）：

1. **Step 1：校验初始化凭证（Setup Token）**：输入框提示“请填写服务端控制台或本地引导文件输出的一次性 Setup Token”，防未授权并发抢注（若竞态已被初始化，明确提示“实例已完成初始化，将跳转登录页”）。
2. **Step 2：创建唯一管理员账号**：用户名（合规字符校验）、显示名称、高强度密码（实时强度指示，提示服务端采用 Argon2id 哈希）、确认密码；下方明确标注“个人自托管模式默认关闭公开注册”。
3. **Step 3：静态加密与恢复密钥强制确认（呼应 S6）**：
   - 若服务端启用了 SQLCipher 静态加密，界面使用 `--warning` 警戒柔框展示离线恢复密钥提示（或引导下载/抄写初始化核验凭据），并设置**不可跳过的复选框**：“我已知晓：丢失数据库密钥与恢复密钥将导致加密数据永久不可恢复”。
   - 点击完成提交后，永久失效初始化向导并直接签发管理员会话进入主页。

#### B. TOTP 2FA 登录与个人安全设置

- **登录页（`/auth/signin`）**：
  - 居中 `max-w-[400px]` `L2/L3` 玻璃卡片，顶部无裁剪原图 Logo + 站点名，无公开注册入口（仅管理员登录后可在设置管理账号）。
  - **两步原地平滑切换**：账密校验返回 `2FA Required` 后，卡片高度平滑过渡至 6 位分格 OTP 输入框 + “使用一次性恢复码”文字切换链接 + “返回重新输入账号”；触发限流时展示清晰的倒计时冷却提示。
- **个人设置 → 双因素认证（`/settings#security`）**：
  - 未开启：一键“启用 2FA”弹窗 → 展示高精度 SVG 二维码 + 可点击复制的明文 Base32 Secret（附“请勿截图上传公开云盘”轻提示）→ 输入 6 位动态码完成校验。
  - **恢复码展示阶段（不可点遮罩关闭）**：高对比红框警告（“恢复码仅展示这一次”）+ 10 组等宽 `tabular-nums` 恢复码网格 + `复制全部` / `下载 .txt` 按钮 + 勾选“我已妥善保存”后方能解锁“完成”按钮。
  - 已开启状态支持查看剩余恢复码数量（不回显明文）、重新生成恢复码（需验证当前 TOTP）与关闭 2FA。

### 5.7 Web 端 `mymemos` 5 步数据迁移向导与多设备 `409 Conflict` 冲突弹窗

#### A. Web 端 `mymemos` 数据迁移向导（`/settings#migration` 或 `/migrate`）

针对管理员提供的居中宽向导卡（桌面 `max-w-3xl`，顶部 5 步水平步进条；手机端顶部简化为 `步骤 X / 5`）：

1. **Step 1 · 导入源选择与只读声明 + 客户端 WAL 探测**：
   - 切换两种模式：① **上传快照包/三件套**（4 MiB 分片并发上传，带 `X-Chunk-SHA256` 校验，支持 `.db` + 同名 `-wal` + `-shm` 及可选附件压缩包）；② **服务端受限本地路径模式**（输入目录路径）。
   - 页面显著位置展示安全承诺条：**“服务端将把源库三件套复制至隔离沙盒后只读解析，绝不改动或写入您的原始文件；若缺失 `-wal` 文件将主动发出一致性风险告警。”**
   - **WAL 缺失不可跳过高危告警弹窗**：选择 `.db` 时前端只读探测前 32 字节（或服务端预检返回 `walMissingWarning: true`），若处于 WAL 模式（字节 `18/19 == 2`）且缺少 `-wal` 文件，强制弹出高危警告 Modal（禁用点击遮罩关闭）——主按钮为 **`补充选择 -wal / -shm`**，仅在显式勾选 **`我已确认原库已执行过 checkpoint 或自愿承担近期笔记丢失风险`** 后才解锁继续（对应 `execute.acknowledgeWalWarning = true`）。
2. **Step 2 · 预检盘点（Dry-Run）与风险提示**：
   - 若检测到无 `-wal` 或非正常关机迹象，弹出醒目确认提示（允许用户返回补齐 `-wal`/`-shm` 或确认继续）。
   - 分卡片展示扫描结果：识别到的旧 Schema 版本、笔记数（含评论数）、标签与标签样式数、附件数（按 DB/LOCAL/S3/EXTERNAL 分类）、2FA 配置状态、待归档扩展数据（如 AI 配置/Chouchou 扩展表等）。
3. **Step 3 · 账号与旧分享策略映射**：
   - **单用户旧库**：默认“归属当前新管理员（完整保留原创建时间与元数据）”。
   - **多用户旧库**：逐个列出旧用户，为每个用户选择映射为 **`归集到新管理员`** 或 **`创建为锁定态受限用户`**。
   - **旧分享链接（`memo_share`）**：默认勾选 **`全部导入为禁用态（推荐，避免旧链接意外公开）`**，可选“保持原有效分享状态”。
   - 明确声明：“旧密码、旧会话令牌、个人访问令牌与明文外部密钥出于安全隔离不会迁移。”
4. **Step 4 · 迁移执行与断点重连**：
   - 展示分阶段实时进度条（复制校验 → 结构解析 → 笔记/标签/导图关联导入 → 附件流式校验写入 → 索引重建与收尾）。
   - 持久化 `jobId` 至 URL 查询参数与本地状态，即使浏览器刷新或短暂断网，重新打开即可无缝恢复追踪同一个迁移任务，严禁重复创建导入作业。
5. **Step 5 · 完整性校验报告**：
   - 以“绿色通过 / 琥珀告警 / 红色缺失”清晰汇总：**源表统计 vs 落库统计**（笔记、评论、标签、附件、缺失附件清单、未知/扩展归档条目数、幂等跳过条数）。
   - 提供 `下载完整性报告 (.json / .md)` 与 `前往笔记流查看` 按钮。

#### B. 多设备同步 `409 Conflict` 冲突解决弹窗

当客户端带 `If-Match` / `expectedRevision` 提交修改遭到服务端 `409 REVISION_CONFLICT` 拒绝（响应 `details` 携带 `serverRevision`、`serverSnapshot`，说明另一台设备已抢先更新了该笔记或思维导图）时，系统**绝不静默覆盖任何一方**，立即将该文档加入同步冲突队列并弹出模态决策窗（桌面 `max-w-4xl`，`L3` 磨砂浮层，禁用点击遮罩误关）：

- **弹窗顶部**：冲突对象标题（普通笔记 / 思维导图） + 状态警徽 + 明确说明文案（“此内容已在另一设备更新，请选择处理方式，您的本地修改已安全暂存”）。
- **主体对比区**：
  - **桌面端（左右双栏）**：左栏 **“我的本地修改”**（标注本地最后编辑时间），右栏 **“服务端最新版本”**（标注服务端 `revision` 与更新时间）；中间或行内以柔和绿（新增）/ 柔和红（删减）高亮 Markdown 差异，提供 **`仅看差异 | 查看全文`** 开关；思维导图冲突则并排展示 **节点增删改结构树对比摘要**。
  - **手机端（< 640px）**：改为 **`本地修改 | 服务端最新`** 顶部 Segmented 切换（附“差异对比”开关），保障小屏可读性。
- **底部强区分三选一操作区**（手机端全宽垂直堆叠）：
  1. **`保留我的本地版本`**（强制以最新服务端 `revision` 为基准覆盖写入本地内容 — `Outline` 按钮）
  2. **`采纳服务端版本`**（放弃本次本地修改，拉取并应用服务端内容 — `Outline` 按钮）
  3. **`保留双方（本地另存为新笔记/新导图）`（推荐防丢）**（`Primary` 按钮：服务端保持最新原件，同时把本地修改自动创建为带有 `[冲突副本]` 前缀的独立新文档，彻底消除数据丢失焦虑）
