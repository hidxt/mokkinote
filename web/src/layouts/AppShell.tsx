import {
  Archive,
  DatabaseBackup,
  FileText,
  GitBranch,
  Globe,
  LogOut,
  Palette,
  PanelLeftClose,
  PanelLeftOpen,
  Paperclip,
  Settings,
  Sparkles,
} from "lucide-react";
import { useState } from "react";
import { NavLink, Outlet, useNavigate } from "react-router-dom";
import { Button, SyncStatusPill } from "@/components/ui";
import { useLocaleStore, useT } from "@/i18n";
import { cn } from "@/lib/cn";
import { useAuthStore } from "@/stores/authStore";
import { useConflictStore } from "@/stores/conflictStore";
import { useThemeStore } from "@/stores/themeStore";
import {
  type AppearancePreference,
  type MaterialPreference,
  type PaletteId,
  VALID_APPEARANCES,
  VALID_MATERIALS,
  VALID_PALETTES,
} from "@/utils/theme";

const SIDEBAR_COLLAPSED_KEY = "mokki:sidebar-collapsed";

function readInitialCollapsed(): boolean {
  try {
    return localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === "1";
  } catch {
    return false;
  }
}

export function ThemeQuickControls({ compact = false }: { compact?: boolean }) {
  const t = useT();
  const { appearance, material, palette, setAppearance, setMaterial, setPalette } = useThemeStore();

  return (
    <div className={cn("grid gap-2", compact ? "grid-cols-1" : "grid-cols-1 sm:grid-cols-3")}>
      <label className="flex flex-col gap-1 text-[12px] text-[var(--muted-foreground)]">
        <span>{t("theme.appearance")}</span>
        <select
          data-testid="theme-appearance-select"
          aria-label={t("theme.appearance")}
          value={appearance}
          onChange={(e) => setAppearance(e.target.value as AppearancePreference)}
          className="h-9 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-2 text-[13px] text-[var(--foreground)]"
        >
          {VALID_APPEARANCES.map((item) => (
            <option key={item} value={item}>
              {t(`theme.appearance.${item}`)}
            </option>
          ))}
        </select>
      </label>

      <label className="flex flex-col gap-1 text-[12px] text-[var(--muted-foreground)]">
        <span>{t("theme.material")}</span>
        <select
          data-testid="theme-material-select"
          aria-label={t("theme.material")}
          value={material}
          onChange={(e) => setMaterial(e.target.value as MaterialPreference)}
          className="h-9 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-2 text-[13px] text-[var(--foreground)]"
        >
          {VALID_MATERIALS.map((item) => (
            <option key={item} value={item}>
              {t(`theme.material.${item}`)}
            </option>
          ))}
        </select>
      </label>

      <label className="flex flex-col gap-1 text-[12px] text-[var(--muted-foreground)]">
        <span>{t("theme.palette")}</span>
        <select
          data-testid="theme-palette-select"
          aria-label={t("theme.palette")}
          value={palette}
          onChange={(e) => setPalette(e.target.value as PaletteId)}
          className="h-9 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-2 text-[13px] text-[var(--foreground)]"
        >
          {VALID_PALETTES.map((item) => (
            <option key={item} value={item}>
              {t(`theme.palette.${item}`)}
            </option>
          ))}
        </select>
      </label>
    </div>
  );
}

export function AppShell() {
  const t = useT();
  const navigate = useNavigate();
  const locale = useLocaleStore((s) => s.locale);
  const setLocale = useLocaleStore((s) => s.setLocale);
  const user = useAuthStore((s) => s.user);
  const syncStatus = useAuthStore((s) => s.syncStatus);
  const conflictCount = useAuthStore((s) => s.conflictCount);
  const logout = useAuthStore((s) => s.logout);

  const [collapsed, setCollapsed] = useState<boolean>(readInitialCollapsed);
  const [themeDrawerOpen, setThemeDrawerOpen] = useState(false);

  const toggleCollapsed = () => {
    setCollapsed((prev) => {
      const next = !prev;
      try {
        localStorage.setItem(SIDEBAR_COLLAPSED_KEY, next ? "1" : "0");
      } catch {
        // Ignore storage errors
      }
      return next;
    });
  };

  const handleLogout = async () => {
    await logout();
    navigate("/auth/signin", { replace: true });
  };

  const handleSyncPillClick = () => {
    if (conflictCount > 0) {
      useConflictStore.getState().openModal();
      return;
    }
    window.dispatchEvent(new CustomEvent("mokki:sync-now"));
  };

  const navItems = [
    { to: "/", label: t("nav.notes"), icon: FileText, end: true },
    { to: "/niannian", label: t("nav.niannian"), icon: Sparkles, end: false },
    { to: "/mindmaps", label: t("nav.mindmap"), icon: GitBranch, end: false },
    { to: "/attachments", label: t("nav.attachments"), icon: Paperclip, end: false },
    { to: "/archived", label: t("nav.archived"), icon: Archive, end: false },
    ...(user?.role === "ADMIN"
      ? [{ to: "/migration", label: t("nav.migration"), icon: DatabaseBackup, end: false }]
      : []),
    { to: "/settings", label: t("nav.settings"), icon: Settings, end: false },
  ];

  const mobileTabs = [
    { to: "/", label: t("nav.notes"), icon: FileText, end: true },
    { to: "/niannian", label: t("nav.niannian"), icon: Sparkles, end: false },
    { to: "/mindmaps", label: t("nav.mindmap"), icon: GitBranch, end: false },
    { to: "/attachments", label: t("nav.attachments"), icon: Paperclip, end: false },
    { to: "/settings", label: t("nav.settings"), icon: Settings, end: false },
  ];

  return (
    <div className="min-h-dvh w-full flex flex-col sm:flex-row">
      {/* Desktop (>=1024px expandable 216px/64px) & Tablet (640-1023px compact 64px rail) */}
      <aside
        data-testid="app-sidebar-nav"
        aria-label="Primary navigation"
        className={cn(
          "glass-nav glass-surface hidden sm:flex sticky top-0 h-dvh shrink-0 flex-col justify-between border-r border-[var(--glass-l1-border,var(--sidebar-border))] z-[var(--z-nav,20)]",
          "transition-[width] duration-[var(--duration-normal)]",
          collapsed ? "w-16" : "w-16 lg:w-[216px]",
        )}
      >
        <div className="flex flex-col gap-2 p-2.5">
          {/* Brand header — original aspect ratio PNG, NEVER rounded-full */}
          <div className={cn("flex items-center gap-2.5 px-1.5 py-2", collapsed ? "justify-center" : "justify-center lg:justify-between")}>
            <div className="flex items-center gap-2.5 min-w-0">
              <img
                src="/icons/logo-64.png"
                alt="MokkiNote"
                width={32}
                height={32}
                draggable={false}
                className="size-8 shrink-0 object-contain select-none"
              />
              {!collapsed && (
                <div className="hidden lg:flex flex-col min-w-0 leading-tight">
                  <span className="text-[15px] font-semibold tracking-tight text-[var(--foreground)] truncate">
                    {t("brand.name")}
                  </span>
                  <span className="text-[11px] text-[var(--muted-foreground)] truncate">{t("brand.subtitle")}</span>
                </div>
              )}
            </div>

            <button
              type="button"
              onClick={toggleCollapsed}
              aria-label={collapsed ? t("common.expand") : t("common.collapse")}
              title={collapsed ? t("common.expand") : t("common.collapse")}
              className="hidden lg:inline-flex size-8 items-center justify-center rounded-[var(--radius-sm)] text-[var(--muted-foreground)] hover:bg-[var(--sidebar-accent)] hover:text-[var(--sidebar-accent-foreground)] cursor-pointer"
            >
              {collapsed ? <PanelLeftOpen className="size-4" /> : <PanelLeftClose className="size-4" />}
            </button>
          </div>

          <nav className="mt-2 flex flex-col gap-1">
            {navItems.map(({ to, label, icon: Icon, end }) => (
              <NavLink
                key={to}
                to={to}
                end={end}
                title={label}
                aria-label={label}
                className={({ isActive }) =>
                  cn(
                    "flex h-10 items-center gap-3 rounded-[var(--radius-sm)] px-2.5 text-[14px] font-medium transition-colors duration-[var(--duration-fast)]",
                    collapsed ? "justify-center" : "justify-center lg:justify-start",
                    isActive
                      ? "bg-[var(--sidebar-accent)] text-[var(--sidebar-accent-foreground)]"
                      : "text-[var(--sidebar-foreground)] hover:bg-[var(--sidebar-accent)]/60 hover:text-[var(--sidebar-accent-foreground)]",
                  )
                }
              >
                <Icon className="size-[18px] shrink-0" aria-hidden="true" />
                {!collapsed && <span className="hidden lg:inline truncate">{label}</span>}
              </NavLink>
            ))}
          </nav>
        </div>

        {/* Bottom status, quick theme popover & account actions */}
        <div className="flex flex-col gap-2 border-t border-[var(--glass-l1-border,var(--sidebar-border))] p-2.5">
          <div className={cn("flex items-center", collapsed ? "justify-center" : "justify-center lg:justify-start")}>
            <SyncStatusPill
              status={syncStatus}
              conflictCount={conflictCount}
              compact={collapsed}
              onClick={handleSyncPillClick}
              className="lg:flex"
            />
          </div>

          <div className={cn("flex items-center gap-1", collapsed ? "flex-col" : "flex-col lg:flex-row lg:justify-between")}>
            <Button
              variant="ghost"
              size="icon"
              aria-label={t("theme.palette")}
              title={t("theme.palette")}
              onClick={() => setThemeDrawerOpen((v) => !v)}
            >
              <Palette className="size-4" aria-hidden="true" />
            </Button>

            <Button
              variant="ghost"
              size="icon"
              aria-label={t("common.language")}
              title={t("common.language")}
              onClick={() => setLocale(locale === "zh-Hans" ? "en" : "zh-Hans")}
            >
              <Globe className="size-4" aria-hidden="true" />
            </Button>

            <Button
              variant="ghost"
              size="icon"
              aria-label={t("common.logout")}
              title={t("common.logout")}
              onClick={() => void handleLogout()}
            >
              <LogOut className="size-4" aria-hidden="true" />
            </Button>
          </div>

          {!collapsed && user && (
            <div className="hidden lg:flex items-center justify-between px-1.5 pt-1 text-[12px] text-[var(--muted-foreground)]">
              <span className="truncate font-medium text-[var(--foreground)]">{user.displayName || user.username}</span>
              <span className="shrink-0 uppercase text-[10px] tracking-wider">{user.role}</span>
            </div>
          )}
        </div>
      </aside>

      {/* Mobile Top Sticky Glass Bar (<640px) */}
      <header className="glass-nav glass-surface sm:hidden sticky top-0 z-[var(--z-nav,20)] pt-safe border-b border-[var(--glass-l1-border,var(--border))]">
        <div className="flex h-14 items-center justify-between px-4">
          <div className="flex items-center gap-2.5 min-w-0">
            <img
              src="/icons/logo-64.png"
              alt="MokkiNote"
              width={28}
              height={28}
              draggable={false}
              className="size-7 shrink-0 object-contain select-none"
            />
            <span className="text-[16px] font-semibold tracking-tight truncate">{t("brand.name")}</span>
          </div>
          <div className="flex items-center gap-1.5">
            <SyncStatusPill status={syncStatus} conflictCount={conflictCount} compact onClick={handleSyncPillClick} />
            <Button
              variant="ghost"
              size="icon"
              aria-label={t("theme.palette")}
              onClick={() => setThemeDrawerOpen((v) => !v)}
            >
              <Palette className="size-4" aria-hidden="true" />
            </Button>
          </div>
        </div>
      </header>

      {/* Quick Theme Popover Drawer */}
      {themeDrawerOpen && (
        <div className="fixed right-4 top-16 sm:bottom-4 sm:top-auto sm:left-[228px] sm:right-auto z-[var(--z-overlay,50)] w-[min(320px,calc(100vw-2rem))]">
          <div className="glass-popover glass-surface rounded-[var(--radius-lg)] p-4 space-y-3">
            <div className="flex items-center justify-between">
              <span className="text-[14px] font-semibold">{t("theme.palette")}</span>
              <button
                type="button"
                onClick={() => setThemeDrawerOpen(false)}
                className="text-[12px] text-[var(--muted-foreground)] hover:text-[var(--foreground)] cursor-pointer"
              >
                {t("common.cancel")}
              </button>
            </div>
            <ThemeQuickControls compact />
          </div>
        </div>
      )}

      {/* Main Content Area */}
      <main className="min-w-0 flex-1 px-4 py-5 pb-24 sm:px-6 sm:py-6 sm:pb-8">
        <div className="mx-auto w-full max-w-5xl">
          <Outlet />
        </div>
      </main>

      {/* Mobile Fixed Bottom Glass Tab Bar (<640px, safe-area aware; hidden when .mokki-keyboard-open) */}
      <nav
        data-testid="app-mobile-tabbar"
        aria-label="Mobile navigation"
        className="mokki-bottom-tabs glass-nav glass-surface sm:hidden fixed inset-x-0 bottom-0 z-[var(--z-nav,20)] border-t border-[var(--glass-l1-border,var(--border))] pb-safe"
      >
        <div className="grid h-14 grid-cols-5">
          {mobileTabs.map(({ to, label, icon: Icon, end }) => (
            <NavLink
              key={to}
              to={to}
              end={end}
              className={({ isActive }) =>
                cn(
                  "flex flex-col items-center justify-center gap-0.5 text-[11px] font-medium transition-colors",
                  isActive ? "text-[var(--primary)]" : "text-[var(--muted-foreground)]",
                )
              }
            >
              <Icon className="size-5" aria-hidden="true" />
              <span className="truncate">{label}</span>
            </NavLink>
          ))}
        </div>
      </nav>
    </div>
  );
}
