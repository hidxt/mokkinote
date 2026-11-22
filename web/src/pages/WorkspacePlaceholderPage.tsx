import { Link } from "react-router-dom";
import { Alert, Button, GlassCard } from "@/components/ui";
import { type TranslationKey, useT } from "@/i18n";
import { ThemeQuickControls } from "@/layouts/AppShell";
import { useAuthStore } from "@/stores/authStore";

interface WorkspacePlaceholderPageProps {
  titleKey: TranslationKey;
  showThemePreview?: boolean;
}

export function WorkspacePlaceholderPage({ titleKey, showThemePreview = false }: WorkspacePlaceholderPageProps) {
  const t = useT();
  const user = useAuthStore((s) => s.user);
  const bootstrapStatus = useAuthStore((s) => s.bootstrapStatus);

  const recoveryPending = Boolean(bootstrapStatus?.initialized && !bootstrapStatus.recoveryKeyConfirmed);

  return (
    <div className="space-y-5">
      <div className="flex flex-col gap-1">
        <h1 className="text-[20px] font-semibold tracking-tight text-[var(--foreground)]">{t(titleKey)}</h1>
        {user && (
          <p className="text-[14px] text-[var(--muted-foreground)]">
            {t("workspace.m1.welcome", { name: user.displayName || user.username })}
          </p>
        )}
      </div>

      {recoveryPending && (
        <Alert variant="warning">
          <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
            <span>{t("workspace.m1.recoveryPending")}</span>
            <Link to="/setup">
              <Button size="sm" variant="outline">
                {t("workspace.m1.goRecovery")}
              </Button>
            </Link>
          </div>
        </Alert>
      )}

      <GlassCard tier="l2" className="space-y-3">
        <div className="flex items-center gap-2">
          <span className="inline-block size-2 rounded-full bg-[var(--success)]" aria-hidden="true" />
          <h2 className="text-[16px] font-medium text-[var(--foreground)]">{t("workspace.m1.status")}</h2>
        </div>
        <p className="text-[14px] leading-relaxed text-[var(--muted-foreground)]">{t("workspace.m1.desc")}</p>
        {!showThemePreview && (
          <p className="text-[13px] text-[var(--muted-foreground)]">{t("workspace.placeholder.comingSoon")}</p>
        )}
      </GlassCard>

      {showThemePreview && (
        <GlassCard tier="l2" className="space-y-4">
          <h2 className="text-[16px] font-medium text-[var(--foreground)]">
            {t("theme.appearance")} · {t("theme.material")} · {t("theme.palette")}
          </h2>
          <ThemeQuickControls />
        </GlassCard>
      )}
    </div>
  );
}
