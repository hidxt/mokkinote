import { AlertTriangle, CheckCircle2, CloudOff, RefreshCw } from "lucide-react";
import { useT } from "@/i18n";
import { cn } from "@/lib/cn";
import type { SyncStatus } from "@/stores/authStore";

export interface SyncStatusPillProps {
  status: SyncStatus;
  conflictCount?: number;
  compact?: boolean;
  onClick?: () => void;
  className?: string;
}

export function SyncStatusPill({
  status,
  conflictCount = 0,
  compact = false,
  onClick,
  className,
}: SyncStatusPillProps) {
  const t = useT();

  const label =
    status === "synced"
      ? t("sync.synced")
      : status === "syncing"
        ? t("sync.syncing")
        : status === "offline"
          ? t("sync.offline")
          : status === "resyncing"
            ? t("sync.resyncing")
            : t("sync.conflict", { count: Math.max(conflictCount, 1) });

  const icon =
    status === "synced" ? (
      <CheckCircle2 className="size-3.5 shrink-0 text-[var(--success)]" aria-hidden="true" />
    ) : status === "syncing" || status === "resyncing" ? (
      <RefreshCw className="size-3.5 shrink-0 animate-spin text-[var(--primary)]" aria-hidden="true" />
    ) : status === "offline" ? (
      <CloudOff className="size-3.5 shrink-0 text-[var(--warning)]" aria-hidden="true" />
    ) : (
      <AlertTriangle className="size-3.5 shrink-0 text-[var(--destructive)]" aria-hidden="true" />
    );

  const toneClasses =
    status === "conflict"
      ? "border-[var(--destructive)]/40 bg-[var(--destructive)]/10 text-[var(--destructive)]"
      : status === "offline"
        ? "border-[var(--warning)]/40 bg-[var(--warning)]/10 text-[var(--warning)]"
        : "border-[var(--glass-l2-border,var(--border))] bg-[var(--glass-l2-bg,var(--card))] text-[var(--muted-foreground)]";

  return (
    <button
      type="button"
      data-testid="sync-status-pill"
      data-sync-status={status}
      aria-label={label}
      title={label}
      onClick={onClick}
      className={cn(
        "inline-flex items-center gap-1.5 rounded-[var(--radius-pill)] border px-2.5 h-8 text-[12px] font-medium tabular-nums cursor-pointer",
        "transition-colors duration-[var(--duration-fast)] hover:opacity-90",
        compact && "px-2",
        toneClasses,
        className,
      )}
    >
      {icon}
      {!compact && <span className="truncate">{label}</span>}
    </button>
  );
}
