import { AlertTriangle, CopyPlus, Download, Upload } from "lucide-react";
import { useMemo, useState } from "react";
import { Button, GlassCard, toast } from "@/components/ui";
import { useT } from "@/i18n";
import { cn } from "@/lib/cn";
import { computeLineDiff } from "@/lib/diff";
import { type ConflictResolutionAction, useConflictStore } from "@/stores/conflictStore";

export function ConflictModal() {
  const t = useT();
  const queue = useConflictStore((s) => s.queue);
  const isModalOpen = useConflictStore((s) => s.isModalOpen);
  const dismissCurrent = useConflictStore((s) => s.dismissCurrent);

  const [diffOnly, setDiffOnly] = useState(false);
  const [mobileTab, setMobileTab] = useState<"diff" | "local" | "server">("diff");
  const [resolving, setResolving] = useState<ConflictResolutionAction | null>(null);

  const active = queue[0];

  const diffLines = useMemo(() => {
    if (!active) return [];
    const lines = computeLineDiff(active.localContent, active.serverContent);
    return diffOnly ? lines.filter((l) => l.type !== "equal") : lines;
  }, [active, diffOnly]);

  if (!isModalOpen || !active) return null;

  const handleAction = async (action: ConflictResolutionAction) => {
    if (resolving) return;
    setResolving(action);
    try {
      await active.onResolve(action);
      dismissCurrent();
      toast.success(t("conflict.resolved"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setResolving(null);
    }
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-labelledby="conflict-modal-title"
      data-testid="conflict-modal"
      className="fixed inset-0 z-[var(--z-overlay,50)] flex items-center justify-center bg-black/35 backdrop-blur-[2px] p-3 sm:p-6"
    >
      <GlassCard tier="l3" className="flex max-h-[90dvh] w-full max-w-4xl flex-col gap-4 overflow-hidden">
        {/* Header */}
        <div className="flex items-start justify-between gap-3 border-b border-[var(--border)] pb-3">
          <div className="flex items-start gap-2.5 min-w-0">
            <AlertTriangle className="mt-0.5 size-5 shrink-0 text-[var(--warning)]" aria-hidden="true" />
            <div className="min-w-0">
              <h2 id="conflict-modal-title" className="text-[17px] font-semibold text-[var(--foreground)]">
                {t("conflict.title")}
                {queue.length > 1 && <span className="ml-2 text-[12px] text-[var(--muted-foreground)]">({queue.length})</span>}
              </h2>
              <p className="text-[13px] text-[var(--muted-foreground)]">
                {t("conflict.subtitle", {
                  expected: active.expectedRevision,
                  server: active.serverRevision,
                })}
              </p>
            </div>
          </div>

          <button
            type="button"
            onClick={() => setDiffOnly((v) => !v)}
            className="shrink-0 rounded-[var(--radius-sm)] border border-[var(--border)] px-2.5 py-1.5 text-[12px] font-medium text-[var(--foreground)] hover:bg-[var(--accent)] cursor-pointer"
          >
            {diffOnly ? t("conflict.showFull") : t("conflict.diffOnly")}
          </button>
        </div>

        {/* Mobile Tabs (<640px) */}
        <div className="flex sm:hidden rounded-[var(--radius-sm)] border border-[var(--border)] p-1 gap-1">
          {(["diff", "local", "server"] as const).map((tab) => (
            <button
              key={tab}
              type="button"
              onClick={() => setMobileTab(tab)}
              className={cn(
                "flex-1 rounded-[var(--radius-xs)] py-1.5 text-[12px] font-medium cursor-pointer",
                mobileTab === tab ? "bg-[var(--primary)] text-[var(--primary-foreground)]" : "text-[var(--muted-foreground)]",
              )}
            >
              {tab === "diff" ? t("conflict.tabDiff") : tab === "local" ? t("conflict.localLabel") : t("conflict.serverLabel")}
            </button>
          ))}
        </div>

        {/* Diff & Comparison Viewer */}
        <div data-testid="conflict-diff-viewer" className="min-h-0 flex-1 overflow-auto space-y-3">
          {/* Desktop side-by-side raw snapshots */}
          <div className="hidden sm:grid sm:grid-cols-2 gap-3">
            <div className="rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] p-3">
              <div className="mb-1.5 flex items-center justify-between text-[12px] font-medium text-[var(--muted-foreground)]">
                <span>{t("conflict.localLabel")}</span>
                <span className="tabular-nums">v{active.expectedRevision}</span>
              </div>
              <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-words font-mono text-[12px] text-[var(--foreground)]">
                {active.localContent}
              </pre>
            </div>

            <div className="rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] p-3">
              <div className="mb-1.5 flex items-center justify-between text-[12px] font-medium text-[var(--muted-foreground)]">
                <span>{t("conflict.serverLabel")}</span>
                <span className="tabular-nums">v{active.serverRevision}</span>
              </div>
              <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-words font-mono text-[12px] text-[var(--foreground)]">
                {active.serverContent}
              </pre>
            </div>
          </div>

          {/* Mobile single-pane view when local/server tab is active */}
          {mobileTab !== "diff" && (
            <div className="sm:hidden rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] p-3">
              <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-words font-mono text-[12px]">
                {mobileTab === "local" ? active.localContent : active.serverContent}
              </pre>
            </div>
          )}

          {/* Unified line-by-line diff */}
          <div className={cn("mokki-diff-viewer rounded-[var(--radius-sm)] border border-[var(--border)] overflow-hidden", mobileTab !== "diff" && "hidden sm:block")}>
            <div className="max-h-56 overflow-auto font-mono text-[12px]">
              {diffLines.length === 0 ? (
                <p className="p-3 text-center text-[var(--muted-foreground)]">{t("conflict.noDiff")}</p>
              ) : (
                diffLines.map((line, idx) => (
                  <div
                    key={idx}
                    className={cn(
                      "mokki-diff-line flex items-start gap-2 px-2.5 py-0.5 whitespace-pre-wrap break-all",
                      line.type === "added" && "mokki-diff-line--added",
                      line.type === "removed" && "mokki-diff-line--removed",
                      line.type === "equal" && "mokki-diff-line--context",
                    )}
                  >
                    <span className="mokki-diff-linenum w-8 shrink-0 text-right tabular-nums select-none">
                      {line.lineLeft ?? ""}
                    </span>
                    <span className="mokki-diff-linenum w-8 shrink-0 text-right tabular-nums select-none">
                      {line.lineRight ?? ""}
                    </span>
                    <span className="w-3 shrink-0 select-none font-bold">
                      {line.type === "added" ? "+" : line.type === "removed" ? "-" : " "}
                    </span>
                    <span className="mokki-diff-code min-w-0 flex-1">{line.text}</span>
                  </div>
                ))
              )}
            </div>
          </div>
        </div>

        {/* Three Deterministic Resolution Buttons */}
        <div className="flex flex-col-reverse gap-2 border-t border-[var(--border)] pt-3 sm:flex-row sm:items-center sm:justify-end">
          <Button
            data-testid="conflict-keep-local-btn"
            variant="outline"
            loading={resolving === "keep_local"}
            disabled={resolving !== null}
            onClick={() => void handleAction("keep_local")}
          >
            <Upload className="size-4" aria-hidden="true" />
            {t("conflict.keepLocal")}
          </Button>

          <Button
            data-testid="conflict-accept-server-btn"
            variant="outline"
            loading={resolving === "accept_server"}
            disabled={resolving !== null}
            onClick={() => void handleAction("accept_server")}
          >
            <Download className="size-4" aria-hidden="true" />
            {t("conflict.acceptServer")}
          </Button>

          <Button
            data-testid="conflict-save-copy-btn"
            variant="primary"
            loading={resolving === "save_copy"}
            disabled={resolving !== null}
            onClick={() => void handleAction("save_copy")}
          >
            <CopyPlus className="size-4" aria-hidden="true" />
            {t("conflict.saveCopy")}
          </Button>
        </div>
      </GlassCard>
    </div>
  );
}
