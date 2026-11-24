import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Check,
  Copy,
  Download,
  KeyRound,
  Laptop,
  Palette,
  Plus,
  RefreshCw,
  Server,
  Shield,
  Tag,
  Trash2,
} from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { type FormEvent, useEffect, useState } from "react";
import { notesApi } from "@/api/notes";
import { settingsApi, type TwoFactorSetupResponse } from "@/api/settings";
import { StorageEncryptionPanel } from "@/components/attachments/StorageEncryptionPanel";
import { AIProvidersPanel } from "@/components/settings/AIProvidersPanel";
import { Alert, Button, GlassCard, Input, OtpInput, toast } from "@/components/ui";
import { type Locale, useLocaleStore, useT } from "@/i18n";
import { ThemeQuickControls } from "@/layouts/AppShell";
import { cn } from "@/lib/cn";
import { useAuthStore } from "@/stores/authStore";

type SettingsTab = "appearance" | "security" | "sessions" | "tags" | "admin";

const COMMON_TIMEZONES = [
  "Asia/Shanghai",
  "Asia/Tokyo",
  "Asia/Singapore",
  "UTC",
  "Europe/London",
  "Europe/Berlin",
  "America/New_York",
  "America/Los_Angeles",
];

function downloadTextFile(filename: string, content: string) {
  const blob = new Blob([content], { type: "text/plain;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}

export function SettingsPage() {
  const t = useT();
  const queryClient = useQueryClient();
  const user = useAuthStore((s) => s.user);
  const locale = useLocaleStore((s) => s.locale);
  const setLocale = useLocaleStore((s) => s.setLocale);

  const [tab, setTab] = useState<SettingsTab>("appearance");

  // 2FA state
  const [setupData, setSetupData] = useState<TwoFactorSetupResponse | null>(null);
  const [totpCode, setTotpCode] = useState("");
  const [freshRecoveryCodes, setFreshRecoveryCodes] = useState<string[] | null>(null);
  const [disablePassword, setDisablePassword] = useState("");
  const [disableCode, setDisableCode] = useState("");
  const [regenCode, setRegenCode] = useState("");
  const [twoFaBusy, setTwoFaBusy] = useState(false);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  // PAT state
  const [patName, setPatName] = useState("");
  const [patDays, setPatDays] = useState("90");
  const [newPatSecret, setNewPatSecret] = useState<string | null>(null);
  const [patBusy, setPatBusy] = useState(false);

  // Tag Style state
  const [tagPattern, setTagPattern] = useState("");
  const [tagColor, setTagColor] = useState("#2f7a68");
  const [tagBlur, setTagBlur] = useState(false);
  const [tagBusy, setTagBusy] = useState(false);

  // Admin settings state
  const [siteTitle, setSiteTitle] = useState("");
  const [siteDesc, setSiteDesc] = useState("");
  const [timezone, setTimezone] = useState("Asia/Shanghai");
  const [maxUploadMb, setMaxUploadMb] = useState("50");
  const [adminSaving, setAdminSaving] = useState(false);

  const twoFaQuery = useQuery({
    queryKey: ["2fa-status"],
    enabled: tab === "security",
    queryFn: ({ signal }) => settingsApi.twoFactor.getStatus(signal).then((r) => r.data),
  });

  const sessionsQuery = useQuery({
    queryKey: ["sessions"],
    enabled: tab === "sessions",
    queryFn: ({ signal }) => settingsApi.sessions.list(signal).then((r) => r.data.items),
  });

  const patsQuery = useQuery({
    queryKey: ["pats"],
    enabled: tab === "sessions",
    queryFn: ({ signal }) => settingsApi.tokens.list(signal).then((r) => r.data.items),
  });

  const tagStylesQuery = useQuery({
    queryKey: ["tag-styles"],
    enabled: tab === "tags",
    queryFn: ({ signal }) => notesApi.listTagStyles(signal).then((r) => r.data.items),
  });

  const adminSettingsQuery = useQuery({
    queryKey: ["admin-settings"],
    enabled: tab === "admin" && user?.role === "ADMIN",
    queryFn: ({ signal }) => settingsApi.adminSettings.get(signal).then((r) => r.data),
  });

  useEffect(() => {
    const d = adminSettingsQuery.data;
    if (!d) return;
    setSiteTitle(d.siteTitle);
    setSiteDesc(d.siteDescription);
    setTimezone(d.instanceTimezone);
    setMaxUploadMb(String(d.maxUploadSizeMb));
  }, [adminSettingsQuery.data]);

  const copyString = async (key: string, value: string) => {
    await navigator.clipboard?.writeText(value);
    setCopiedKey(key);
    setTimeout(() => setCopiedKey(null), 1500);
  };

  // --- 2FA Handlers ---
  const handleStart2FaSetup = async () => {
    setTwoFaBusy(true);
    try {
      const res = await settingsApi.twoFactor.setup();
      setSetupData(res.data);
      setTotpCode("");
      setFreshRecoveryCodes(null);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setTwoFaBusy(false);
    }
  };

  const handleEnable2Fa = async (e: FormEvent) => {
    e.preventDefault();
    if (totpCode.trim().length < 6) return;
    setTwoFaBusy(true);
    try {
      const res = await settingsApi.twoFactor.enable(totpCode.trim());
      setFreshRecoveryCodes(res.data.recoveryCodes);
      setSetupData(null);
      setTotpCode("");
      await queryClient.invalidateQueries({ queryKey: ["2fa-status"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.2fa.invalidCode"));
    } finally {
      setTwoFaBusy(false);
    }
  };

  const handleDisable2Fa = async (e: FormEvent) => {
    e.preventDefault();
    if (!disablePassword || !disableCode.trim()) return;
    setTwoFaBusy(true);
    try {
      await settingsApi.twoFactor.disable({
        password: disablePassword,
        totpCode: disableCode.trim(),
      });
      setDisablePassword("");
      setDisableCode("");
      setFreshRecoveryCodes(null);
      await queryClient.invalidateQueries({ queryKey: ["2fa-status"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.2fa.invalidCode"));
    } finally {
      setTwoFaBusy(false);
    }
  };

  const handleRegenerateCodes = async (e: FormEvent) => {
    e.preventDefault();
    if (regenCode.trim().length < 6) return;
    setTwoFaBusy(true);
    try {
      const res = await settingsApi.twoFactor.regenerateRecoveryCodes(regenCode.trim());
      setFreshRecoveryCodes(res.data.recoveryCodes);
      setRegenCode("");
      await queryClient.invalidateQueries({ queryKey: ["2fa-status"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.2fa.invalidCode"));
    } finally {
      setTwoFaBusy(false);
    }
  };

  // --- Sessions & PAT Handlers ---
  const handleRevokeSession = async (sessionId: string) => {
    try {
      await settingsApi.sessions.revoke(sessionId);
      await queryClient.invalidateQueries({ queryKey: ["sessions"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleLogoutAll = async () => {
    try {
      await settingsApi.sessions.logoutAll();
      await queryClient.invalidateQueries({ queryKey: ["sessions"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleCreatePat = async (e: FormEvent) => {
    e.preventDefault();
    if (!patName.trim()) return;
    setPatBusy(true);
    try {
      const daysNum = Number(patDays);
      const res = await settingsApi.tokens.create({
        name: patName.trim(),
        expiresInDays: Number.isFinite(daysNum) && daysNum > 0 ? daysNum : null,
      });
      setNewPatSecret(res.data.plaintextToken);
      setPatName("");
      await queryClient.invalidateQueries({ queryKey: ["pats"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setPatBusy(false);
    }
  };

  const handleRevokePat = async (tokenId: string) => {
    try {
      await settingsApi.tokens.revoke(tokenId);
      await queryClient.invalidateQueries({ queryKey: ["pats"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  // --- Tag Style Handlers ---
  const handleAddTagStyle = async (e: FormEvent) => {
    e.preventDefault();
    if (!tagPattern.trim()) return;
    setTagBusy(true);
    try {
      await notesApi.upsertTagStyle({
        pattern: tagPattern.trim(),
        backgroundColor: tagColor,
        blurContent: tagBlur,
      });
      setTagPattern("");
      setTagBlur(false);
      await queryClient.invalidateQueries({ queryKey: ["tag-styles"] });
      await queryClient.invalidateQueries({ queryKey: ["tags"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setTagBusy(false);
    }
  };

  const handleDeleteTagStyle = async (styleId: string) => {
    try {
      await notesApi.deleteTagStyle(styleId);
      await queryClient.invalidateQueries({ queryKey: ["tag-styles"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  // --- Admin Settings Handler ---
  const handleSaveAdminSettings = async (e: FormEvent) => {
    e.preventDefault();
    setAdminSaving(true);
    try {
      await settingsApi.adminSettings.update({
        siteTitle: siteTitle.trim(),
        siteDescription: siteDesc.trim(),
        instanceTimezone: timezone.trim(),
        maxUploadSizeMb: Math.max(1, Number(maxUploadMb) || 50),
      });
      toast.success(t("settings.admin.timezoneSaved"));
      await queryClient.invalidateQueries({ queryKey: ["admin-settings"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setAdminSaving(false);
    }
  };

  const tabs: Array<{ id: SettingsTab; label: string; icon: typeof Palette; adminOnly?: boolean }> = [
    { id: "appearance", label: t("settings.tabs.appearance"), icon: Palette },
    { id: "security", label: t("settings.tabs.security"), icon: Shield },
    { id: "sessions", label: t("settings.tabs.sessions"), icon: Laptop },
    { id: "tags", label: t("settings.tabs.tags"), icon: Tag },
    { id: "admin", label: t("settings.tabs.admin"), icon: Server, adminOnly: true },
  ];

  const visibleTabs = tabs.filter((item) => !item.adminOnly || user?.role === "ADMIN");

  return (
    <div className="space-y-5">
      <GlassCard tier="l2" className="p-4 sm:p-5 space-y-4">
        <h1 className="text-[20px] font-semibold tracking-tight">{t("nav.settings")}</h1>
        <div className="flex flex-wrap gap-1.5" role="tablist">
          {visibleTabs.map(({ id, label, icon: Icon }) => (
            <button
              key={id}
              type="button"
              role="tab"
              aria-selected={tab === id}
              onClick={() => setTab(id)}
              className={cn(
                "inline-flex items-center gap-1.5 rounded-[var(--radius-sm)] px-3 py-1.5 text-[13px] font-medium transition-colors cursor-pointer",
                tab === id
                  ? "bg-[var(--primary)] text-[var(--primary-foreground)]"
                  : "text-[var(--muted-foreground)] hover:bg-[var(--accent)] hover:text-[var(--foreground)]",
              )}
            >
              <Icon className="size-4" aria-hidden="true" />
              {label}
            </button>
          ))}
        </div>
      </GlassCard>

      {/* 1. Appearance & Language */}
      {tab === "appearance" && (
        <GlassCard tier="l2" className="p-5 space-y-5">
          <div className="space-y-2">
            <h2 className="text-[15px] font-semibold">{t("settings.tabs.appearance")}</h2>
            <ThemeQuickControls />
          </div>

          <div className="border-t border-[var(--border)] pt-4 space-y-2 max-w-xs">
            <label className="flex flex-col gap-1 text-[12px] text-[var(--muted-foreground)]">
              <span>{t("common.language")}</span>
              <select
                value={locale}
                onChange={(e) => setLocale(e.target.value as Locale)}
                className="h-9 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-2 text-[13px] text-[var(--foreground)]"
              >
                <option value="zh-Hans">简体中文</option>
                <option value="en">English</option>
              </select>
            </label>
          </div>
        </GlassCard>
      )}

      {/* 2. TOTP 2FA & Security */}
      {tab === "security" && (
        <GlassCard tier="l2" className="p-5 space-y-5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <h2 className="text-[15px] font-semibold">{t("settings.tabs.security")}</h2>
              <p className="text-[13px] text-[var(--muted-foreground)] mt-0.5">
                {twoFaQuery.data?.enabled
                  ? t("settings.2fa.enabled", { count: twoFaQuery.data.recoveryCodesRemaining })
                  : t("settings.2fa.disabled")}
              </p>
            </div>
            {!twoFaQuery.data?.enabled && !setupData && (
              <Button size="sm" loading={twoFaBusy} onClick={() => void handleStart2FaSetup()}>
                <Shield className="size-4" aria-hidden="true" />
                {t("settings.2fa.enable")}
              </Button>
            )}
          </div>

          {setupData && (
            <form
              onSubmit={handleEnable2Fa}
              className="rounded-[var(--radius-md)] border border-[var(--border)] bg-[var(--card)]/70 p-4 space-y-4"
            >
              <p className="text-[13px] text-[var(--muted-foreground)]">{t("settings.2fa.scanQr")}</p>
              <div className="flex flex-col sm:flex-row items-center gap-5">
                <div className="rounded-[var(--radius-sm)] bg-white p-3">
                  <QRCodeSVG value={setupData.otpauthUri} size={168} />
                </div>
                <div className="space-y-3 flex-1 min-w-0">
                  <div className="flex items-center gap-2">
                    <code className="break-all rounded bg-[var(--muted)] px-2.5 py-1.5 text-[12px] font-mono">
                      {setupData.secret}
                    </code>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      aria-label={t("common.copy")}
                      onClick={() => void copyString("2fa-secret", setupData.secret)}
                    >
                      {copiedKey === "2fa-secret" ? <Check className="size-4" /> : <Copy className="size-4" />}
                    </Button>
                  </div>
                  <OtpInput value={totpCode} onChange={setTotpCode} />
                  <div className="flex items-center gap-2">
                    <Button type="submit" size="sm" loading={twoFaBusy} disabled={totpCode.trim().length < 6}>
                      {t("common.confirm")}
                    </Button>
                    <Button type="button" variant="ghost" size="sm" onClick={() => setSetupData(null)}>
                      {t("common.cancel")}
                    </Button>
                  </div>
                </div>
              </div>
            </form>
          )}

          {freshRecoveryCodes && (
            <Alert variant="warning" title={t("settings.2fa.recoveryWarn")}>
              <div className="mt-3 grid grid-cols-2 gap-2 font-mono text-[12px]">
                {freshRecoveryCodes.map((code) => (
                  <div key={code} className="rounded bg-[var(--card)] px-2.5 py-1.5 border border-[var(--border)]">
                    {code}
                  </div>
                ))}
              </div>
              <div className="mt-3 flex flex-wrap gap-2">
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => void copyString("recovery-codes", freshRecoveryCodes.join("\n"))}
                >
                  {copiedKey === "recovery-codes" ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                  {t("common.copy")}
                </Button>
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => downloadTextFile("mokkinote-2fa-recovery-codes.txt", freshRecoveryCodes.join("\n"))}
                >
                  <Download className="size-3.5" aria-hidden="true" />
                  {t("common.download")}
                </Button>
              </div>
            </Alert>
          )}

          {twoFaQuery.data?.enabled && (
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2 border-t border-[var(--border)] pt-4">
              <form onSubmit={handleRegenerateCodes} className="space-y-3 rounded-[var(--radius-sm)] border border-[var(--border)] p-4">
                <h3 className="text-[14px] font-medium flex items-center gap-1.5">
                  <RefreshCw className="size-4" aria-hidden="true" />
                  {t("settings.2fa.regenerate")}
                </h3>
                <Input
                  label="TOTP (6 digits)"
                  value={regenCode}
                  onChange={(e) => setRegenCode(e.target.value)}
                  maxLength={6}
                  placeholder="123456"
                />
                <Button type="submit" size="sm" variant="secondary" loading={twoFaBusy} disabled={regenCode.trim().length < 6}>
                  {t("settings.2fa.regenerate")}
                </Button>
              </form>

              <form onSubmit={handleDisable2Fa} className="space-y-3 rounded-[var(--radius-sm)] border border-[var(--destructive)]/40 p-4">
                <h3 className="text-[14px] font-medium text-[var(--destructive)]">{t("settings.2fa.disable")}</h3>
                <Input
                  type="password"
                  label={t("auth.password")}
                  value={disablePassword}
                  onChange={(e) => setDisablePassword(e.target.value)}
                />
                <Input
                  label="TOTP"
                  value={disableCode}
                  onChange={(e) => setDisableCode(e.target.value)}
                  placeholder="123456"
                />
                <Button type="submit" size="sm" variant="destructive" loading={twoFaBusy} disabled={!disablePassword || !disableCode.trim()}>
                  {t("settings.2fa.disable")}
                </Button>
              </form>
            </div>
          )}
        </GlassCard>
      )}

      {/* 3. Active Sessions & Personal Access Tokens */}
      {tab === "sessions" && (
        <div className="space-y-4">
          <GlassCard tier="l2" className="p-5 space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-[15px] font-semibold flex items-center gap-2">
                <Laptop className="size-4" aria-hidden="true" />
                {t("settings.sessions.title")}
              </h2>
              <Button size="sm" variant="secondary" onClick={() => void handleLogoutAll()}>
                {t("settings.sessions.logoutAll")}
              </Button>
            </div>

            {(sessionsQuery.data ?? []).length === 0 ? (
              <p className="text-[13px] text-[var(--muted-foreground)]">{t("common.empty")}</p>
            ) : (
              <ul className="space-y-2">
                {(sessionsQuery.data ?? []).map((sess) => (
                  <li
                    key={sess.id}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/70 px-3.5 py-2.5 text-[13px]"
                  >
                    <div className="space-y-0.5">
                      <div className="font-medium flex items-center gap-2">
                        <span>{sess.deviceName || sess.clientType || "Web Browser"}</span>
                        {sess.isCurrent && (
                          <span className="rounded-full bg-[var(--primary)]/15 px-2 py-0.5 text-[10px] text-[var(--primary)]">
                            {t("settings.sessions.current")}
                          </span>
                        )}
                      </div>
                      <div className="text-[11px] text-[var(--muted-foreground)]">
                        {sess.ipAddress ?? "-"} · {new Date(sess.lastActiveAt).toLocaleString()}
                      </div>
                    </div>
                    {!sess.isCurrent && (
                      <Button size="sm" variant="ghost" onClick={() => void handleRevokeSession(sess.id)}>
                        {t("settings.sessions.revoke")}
                      </Button>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </GlassCard>

          <GlassCard tier="l2" className="p-5 space-y-4">
            <h2 className="text-[15px] font-semibold flex items-center gap-2">
              <KeyRound className="size-4" aria-hidden="true" />
              {t("settings.pat.title")}
            </h2>

            <form onSubmit={handleCreatePat} className="flex flex-wrap items-end gap-2">
              <div className="flex-1 min-w-[200px]">
                <Input
                  value={patName}
                  onChange={(e) => setPatName(e.target.value)}
                  placeholder={t("settings.pat.namePlaceholder")}
                />
              </div>
              <div className="w-28">
                <Input
                  type="number"
                  min={1}
                  max={365}
                  value={patDays}
                  onChange={(e) => setPatDays(e.target.value)}
                  aria-label="Days"
                />
              </div>
              <Button type="submit" size="md" loading={patBusy} disabled={!patName.trim()}>
                <Plus className="size-4" aria-hidden="true" />
                {t("settings.pat.create")}
              </Button>
            </form>

            {newPatSecret && (
              <Alert variant="warning" title={t("settings.pat.createdWarn")}>
                <div className="mt-2 flex items-center gap-2">
                  <code className="break-all rounded bg-[var(--card)] px-2.5 py-1.5 font-mono text-[12px]">
                    {newPatSecret}
                  </code>
                  <Button
                    size="sm"
                    variant="secondary"
                    onClick={() => void copyString("new-pat", newPatSecret)}
                  >
                    {copiedKey === "new-pat" ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                    {t("common.copy")}
                  </Button>
                </div>
              </Alert>
            )}

            <ul className="space-y-2">
              {(patsQuery.data ?? []).map((pat) => (
                <li
                  key={pat.id}
                  className="flex items-center justify-between gap-2 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/70 px-3.5 py-2.5 text-[13px]"
                >
                  <div>
                    <div className="font-medium">{pat.name}</div>
                    <div className="text-[11px] font-mono text-[var(--muted-foreground)]">
                      {pat.prefixHint}… · {new Date(pat.createdAt).toLocaleDateString()}
                    </div>
                  </div>
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label={t("common.delete")}
                    onClick={() => void handleRevokePat(pat.id)}
                  >
                    <Trash2 className="size-4 text-[var(--destructive)]" aria-hidden="true" />
                  </Button>
                </li>
              ))}
            </ul>
          </GlassCard>
        </div>
      )}

      {/* 4. Tag Styles & Privacy Blur Rules */}
      {tab === "tags" && (
        <GlassCard tier="l2" className="p-5 space-y-4">
          <h2 className="text-[15px] font-semibold">{t("settings.tags.addRule")}</h2>

          <form onSubmit={handleAddTagStyle} className="flex flex-wrap items-center gap-3">
            <input
              type="text"
              value={tagPattern}
              onChange={(e) => setTagPattern(e.target.value)}
              placeholder={t("settings.tags.patternPlaceholder")}
              className="h-10 flex-1 min-w-[200px] rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-3 text-[13px]"
            />
            <input
              type="color"
              value={tagColor}
              onChange={(e) => setTagColor(e.target.value)}
              aria-label="Tag color"
              className="h-10 w-12 cursor-pointer rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] p-1"
            />
            <label className="inline-flex items-center gap-2 text-[13px] cursor-pointer">
              <input type="checkbox" checked={tagBlur} onChange={(e) => setTagBlur(e.target.checked)} />
              <span>{t("settings.tags.blurLabel")}</span>
            </label>
            <Button type="submit" size="sm" loading={tagBusy} disabled={!tagPattern.trim()}>
              <Plus className="size-4" aria-hidden="true" />
              {t("common.save")}
            </Button>
          </form>

          <ul className="space-y-2">
            {(tagStylesQuery.data ?? []).map((rule) => (
              <li
                key={rule.id}
                className="flex items-center justify-between gap-2 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/70 px-3.5 py-2.5 text-[13px]"
              >
                <div className="flex items-center gap-2.5">
                  <span
                    className="inline-block size-3.5 rounded-full border border-[var(--border)]"
                    style={{ backgroundColor: rule.backgroundColor || "var(--primary)" }}
                  />
                  <span className="font-mono">{rule.pattern}</span>
                  {rule.blurContent && (
                    <span className="rounded-full bg-[var(--primary)]/12 px-2 py-0.5 text-[11px] text-[var(--primary)]">
                      {t("settings.tags.blurLabel")}
                    </span>
                  )}
                </div>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t("common.delete")}
                  onClick={() => void handleDeleteTagStyle(rule.id)}
                >
                  <Trash2 className="size-4 text-[var(--destructive)]" aria-hidden="true" />
                </Button>
              </li>
            ))}
          </ul>
        </GlassCard>
      )}

      {/* 5. Admin Instance Settings & Storage Encryption */}
      {tab === "admin" && user?.role === "ADMIN" && (
        <div className="space-y-4">
          <GlassCard tier="l2" className="p-5 space-y-4">
            <h2 className="text-[15px] font-semibold">{t("settings.tabs.admin")}</h2>
            <form onSubmit={handleSaveAdminSettings} className="space-y-3 max-w-lg">
              <Input
                label={t("setup.step2.siteTitle")}
                value={siteTitle}
                onChange={(e) => setSiteTitle(e.target.value)}
              />
              <Input
                label="Description"
                value={siteDesc}
                onChange={(e) => setSiteDesc(e.target.value)}
              />
              <label className="flex flex-col gap-1 text-[12px] text-[var(--muted-foreground)]">
                <span>{t("setup.step2.timezone")}</span>
                <select
                  value={timezone}
                  onChange={(e) => setTimezone(e.target.value)}
                  className="h-10 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-2.5 text-[13px] text-[var(--foreground)]"
                >
                  {Array.from(new Set([timezone, ...COMMON_TIMEZONES])).map((tz) => (
                    <option key={tz} value={tz}>
                      {tz}
                    </option>
                  ))}
                </select>
              </label>
              <Input
                type="number"
                min={1}
                max={1024}
                label="Max Upload Size (MB)"
                value={maxUploadMb}
                onChange={(e) => setMaxUploadMb(e.target.value)}
              />
              <Button type="submit" size="sm" loading={adminSaving}>
                {t("common.save")}
              </Button>
            </form>
          </GlassCard>

          <AIProvidersPanel />
          <StorageEncryptionPanel />
        </div>
      )}
    </div>
  );
}
