import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Lock, LockOpen, RefreshCw, ShieldCheck } from "lucide-react";
import { type FormEvent, useState } from "react";
import { attachmentsApi, type StorageEncryptionJob } from "@/api/attachments";
import { Alert, Button, GlassCard, Input, toast } from "@/components/ui";
import { useT } from "@/i18n";

export function StorageEncryptionPanel() {
  const t = useT();
  const queryClient = useQueryClient();
  const [confirmingTarget, setConfirmingTarget] = useState<boolean | null>(null);
  const [password, setPassword] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [activeJobId, setActiveJobId] = useState<string | null>(null);

  const statusQuery = useQuery({
    queryKey: ["admin-storage-encryption"],
    queryFn: ({ signal }) => attachmentsApi.adminEncryption.getStatus(signal).then((r) => r.data),
    refetchInterval: (query) => {
      const st = query.state.data;
      if (st?.activeJob && (st.activeJob.status === "pending" || st.activeJob.status === "running")) {
        return 2000;
      }
      return false;
    },
  });

  const jobIdToPoll = activeJobId ?? statusQuery.data?.activeJob?.jobId ?? null;

  const jobQuery = useQuery({
    queryKey: ["admin-storage-encryption-job", jobIdToPoll],
    enabled: Boolean(jobIdToPoll),
    queryFn: ({ signal }) => attachmentsApi.adminEncryption.getJob(jobIdToPoll!, signal).then((r) => r.data),
    refetchInterval: (query) => {
      const job = query.state.data;
      if (job && (job.status === "pending" || job.status === "running")) {
        return 1500;
      }
      return false;
    },
  });

  const status = statusQuery.data;
  const activeJob: StorageEncryptionJob | null | undefined = jobQuery.data ?? status?.activeJob;
  const isBusy = activeJob?.status === "pending" || activeJob?.status === "running";

  const handleToggleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (confirmingTarget === null || !password.trim() || submitting) return;
    setSubmitting(true);
    try {
      const res = await attachmentsApi.adminEncryption.toggle(confirmingTarget, password);
      setActiveJobId(res.data.jobId);
      setConfirmingTarget(null);
      setPassword("");
      await queryClient.invalidateQueries({ queryKey: ["admin-storage-encryption"] });
      await queryClient.invalidateQueries({ queryKey: ["attachments"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setSubmitting(false);
    }
  };

  const handleRetryJob = async () => {
    if (!activeJob) return;
    try {
      const res = await attachmentsApi.adminEncryption.retryJob(activeJob.jobId);
      setActiveJobId(res.data.jobId);
      await queryClient.invalidateQueries({ queryKey: ["admin-storage-encryption"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const pct =
    activeJob && activeJob.total > 0
      ? Math.min(100, Math.round((activeJob.processed / activeJob.total) * 100))
      : activeJob?.status === "completed"
        ? 100
        : 0;

  return (
    <GlassCard tier="l2" className="p-5 space-y-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="space-y-1 max-w-2xl">
          <h2 className="flex items-center gap-2 text-[15px] font-semibold">
            <ShieldCheck className="size-4 text-[var(--primary)]" aria-hidden="true" />
            {t("attachments.encryption.title")}
          </h2>
          <p className="text-[13px] text-[var(--muted-foreground)] leading-relaxed">
            {t("attachments.encryption.desc")}
          </p>
        </div>

        <Button
          data-testid="admin-encryption-toggle"
          variant={status?.enabled ? "secondary" : "primary"}
          size="sm"
          disabled={statusQuery.isLoading || isBusy}
          onClick={() => setConfirmingTarget(!(status?.enabled ?? false))}
        >
          {status?.enabled ? (
            <>
              <LockOpen className="size-4" aria-hidden="true" />
              {t("attachments.encryption.disable")}
            </>
          ) : (
            <>
              <Lock className="size-4" aria-hidden="true" />
              {t("attachments.encryption.enable")}
            </>
          )}
        </Button>
      </div>

      {status && (
        <div className="flex flex-wrap gap-3 text-[12px] text-[var(--muted-foreground)]">
          <span>Plain: {status.counts.plain}</span>
          <span>Encrypted: {status.counts.encrypted}</span>
          {status.counts.encrypting > 0 && <span>Encrypting: {status.counts.encrypting}</span>}
          {status.counts.decrypting > 0 && <span>Decrypting: {status.counts.decrypting}</span>}
        </div>
      )}

      {confirmingTarget !== null && (
        <form
          onSubmit={handleToggleSubmit}
          className="rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/80 p-4 space-y-3"
        >
          <Input
            type="password"
            label={t("attachments.encryption.passwordPrompt")}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            required
          />
          <div className="flex items-center gap-2">
            <Button type="submit" size="sm" loading={submitting} disabled={!password.trim()}>
              {t("common.confirm")}
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => {
                setConfirmingTarget(null);
                setPassword("");
              }}
            >
              {t("common.cancel")}
            </Button>
          </div>
        </form>
      )}

      {activeJob && (
        <div
          data-testid="admin-encryption-progress"
          className="rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/70 p-3.5 space-y-2"
        >
          <div className="flex items-center justify-between text-[12px]">
            <span className="font-medium">
              {activeJob.status.toUpperCase()} ({activeJob.processed}/{activeJob.total})
            </span>
            <span className="tabular-nums text-[var(--muted-foreground)]">{pct}%</span>
          </div>
          <div className="h-2 w-full overflow-hidden rounded-full bg-[var(--muted)]">
            <div
              className="h-full bg-[var(--primary)] transition-[width] duration-300"
              style={{ width: `${pct}%` }}
            />
          </div>
          {(activeJob.status === "failed" || activeJob.status === "partial_failed") && (
            <Alert variant="warning" title={`Failed: ${activeJob.failed}`}>
              <div className="mt-2">
                <Button size="sm" variant="secondary" onClick={() => void handleRetryJob()}>
                  <RefreshCw className="size-3.5" aria-hidden="true" />
                  {t("common.retry")}
                </Button>
              </div>
            </Alert>
          )}
        </div>
      )}
    </GlassCard>
  );
}
