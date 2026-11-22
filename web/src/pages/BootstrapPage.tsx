import { Check, Copy, Download, ShieldAlert } from "lucide-react";
import { type FormEvent, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import { ApiError, apiClient } from "@/api/client";
import { Alert, Button, GlassCard, Input, toast } from "@/components/ui";
import { useT } from "@/i18n";
import { useAuthStore } from "@/stores/authStore";

type SetupStep = 1 | 2 | 3;

const COMMON_TIMEZONES = [
  "Asia/Shanghai",
  "UTC",
  "Asia/Tokyo",
  "Asia/Singapore",
  "Europe/London",
  "Europe/Berlin",
  "America/New_York",
  "America/Los_Angeles",
  "Australia/Sydney",
];

function detectDefaultTimezone(): string {
  try {
    const resolved = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (resolved && resolved !== "Local") return resolved;
  } catch {
    // Fallback below
  }
  return "Asia/Shanghai";
}

function evaluatePasswordStrength(password: string): "weak" | "medium" | "strong" {
  let score = 0;
  if (password.length >= 10) score++;
  if (password.length >= 14) score++;
  if (/[a-z]/.test(password) && /[A-Z]/.test(password)) score++;
  if (/\d/.test(password) && /[^A-Za-z0-9]/.test(password)) score++;
  if (score >= 3) return "strong";
  if (score >= 2) return "medium";
  return "weak";
}

export function BootstrapPage() {
  const t = useT();
  const navigate = useNavigate();
  const bootstrapStatus = useAuthStore((s) => s.bootstrapStatus);
  const setAuthenticatedSession = useAuthStore((s) => s.setAuthenticatedSession);
  const markInitializedWithPendingRecovery = useAuthStore((s) => s.markInitializedWithPendingRecovery);
  const markRecoveryKeyConfirmed = useAuthStore((s) => s.markRecoveryKeyConfirmed);

  const startAtRecoveryStep = Boolean(bootstrapStatus?.initialized && !bootstrapStatus.recoveryKeyConfirmed);
  const [step, setStep] = useState<SetupStep>(startAtRecoveryStep ? 3 : 1);

  // Step 1 fields
  const [setupToken, setSetupToken] = useState("");
  const [username, setUsername] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [password, setPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");

  // Step 2 fields
  const [siteTitle, setSiteTitle] = useState("默栖 · MokkiNote");
  const [timezone, setTimezone] = useState<string>(detectDefaultTimezone);

  // Step 3 fields (Recovery Key Confirmation)
  const [recoveryKey, setRecoveryKey] = useState<string>("");
  const [recoveryFingerprint, setRecoveryFingerprint] = useState<string>("");
  const [recoveryChecksumInput, setRecoveryChecksumInput] = useState<string>("");
  const [recoveryAckChecked, setRecoveryAckChecked] = useState(false);
  const [copiedKey, setCopiedKey] = useState(false);

  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const timezoneList = useMemo(() => {
    const supported =
      typeof Intl.supportedValuesOf === "function"
        ? (() => {
            try {
              return Intl.supportedValuesOf("timeZone");
            } catch {
              return [];
            }
          })()
        : [];
    return Array.from(new Set([timezone, ...COMMON_TIMEZONES, ...supported])).sort();
  }, [timezone]);

  const strength = evaluatePasswordStrength(password);

  const handleStep1Next = (e: FormEvent) => {
    e.preventDefault();
    setErrorMsg(null);
    if (!setupToken.trim() || !username.trim() || !password) {
      setErrorMsg(t("setup.error.missingFields"));
      return;
    }
    if (password.length < 10) {
      setErrorMsg(t("setup.step1.passwordTooShort"));
      return;
    }
    if (password !== confirmPassword) {
      setErrorMsg(t("setup.step1.passwordMismatch"));
      return;
    }
    setStep(2);
  };

  const handleInitSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (submitting) return;
    setErrorMsg(null);
    setSubmitting(true);

    try {
      const idempotencyKey = typeof crypto !== "undefined" && "randomUUID" in crypto ? crypto.randomUUID() : undefined;
      const res = await apiClient.bootstrap.init(
        {
          setupToken: setupToken.trim(),
          username: username.trim(),
          displayName: displayName.trim() || username.trim(),
          password,
          instanceTimezone: timezone,
          siteTitle: siteTitle.trim() || "MokkiNote",
        },
        idempotencyKey,
      );

      setAuthenticatedSession({
        user: res.data.user,
        accessToken: res.data.accessToken,
        accessTokenExpiresAt: res.data.accessTokenExpiresAt,
      });

      setRecoveryKey(res.data.recoveryKey ?? "");
      setRecoveryFingerprint(res.data.recoveryKeyFingerprint ?? "");

      if (res.data.recoveryKeyAcknowledgementRequired) {
        markInitializedWithPendingRecovery();
        setStep(3);
      } else {
        markRecoveryKeyConfirmed();
        navigate("/", { replace: true });
      }
    } catch (err) {
      if (err instanceof ApiError && (err.status === 410 || err.code === "BOOTSTRAP_LOCKED")) {
        toast.info(t("setup.error.alreadyLocked"));
        navigate("/auth/signin", { replace: true });
        return;
      }
      setErrorMsg(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setSubmitting(false);
    }
  };

  const handleCopyRecovery = async () => {
    const content = recoveryKey || recoveryFingerprint;
    if (!content) return;
    try {
      await navigator.clipboard.writeText(content);
      setCopiedKey(true);
      toast.success(t("common.copied"));
      setTimeout(() => setCopiedKey(false), 2000);
    } catch {
      // Ignore clipboard failures in non-secure test environments
    }
  };

  const handleDownloadRecovery = () => {
    const lines = [
      "MokkiNote Offline Recovery Key",
      `GeneratedAt: ${new Date().toISOString()}`,
      recoveryKey ? `RecoveryKey: ${recoveryKey}` : "",
      recoveryFingerprint ? `Fingerprint: ${recoveryFingerprint}` : "",
      "WARNING: Store this file offline in a safe place. Never commit it to Git or share publicly.",
    ].filter(Boolean);
    const blob = new Blob([`${lines.join("\n")}\n`], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = "mokkinote-recovery-key.txt";
    a.click();
    URL.revokeObjectURL(url);
  };

  const handleAcknowledgeRecovery = async (e: FormEvent) => {
    e.preventDefault();
    if (submitting || !recoveryAckChecked || !recoveryChecksumInput.trim()) return;
    setErrorMsg(null);
    setSubmitting(true);

    try {
      await apiClient.bootstrap.acknowledgeRecovery({
        recoveryKeyChecksum: recoveryChecksumInput.trim(),
      });
      markRecoveryKeyConfirmed();
      navigate("/", { replace: true });
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="min-h-dvh w-full flex items-center justify-center px-4 py-8">
      <GlassCard tier="l3" className="w-full max-w-[480px] space-y-6">
        {/* Header with original aspect-ratio brand icon (never rounded-full) */}
        <div className="flex flex-col items-center text-center space-y-2">
          <img
            src="/icons/logo-128.png"
            alt="MokkiNote"
            width={56}
            height={56}
            draggable={false}
            className="size-14 object-contain select-none"
          />
          <h1 className="text-[22px] font-semibold tracking-tight text-[var(--foreground)]">{t("setup.title")}</h1>
          <p className="text-[13px] text-[var(--muted-foreground)]">{t("setup.subtitle")}</p>
          <div className="flex items-center gap-2 pt-1 text-[12px] font-medium text-[var(--primary)] tabular-nums">
            <span>{t("setup.step", { current: step, total: 3 })}</span>
            <div className="flex items-center gap-1.5" aria-hidden="true">
              {[1, 2, 3].map((idx) => (
                <span
                  key={idx}
                  className={
                    idx <= step
                      ? "h-1.5 w-6 rounded-full bg-[var(--primary)]"
                      : "h-1.5 w-6 rounded-full bg-[var(--border)]"
                  }
                />
              ))}
            </div>
          </div>
        </div>

        {errorMsg && <Alert variant="danger">{errorMsg}</Alert>}

        {step === 1 && (
          <form onSubmit={handleStep1Next} className="space-y-4">
            <h2 className="text-[16px] font-medium text-[var(--foreground)]">{t("setup.step1.title")}</h2>

            <Input
              data-testid="setup-token-input"
              label={t("setup.step1.tokenLabel")}
              hint={t("setup.step1.tokenHint")}
              placeholder={t("setup.step1.tokenPlaceholder")}
              value={setupToken}
              onChange={(e) => setSetupToken(e.target.value)}
              autoComplete="off"
              spellCheck={false}
              required
            />

            <Input
              data-testid="setup-username-input"
              label={t("auth.username")}
              placeholder={t("auth.username.placeholder")}
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              autoComplete="username"
              autoCapitalize="off"
              spellCheck={false}
              required
            />

            <Input
              label={t("setup.step1.displayName")}
              placeholder={t("setup.step1.displayNamePlaceholder")}
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              autoComplete="name"
            />

            <div className="space-y-1.5">
              <Input
                data-testid="setup-password-input"
                type="password"
                showPasswordToggle
                showPasswordLabel={t("auth.password.show")}
                hidePasswordLabel={t("auth.password.hide")}
                label={t("auth.password")}
                hint={t("setup.step1.passwordHint")}
                placeholder={t("auth.password.placeholder")}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                autoComplete="new-password"
                required
              />
              {password.length > 0 && (
                <div className="flex items-center gap-2 text-[12px]">
                  <span className="text-[var(--muted-foreground)]">{t(`setup.step1.strength.${strength}`)}</span>
                  <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-[var(--muted)]">
                    <div
                      className={
                        strength === "strong"
                          ? "h-full w-full bg-[var(--success)]"
                          : strength === "medium"
                            ? "h-full w-2/3 bg-[var(--warning)]"
                            : "h-full w-1/3 bg-[var(--destructive)]"
                      }
                    />
                  </div>
                </div>
              )}
            </div>

            <Input
              type="password"
              showPasswordToggle
              showPasswordLabel={t("auth.password.show")}
              hidePasswordLabel={t("auth.password.hide")}
              label={t("setup.step1.confirmPassword")}
              placeholder={t("auth.password.placeholder")}
              value={confirmPassword}
              onChange={(e) => setConfirmPassword(e.target.value)}
              autoComplete="new-password"
              required
            />

            <Button type="submit" className="w-full" size="lg">
              {t("common.next")}
            </Button>
          </form>
        )}

        {step === 2 && (
          <form onSubmit={(e) => void handleInitSubmit(e)} className="space-y-4">
            <h2 className="text-[16px] font-medium text-[var(--foreground)]">{t("setup.step2.title")}</h2>

            <Input
              label={t("setup.step2.siteTitle")}
              placeholder={t("setup.step2.siteTitleDefault")}
              value={siteTitle}
              onChange={(e) => setSiteTitle(e.target.value)}
              required
            />

            <div className="flex flex-col gap-1.5">
              <label htmlFor="setup-timezone-select" className="text-[13px] font-medium text-[var(--foreground)]">
                {t("setup.step2.timezone")}
              </label>
              <select
                id="setup-timezone-select"
                value={timezone}
                onChange={(e) => setTimezone(e.target.value)}
                className="h-10 w-full rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-3 text-[14px] text-[var(--foreground)]"
              >
                {timezoneList.map((zone) => (
                  <option key={zone} value={zone}>
                    {zone}
                  </option>
                ))}
              </select>
              <p className="text-[12px] text-[var(--muted-foreground)]">{t("setup.step2.timezoneHint")}</p>
            </div>

            <div className="flex items-center gap-3 pt-2">
              <Button variant="outline" onClick={() => setStep(1)} disabled={submitting} className="flex-1">
                {t("common.back")}
              </Button>
              <Button type="submit" loading={submitting} className="flex-[2]" size="lg">
                {submitting ? t("setup.step2.creating") : t("setup.step2.submitInit")}
              </Button>
            </div>
          </form>
        )}

        {step === 3 && (
          <form onSubmit={(e) => void handleAcknowledgeRecovery(e)} className="space-y-4">
            <div className="flex items-center gap-2">
              <ShieldAlert className="size-5 text-[var(--warning)] shrink-0" aria-hidden="true" />
              <h2 className="text-[16px] font-semibold text-[var(--foreground)]">{t("setup.step3.title")}</h2>
            </div>

            <Alert variant="warning" title={t("setup.step3.dangerTitle")}>
              {t("setup.step3.dangerBody")}
            </Alert>

            {recoveryKey && (
              <div className="space-y-1.5">
                <span className="text-[12px] font-medium text-[var(--muted-foreground)]">
                  {t("setup.step3.recoveryKeyLabel")}
                </span>
                <pre className="rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--muted)] p-3 font-mono text-[13px] break-all whitespace-pre-wrap select-all">
                  {recoveryKey}
                </pre>
              </div>
            )}

            {recoveryFingerprint && (
              <div className="space-y-1">
                <span className="text-[12px] font-medium text-[var(--muted-foreground)]">
                  {t("setup.step3.fingerprintLabel")}
                </span>
                <p className="rounded-[var(--radius-xs)] border border-[var(--border)] bg-[var(--card)] px-2.5 py-1.5 font-mono text-[12px] break-all text-[var(--muted-foreground)]">
                  {recoveryFingerprint}
                </p>
              </div>
            )}

            {(recoveryKey || recoveryFingerprint) && (
              <div className="flex flex-wrap gap-2">
                <Button variant="outline" size="sm" onClick={() => void handleCopyRecovery()}>
                  {copiedKey ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                  {copiedKey ? t("common.copied") : t("common.copy")}
                </Button>
                <Button variant="outline" size="sm" onClick={handleDownloadRecovery}>
                  <Download className="size-3.5" />
                  {t("setup.step3.downloadFile")}
                </Button>
              </div>
            )}

            <Input
              data-testid="setup-recovery-verify-input"
              label={t("setup.step3.verifyLabel")}
              placeholder={t("setup.step3.verifyPlaceholder")}
              value={recoveryChecksumInput}
              onChange={(e) => setRecoveryChecksumInput(e.target.value)}
              autoComplete="off"
              spellCheck={false}
              required
            />

            <label className="flex items-start gap-2.5 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/70 p-3 text-[13px] cursor-pointer">
              <input
                data-testid="setup-recovery-ack-checkbox"
                type="checkbox"
                checked={recoveryAckChecked}
                onChange={(e) => setRecoveryAckChecked(e.target.checked)}
                className="mt-0.5 size-4 shrink-0 accent-[var(--primary)]"
              />
              <span className="leading-snug text-[var(--foreground)]">{t("setup.step3.ackCheckbox")}</span>
            </label>

            <Button
              data-testid="setup-submit-btn"
              type="submit"
              size="lg"
              className="w-full"
              loading={submitting}
              disabled={!recoveryAckChecked || !recoveryChecksumInput.trim()}
            >
              {submitting ? t("setup.step3.confirming") : t("setup.step3.finish")}
            </Button>
          </form>
        )}
      </GlassCard>
    </div>
  );
}
