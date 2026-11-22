import { ArrowLeft, ShieldCheck } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { ApiError, apiClient, type TwoFactorChallengeDetails } from "@/api/client";
import { Alert, Button, GlassCard, Input, OtpInput } from "@/components/ui";
import { useT } from "@/i18n";
import { useAuthStore } from "@/stores/authStore";

function getSafeRedirect(search: string): string {
  const params = new URLSearchParams(search);
  const raw = params.get("redirect");
  if (!raw || !raw.startsWith("/") || raw.startsWith("//") || raw.startsWith("/auth") || raw.startsWith("/setup")) {
    return "/";
  }
  return raw;
}

export function LoginPage() {
  const t = useT();
  const navigate = useNavigate();
  const location = useLocation();
  const setAuthenticatedSession = useAuthStore((s) => s.setAuthenticatedSession);

  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [challenge, setChallenge] = useState<TwoFactorChallengeDetails | null>(null);
  const [useRecoveryCode, setUseRecoveryCode] = useState(false);
  const [totpCode, setTotpCode] = useState("");
  const [recoveryCode, setRecoveryCode] = useState("");

  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [cooldownSeconds, setCooldownSeconds] = useState<number>(0);

  useEffect(() => {
    if (cooldownSeconds <= 0) return;
    const timer = setInterval(() => {
      setCooldownSeconds((prev) => (prev > 1 ? prev - 1 : 0));
    }, 1000);
    return () => clearInterval(timer);
  }, [cooldownSeconds]);

  const handleRateLimit = (err: ApiError) => {
    let seconds = err.retryAfterSeconds ?? 60;
    const lockedUntil = err.details?.lockedUntil;
    if (typeof lockedUntil === "string") {
      const diff = Math.ceil((Date.parse(lockedUntil) - Date.now()) / 1000);
      if (Number.isFinite(diff) && diff > 0) {
        seconds = diff;
      }
    }
    setCooldownSeconds(Math.max(1, seconds));
    setErrorMsg(null);
  };

  const handlePasswordSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (submitting || cooldownSeconds > 0) return;
    if (!username.trim() || !password) return;

    setSubmitting(true);
    setErrorMsg(null);
    try {
      const res = await apiClient.auth.login({
        username: username.trim(),
        password,
      });
      setAuthenticatedSession({
        user: res.data.user,
        accessToken: res.data.accessToken,
        accessTokenExpiresAt: res.data.accessTokenExpiresAt,
      });
      navigate(getSafeRedirect(location.search), { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.status === 428 || err.code === "TWO_FACTOR_REQUIRED") {
          const details = err.details as Partial<TwoFactorChallengeDetails> | undefined;
          if (details?.challengeToken) {
            setChallenge({
              challengeToken: details.challengeToken,
              expiresAt: details.expiresAt ?? "",
              methods: details.methods ?? ["totp", "recovery_code"],
            });
            setUseRecoveryCode(false);
            setTotpCode("");
            setRecoveryCode("");
            return;
          }
        }
        if (err.status === 429 || err.code === "RATE_LIMITED") {
          handleRateLimit(err);
          return;
        }
        if (err.status === 401) {
          setErrorMsg(t("auth.error.invalidCredentials"));
          return;
        }
        setErrorMsg(err.message);
      } else {
        setErrorMsg(t("auth.error.network"));
      }
    } finally {
      setSubmitting(false);
    }
  };

  const handleTwoFactorSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!challenge || submitting || cooldownSeconds > 0) return;

    const code = useRecoveryCode ? recoveryCode.trim() : totpCode.trim();
    if (!code || (!useRecoveryCode && code.length < 6)) return;

    setSubmitting(true);
    setErrorMsg(null);
    try {
      const res = await apiClient.auth.verifyTwoFactor({
        challengeToken: challenge.challengeToken,
        ...(useRecoveryCode ? { recoveryCode: code } : { totpCode: code }),
      });
      setAuthenticatedSession({
        user: res.data.user,
        accessToken: res.data.accessToken,
        accessTokenExpiresAt: res.data.accessTokenExpiresAt,
      });
      navigate(getSafeRedirect(location.search), { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.status === 429 || err.code === "RATE_LIMITED") {
          handleRateLimit(err);
          return;
        }
        if (err.status === 400 || err.status === 401 || err.status === 422) {
          setErrorMsg(t("auth.2fa.invalidCode"));
          return;
        }
        setErrorMsg(err.message);
      } else {
        setErrorMsg(t("auth.error.network"));
      }
    } finally {
      setSubmitting(false);
    }
  };

  const resetToPasswordStep = () => {
    setChallenge(null);
    setUseRecoveryCode(false);
    setTotpCode("");
    setRecoveryCode("");
    setErrorMsg(null);
  };

  return (
    <div className="min-h-dvh w-full flex items-center justify-center px-4 py-8">
      <GlassCard tier="l3" className="w-full max-w-[400px] space-y-6">
        <div className="flex flex-col items-center text-center space-y-2">
          <img
            src="/icons/logo-128.png"
            alt="MokkiNote"
            width={56}
            height={56}
            draggable={false}
            className="size-14 object-contain select-none"
          />
          <h1 className="text-[22px] font-semibold tracking-tight text-[var(--foreground)]">
            {challenge ? t("auth.2fa.title") : t("auth.signin.title")}
          </h1>
          <p className="text-[13px] text-[var(--muted-foreground)]">
            {challenge
              ? useRecoveryCode
                ? t("auth.2fa.recoverySubtitle")
                : t("auth.2fa.subtitle")
              : t("auth.signin.subtitle")}
          </p>
        </div>

        {cooldownSeconds > 0 && (
          <Alert variant="warning" data-testid="auth-rate-limit-banner">
            <span className="tabular-nums">{t("auth.error.rateLimited", { seconds: cooldownSeconds })}</span>
          </Alert>
        )}

        {errorMsg && <Alert variant="danger">{errorMsg}</Alert>}

        {!challenge ? (
          <form data-testid="auth-login-form" onSubmit={(e) => void handlePasswordSubmit(e)} className="space-y-4">
            <Input
              label={t("auth.username")}
              placeholder={t("auth.username.placeholder")}
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              autoComplete="username"
              autoCapitalize="off"
              spellCheck={false}
              disabled={submitting}
              required
            />

            <Input
              type="password"
              showPasswordToggle
              showPasswordLabel={t("auth.password.show")}
              hidePasswordLabel={t("auth.password.hide")}
              label={t("auth.password")}
              placeholder={t("auth.password.placeholder")}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              autoComplete="current-password"
              disabled={submitting}
              required
            />

            <Button
              type="submit"
              size="lg"
              className="w-full"
              loading={submitting}
              disabled={cooldownSeconds > 0 || !username.trim() || !password}
            >
              {submitting ? t("auth.signin.signingIn") : t("auth.signin.submit")}
            </Button>
          </form>
        ) : (
          <form data-testid="auth-2fa-form" onSubmit={(e) => void handleTwoFactorSubmit(e)} className="space-y-4">
            {!useRecoveryCode ? (
              <OtpInput
                value={totpCode}
                onChange={setTotpCode}
                disabled={submitting || cooldownSeconds > 0}
                autoFocus
                testId="auth-otp-input-group"
              />
            ) : (
              <Input
                data-testid="auth-recovery-code-input"
                label={t("auth.2fa.recoveryLabel")}
                placeholder={t("auth.2fa.recoveryPlaceholder")}
                value={recoveryCode}
                onChange={(e) => setRecoveryCode(e.target.value)}
                autoComplete="one-time-code"
                spellCheck={false}
                autoFocus
                disabled={submitting || cooldownSeconds > 0}
                required
              />
            )}

            <Button
              type="submit"
              size="lg"
              className="w-full"
              loading={submitting}
              disabled={
                cooldownSeconds > 0 ||
                (useRecoveryCode ? !recoveryCode.trim() : totpCode.trim().length < 6)
              }
            >
              <ShieldCheck className="size-4" aria-hidden="true" />
              {t("auth.2fa.verify")}
            </Button>

            <div className="flex flex-col gap-2 pt-1 text-center">
              <button
                type="button"
                data-testid="auth-use-recovery-btn"
                onClick={() => {
                  setUseRecoveryCode((v) => !v);
                  setTotpCode("");
                  setRecoveryCode("");
                  setErrorMsg(null);
                }}
                className="text-[13px] font-medium text-[var(--primary)] hover:underline cursor-pointer"
              >
                {useRecoveryCode ? t("auth.2fa.useTotp") : t("auth.2fa.useRecovery")}
              </button>

              <button
                type="button"
                onClick={resetToPasswordStep}
                className="inline-flex items-center justify-center gap-1 text-[12px] text-[var(--muted-foreground)] hover:text-[var(--foreground)] cursor-pointer"
              >
                <ArrowLeft className="size-3.5" aria-hidden="true" />
                {t("auth.2fa.backToPassword")}
              </button>
            </div>
          </form>
        )}
      </GlassCard>
    </div>
  );
}
