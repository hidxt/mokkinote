import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  DatabaseBackup,
  Download,
  FileArchive,
  FolderOpen,
  HardDrive,
  Paperclip,
  RefreshCw,
  ShieldAlert,
  Trash2,
  Upload,
  XCircle,
} from "lucide-react";
import { type ChangeEvent, useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import {
  type EntityReconciliationRow,
  type MigrationJob,
  type MigrationPreflightResult,
  type MigrationReport,
  type MigrationSourceType,
  migrationsApi,
  type UserMappingConfig,
  verifyReconciliationIdentity,
} from "@/api/migrations";
import { probeSqliteFile, type SqliteHeaderProbeResult } from "@/components/migration/walProbe";
import { Alert, Button, GlassCard, Input, toast } from "@/components/ui";
import { useT } from "@/i18n";
import { cn } from "@/lib/cn";
import { useAuthStore } from "@/stores/authStore";

const SESSION_JOB_KEY = "mokki:active-migration-job-id";

type WizardStep = 1 | 2 | 3 | 4 | 5;

function saveActiveJobId(jobId: string | null) {
  try {
    if (jobId) {
      sessionStorage.setItem(SESSION_JOB_KEY, jobId);
    } else {
      sessionStorage.removeItem(SESSION_JOB_KEY);
    }
  } catch {
    // Ignore storage errors
  }
}

function readActiveJobId(): string | null {
  try {
    return sessionStorage.getItem(SESSION_JOB_KEY);
  } catch {
    return null;
  }
}

function downloadBlob(filename: string, content: string, mime: string) {
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}

export function MigrationWizardPage() {
  const t = useT();
  const user = useAuthStore((s) => s.user);
  const isAdmin = user?.role === "ADMIN";

  const [step, setStep] = useState<WizardStep>(1);
  const [sourceMode, setSourceMode] = useState<MigrationSourceType>("upload");

  // Step 1: Upload files & 32-byte WAL header probe
  const [dbFile, setDbFile] = useState<File | null>(null);
  const [walFile, setWalFile] = useState<File | null>(null);
  const [shmFile, setShmFile] = useState<File | null>(null);
  const [assetsZip, setAssetsZip] = useState<File | null>(null);
  const [headerProbe, setHeaderProbe] = useState<SqliteHeaderProbeResult | null>(null);
  const [walModalOpen, setWalModalOpen] = useState(false);
  const [walAckChecked, setWalAckChecked] = useState(false);
  const [uploadPct, setUploadPct] = useState(0);
  const walInputRef = useRef<HTMLInputElement>(null);

  // Step 1b: Server local read-only path
  const [serverDbPath, setServerDbPath] = useState("");
  const [serverAssetsDir, setServerAssetsDir] = useState("");

  // Active Job, Preflight, Mapping & Report state
  const [job, setJob] = useState<MigrationJob | null>(null);
  const [preflight, setPreflight] = useState<MigrationPreflightResult | null>(null);
  const [userMappings, setUserMappings] = useState<Record<string, UserMappingConfig["targetMode"]>>({});
  const [sharePolicy, setSharePolicy] = useState<"disable_all" | "preserve_active">("disable_all");
  const [report, setReport] = useState<MigrationReport | null>(null);
  const [recoveredBanner, setRecoveredBanner] = useState(false);
  const [busy, setBusy] = useState(false);

  // Automatic recovery of active/running jobs across page refresh / network drop
  useEffect(() => {
    if (!isAdmin) return;
    let active = true;
    const ctrl = new AbortController();

    void (async () => {
      try {
        const res = await migrationsApi.listJobs(true, ctrl.signal);
        if (!active) return;
        const activeJob = res.data.items.find((j) => j.status === "running" || j.status === "preflight_ok");
        if (activeJob) {
          setJob(activeJob);
          saveActiveJobId(activeJob.jobId);
          setRecoveredBanner(true);
          if (activeJob.status === "running") {
            setStep(3);
          }
          return;
        }
        const storedId = readActiveJobId();
        if (storedId) {
          const single = await migrationsApi.getJob(storedId, ctrl.signal);
          if (!active) return;
          setJob(single.data);
          if (single.data.status === "running") {
            setRecoveredBanner(true);
            setStep(3);
          } else if (single.data.status === "completed") {
            const rep = await migrationsApi.getReportJson(storedId, ctrl.signal);
            if (!active) return;
            setReport(rep.data);
            setStep(4);
          }
        }
      } catch {
        // Ignore recovery errors if server has no active job
      }
    })();

    return () => {
      active = false;
      ctrl.abort();
    };
  }, [isAdmin]);

  // Step 3: SSE progress stream + resilient polling fallback
  useEffect(() => {
    if (step !== 3 || !job?.jobId) return;
    let alive = true;
    const ctrl = new AbortController();

    const loadFinalReport = async (jobId: string) => {
      try {
        const rep = await migrationsApi.getReportJson(jobId, ctrl.signal);
        if (!alive) return;
        setReport(rep.data);
        setStep(4);
      } catch (err) {
        if (alive) {
          toast.error(err instanceof Error ? err.message : t("auth.error.network"));
        }
      }
    };

    const handleStatusUpdate = (next: Partial<MigrationJob>) => {
      if (!alive) return;
      setJob((prev) => (prev ? { ...prev, ...next } : prev));
      if (next.status === "completed") {
        void loadFinalReport(job.jobId);
      } else if (next.status === "failed" || next.status === "rolled_back" || next.status === "cancelled") {
        toast.error(next.errorMessage || `Migration ${next.status}`);
      }
    };

    void migrationsApi
      .openJobEventStream(
        job.jobId,
        {
          onProgress: (ev) => handleStatusUpdate(ev),
        },
        ctrl.signal,
      )
      .catch(() => {
        // Fallback polling below keeps progress fresh
      });

    const pollTimer = setInterval(() => {
      void migrationsApi
        .getJob(job.jobId, ctrl.signal)
        .then((res) => handleStatusUpdate(res.data))
        .catch(() => {
          // Transient polling error ignored
        });
    }, 1500);

    return () => {
      alive = false;
      ctrl.abort();
      clearInterval(pollTimer);
    };
  }, [step, job?.jobId, t]);

  const handleDbFileChange = async (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0] ?? null;
    setDbFile(file);
    setWalAckChecked(false);
    setHeaderProbe(null);
    if (!file) return;

    try {
      const probe = await probeSqliteFile(file);
      setHeaderProbe(probe);
      if (probe.isSqlite && probe.walModeDetected && !walFile) {
        setWalModalOpen(true);
      }
    } catch {
      setHeaderProbe({
        isSqlite: false,
        walModeDetected: false,
        writeVersion: 0,
        readVersion: 0,
        pageSize: 0,
        error: "Unable to read file header",
      });
    }
  };

  const handleWalFileChange = (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0] ?? null;
    setWalFile(file);
    if (file) {
      setWalModalOpen(false);
      setWalAckChecked(false);
    }
  };

  const runPreflightFlow = async () => {
    if (busy) return;

    if (sourceMode === "upload") {
      if (!dbFile || !headerProbe?.isSqlite) {
        toast.error(t("migration.upload.invalidSqlite"));
        return;
      }
      if (headerProbe.walModeDetected && !walFile && !walAckChecked) {
        setWalModalOpen(true);
        return;
      }
    } else if (!serverDbPath.trim()) {
      toast.error(t("setup.error.missingFields"));
      return;
    }

    setBusy(true);
    setUploadPct(0);
    try {
      const created = await migrationsApi.createJob(sourceMode);
      const jobId = created.data.jobId;
      setJob(created.data);
      saveActiveJobId(jobId);

      if (sourceMode === "upload" && dbFile) {
        await migrationsApi.uploadFileChunked(jobId, "db", dbFile, (pct) => setUploadPct(pct));
        if (walFile) {
          await migrationsApi.uploadFileChunked(jobId, "wal", walFile);
        }
        if (shmFile) {
          await migrationsApi.uploadFileChunked(jobId, "shm", shmFile);
        }
        if (assetsZip) {
          await migrationsApi.uploadFileChunked(jobId, "assets_zip", assetsZip);
        }
      } else {
        await migrationsApi.setServerPath(jobId, {
          dbPath: serverDbPath.trim(),
          assetsDir: serverAssetsDir.trim() || undefined,
        });
      }

      const pre = await migrationsApi.preflight(jobId);
      setPreflight(pre.data);
      const initialMappings: Record<string, UserMappingConfig["targetMode"]> = {};
      for (const u of pre.data.legacyUsers) {
        initialMappings[u.legacyUserId] = "merge_to_admin";
      }
      setUserMappings(initialMappings);
      setStep(2);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setBusy(false);
    }
  };

  const handleExecute = async () => {
    if (!job || !preflight || busy) return;
    if (preflight.walMissingWarning && !walAckChecked) {
      setWalModalOpen(true);
      return;
    }
    setBusy(true);
    try {
      const mappings: UserMappingConfig[] = preflight.legacyUsers.map((u) => ({
        legacyUserId: u.legacyUserId,
        targetMode: userMappings[u.legacyUserId] ?? "merge_to_admin",
        targetUserId: userMappings[u.legacyUserId] === "merge_to_admin" ? user?.id : undefined,
      }));
      const res = await migrationsApi.execute(job.jobId, {
        acknowledgeWalWarning: Boolean(preflight.walMissingWarning || walAckChecked),
        duplicatePolicy: "skip_existing",
        userMappings: mappings,
        sharePolicy,
      });
      setJob(res.data);
      setStep(3);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setBusy(false);
    }
  };

  const handleCancelJob = async () => {
    if (!job) return;
    try {
      const res = await migrationsApi.cancelJob(job.jobId);
      setJob(res.data);
      toast.warning(`Job ${res.data.status}`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleDownloadJsonReport = () => {
    if (!report) return;
    downloadBlob(`mokkinote-migration-report-${report.jobId}.json`, JSON.stringify(report, null, 2), "application/json");
  };

  const handleDownloadMarkdownReport = async () => {
    if (!job) return;
    try {
      const md = await migrationsApi.getReportMarkdown(job.jobId);
      downloadBlob(`mokkinote-migration-report-${job.jobId}.md`, md, "text/markdown;charset=utf-8");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleCleanupStaging = async () => {
    if (!job) return;
    try {
      await migrationsApi.cleanupStaging(job.jobId);
      toast.success("Staging cleaned");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const summaryRows = useMemo<Array<{ key: string; row: EntityReconciliationRow }>>(() => {
    if (!report) return [];
    return Object.entries(report.summary).map(([key, row]) => ({ key, row }));
  }, [report]);

  const allIdentitiesValid = useMemo(
    () => summaryRows.length > 0 && summaryRows.every(({ row }) => verifyReconciliationIdentity(row)),
    [summaryRows],
  );

  if (!isAdmin) {
    return (
      <Alert variant="warning" title={t("migration.title")}>
        {t("migration.adminOnly")}
      </Alert>
    );
  }

  const steps: Array<{ num: WizardStep; label: string }> = [
    { num: 1, label: t("migration.step.1") },
    { num: 2, label: t("migration.step.2") },
    { num: 3, label: t("migration.step.3") },
    { num: 4, label: t("migration.step.4") },
    { num: 5, label: t("migration.step.5") },
  ];

  return (
    <div className="space-y-5">
      {/* Header + 5-Step Progress Stepper */}
      <GlassCard tier="l2" className="p-5 space-y-4">
        <div className="space-y-1">
          <h1 className="flex items-center gap-2 text-[20px] font-semibold tracking-tight">
            <DatabaseBackup className="size-5 text-[var(--primary)]" aria-hidden="true" />
            {t("migration.title")}
          </h1>
          <p className="text-[13px] text-[var(--muted-foreground)]">{t("migration.subtitle")}</p>
        </div>

        <ol className="grid grid-cols-2 gap-2 sm:grid-cols-5">
          {steps.map(({ num, label }) => {
            const active = step === num;
            const completed = step > num;
            return (
              <li
                key={num}
                className={cn(
                  "rounded-[var(--radius-sm)] border px-3 py-2 text-[12px] font-medium transition-colors",
                  active
                    ? "border-[var(--primary)] bg-[var(--primary)]/12 text-[var(--primary)]"
                    : completed
                      ? "border-[var(--success)]/40 bg-[var(--success)]/8 text-[var(--success)]"
                      : "border-[var(--border)] text-[var(--muted-foreground)]",
                )}
              >
                {label}
              </li>
            );
          })}
        </ol>

        {recoveredBanner && (
          <Alert variant="info" title={t("migration.progress.recovered")}>
            Job ID: <code className="font-mono">{job?.jobId}</code>
          </Alert>
        )}
      </GlassCard>

      {/* STEP 1: Source Intake (4 MiB Chunked Upload OR Restricted Read-Only Server Path) */}
      {step === 1 && (
        <GlassCard tier="l2" data-testid="migration-step-upload" className="p-5 space-y-5">
          <div className="flex flex-wrap gap-2">
            <Button
              size="sm"
              variant={sourceMode === "upload" ? "primary" : "secondary"}
              onClick={() => setSourceMode("upload")}
            >
              <Upload className="size-4" aria-hidden="true" />
              {t("migration.mode.upload")}
            </Button>
            <Button
              size="sm"
              variant={sourceMode === "server_path" ? "primary" : "secondary"}
              onClick={() => setSourceMode("server_path")}
            >
              <HardDrive className="size-4" aria-hidden="true" />
              {t("migration.mode.serverPath")}
            </Button>
          </div>

          {sourceMode === "upload" ? (
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <label className="flex flex-col gap-1.5 rounded-[var(--radius-md)] border border-[var(--border)] bg-[var(--card)]/70 p-4 text-[13px]">
                <span className="font-medium">{t("migration.upload.dbLabel")}</span>
                <input
                  type="file"
                  accept=".db,.sqlite,.sqlite3"
                  data-testid="migration-db-input"
                  onChange={(e) => void handleDbFileChange(e)}
                  className="text-[12px]"
                />
                {dbFile && (
                  <span className="text-[11px] text-[var(--muted-foreground)]">
                    {dbFile.name} ({(dbFile.size / 1024).toFixed(1)} KB)
                  </span>
                )}
              </label>

              <label className="flex flex-col gap-1.5 rounded-[var(--radius-md)] border border-[var(--border)] bg-[var(--card)]/70 p-4 text-[13px]">
                <span className="font-medium">{t("migration.upload.walLabel")}</span>
                <input
                  ref={walInputRef}
                  type="file"
                  accept=".db-wal,.wal"
                  data-testid="migration-wal-input"
                  onChange={handleWalFileChange}
                  className="text-[12px]"
                />
                {walFile && <span className="text-[11px] text-[var(--success)]">{walFile.name}</span>}
              </label>

              <label className="flex flex-col gap-1.5 rounded-[var(--radius-md)] border border-[var(--border)] bg-[var(--card)]/70 p-4 text-[13px]">
                <span className="font-medium">{t("migration.upload.shmLabel")}</span>
                <input
                  type="file"
                  accept=".db-shm,.shm"
                  onChange={(e) => setShmFile(e.target.files?.[0] ?? null)}
                  className="text-[12px]"
                />
              </label>

              <label className="flex flex-col gap-1.5 rounded-[var(--radius-md)] border border-[var(--border)] bg-[var(--card)]/70 p-4 text-[13px]">
                <span className="font-medium flex items-center gap-1.5">
                  <FileArchive className="size-4" aria-hidden="true" />
                  {t("migration.upload.assetsLabel")}
                </span>
                <input
                  type="file"
                  accept=".zip"
                  onChange={(e) => setAssetsZip(e.target.files?.[0] ?? null)}
                  className="text-[12px]"
                />
              </label>
            </div>
          ) : (
            <div className="space-y-3 max-w-xl">
              <Input
                label={t("migration.path.dbLabel")}
                value={serverDbPath}
                onChange={(e) => setServerDbPath(e.target.value)}
                placeholder="/data/readonly-import/memos_prod.db"
              />
              <Input
                label={t("migration.path.assetsLabel")}
                value={serverAssetsDir}
                onChange={(e) => setServerAssetsDir(e.target.value)}
                placeholder="/data/readonly-import/assets"
              />
            </div>
          )}

          {/* Header Probe Feedback */}
          {sourceMode === "upload" && headerProbe && !headerProbe.isSqlite && (
            <Alert variant="danger" title={t("migration.upload.invalidSqlite")}>
              {headerProbe.error ?? t("migration.upload.invalidSqlite")}
            </Alert>
          )}

          {sourceMode === "upload" && headerProbe?.isSqlite && headerProbe.walModeDetected && (
            <Alert
              variant={walFile ? "success" : "warning"}
              title={walFile ? t("migration.upload.walDetectedOk") : t("migration.upload.walDetectedMissing")}
            >
              SQLite pageSize={headerProbe.pageSize}, writeVersion={headerProbe.writeVersion}, readVersion=
              {headerProbe.readVersion}
            </Alert>
          )}

          {busy && uploadPct > 0 && (
            <div className="space-y-1">
              <div className="h-2 w-full overflow-hidden rounded-full bg-[var(--muted)]">
                <div className="h-full bg-[var(--primary)] transition-[width]" style={{ width: `${uploadPct}%` }} />
              </div>
              <div className="text-right text-[11px] tabular-nums text-[var(--muted-foreground)]">{uploadPct}%</div>
            </div>
          )}

          <div className="flex justify-end">
            <Button
              loading={busy}
              disabled={sourceMode === "upload" ? !dbFile || !headerProbe?.isSqlite : !serverDbPath.trim()}
              onClick={() => void runPreflightFlow()}
            >
              {sourceMode === "upload" ? t("migration.startPreflight") : t("migration.startPathPreflight")}
              <ArrowRight className="size-4" aria-hidden="true" />
            </Button>
          </div>
        </GlassCard>
      )}

      {/* STEP 2: Dry-Run Preflight Summary & User/Share Mapping */}
      {step === 2 && preflight && (
        <GlassCard tier="l2" data-testid="migration-dryrun-summary" className="p-5 space-y-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-[16px] font-semibold">{t("migration.dryrun.title")}</h2>
            <div className="flex flex-wrap gap-2 text-[12px] text-[var(--muted-foreground)]">
              <span>
                {t("migration.dryrun.sourceVersion")}: <strong>{preflight.detectedProduct} {preflight.detectedSchemaVersion}</strong>
              </span>
              <span>·</span>
              <span>
                {t("migration.dryrun.integrity")}: <strong className="text-[var(--success)]">{preflight.integrityCheck}</strong>
              </span>
            </div>
          </div>

          {/* Entity Count Grid */}
          <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 lg:grid-cols-5">
            {Object.entries(preflight.counts).map(([entity, count]) => (
              <div
                key={entity}
                className="rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/70 p-3"
              >
                <div className="text-[11px] uppercase tracking-wider text-[var(--muted-foreground)]">{entity}</div>
                <div className="mt-1 text-[20px] font-semibold tabular-nums">{count}</div>
              </div>
            ))}
          </div>

          {preflight.warnings.length > 0 && (
            <Alert variant="warning" title={`${t("migration.report.warnings")} (${preflight.warnings.length})`}>
              <ul className="mt-1 list-disc pl-4 space-y-0.5 text-[12px]">
                {preflight.warnings.slice(0, 8).map((w, idx) => (
                  <li key={`${w.code}-${idx}`}>
                    <strong>{w.code}</strong>: {w.detail}
                  </li>
                ))}
              </ul>
            </Alert>
          )}

          {/* Legacy User Mapping */}
          <div className="space-y-2.5 border-t border-[var(--border)] pt-4">
            <h3 className="text-[14px] font-semibold">{t("migration.dryrun.userMapping")}</h3>
            <div className="space-y-2">
              {preflight.legacyUsers.map((lu) => (
                <div
                  key={lu.legacyUserId}
                  className="flex flex-wrap items-center justify-between gap-3 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/70 p-3 text-[13px]"
                >
                  <div>
                    <div className="font-medium">
                      {lu.username} {lu.nickname ? `(${lu.nickname})` : ""}
                    </div>
                    <div className="text-[11px] text-[var(--muted-foreground)]">
                      Legacy ID: {lu.legacyUserId} · {lu.memoCount} notes
                    </div>
                  </div>
                  <select
                    aria-label={`Map user ${lu.username}`}
                    value={userMappings[lu.legacyUserId] ?? "merge_to_admin"}
                    onChange={(e) =>
                      setUserMappings((prev) => ({
                        ...prev,
                        [lu.legacyUserId]: e.target.value as UserMappingConfig["targetMode"],
                      }))
                    }
                    className="h-9 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-2.5 text-[12px]"
                  >
                    <option value="merge_to_admin">{t("migration.dryrun.mergeToAdmin")}</option>
                    <option value="create_locked_user">{t("migration.dryrun.createLocked")}</option>
                  </select>
                </div>
              ))}
            </div>
          </div>

          {/* Legacy Share Link Policy (Disabled by Default) */}
          <div className="space-y-2 border-t border-[var(--border)] pt-4">
            <h3 className="text-[14px] font-semibold">{t("migration.dryrun.sharePolicy")}</h3>
            <div className="space-y-1.5 text-[13px]">
              <label className="flex items-center gap-2 cursor-pointer">
                <input
                  type="radio"
                  name="sharePolicy"
                  checked={sharePolicy === "disable_all"}
                  onChange={() => setSharePolicy("disable_all")}
                />
                <span>{t("migration.dryrun.disableShares")}</span>
              </label>
              <label className="flex items-center gap-2 cursor-pointer">
                <input
                  type="radio"
                  name="sharePolicy"
                  checked={sharePolicy === "preserve_active"}
                  onChange={() => setSharePolicy("preserve_active")}
                />
                <span>{t("migration.dryrun.preserveShares")}</span>
              </label>
            </div>
          </div>

          <div className="flex items-center justify-between pt-2">
            <Button variant="ghost" onClick={() => setStep(1)}>
              {t("common.back")}
            </Button>
            <Button loading={busy} onClick={() => void handleExecute()}>
              {t("migration.dryrun.execute")}
              <ArrowRight className="size-4" aria-hidden="true" />
            </Button>
          </div>
        </GlassCard>
      )}

      {/* STEP 3: Live Execution Progress */}
      {step === 3 && job && (
        <GlassCard tier="l2" className="p-6 space-y-4">
          <div className="flex items-center justify-between gap-2">
            <h2 className="flex items-center gap-2 text-[16px] font-semibold">
              <RefreshCw className="size-4 animate-spin text-[var(--primary)]" aria-hidden="true" />
              {t("migration.progress.title")}
            </h2>
            <span className="text-[13px] font-mono tabular-nums text-[var(--muted-foreground)]">
              {job.progressPercent ?? 0}%
            </span>
          </div>

          <div className="h-2.5 w-full overflow-hidden rounded-full bg-[var(--muted)]">
            <div
              className="h-full bg-[var(--primary)] transition-[width] duration-300"
              style={{ width: `${Math.min(100, Math.max(4, job.progressPercent ?? 0))}%` }}
            />
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 text-[12px] text-[var(--muted-foreground)]">
            <span>
              Stage: <strong>{job.stage || job.status}</strong>
              {job.currentEntity ? ` · ${job.currentEntity}` : ""}
            </span>
            <Button size="sm" variant="destructive" onClick={() => void handleCancelJob()}>
              <XCircle className="size-4" aria-hidden="true" />
              {t("migration.progress.cancel")}
            </Button>
          </div>
        </GlassCard>
      )}

      {/* STEP 4: Integrity Reconciliation & Sanitized Report */}
      {step === 4 && report && (
        <GlassCard tier="l2" className="p-5 space-y-5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h2 className="text-[16px] font-semibold">{t("migration.report.title")}</h2>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                data-testid="migration-report-download"
                size="sm"
                variant="secondary"
                onClick={handleDownloadJsonReport}
              >
                <Download className="size-4" aria-hidden="true" />
                {t("migration.report.downloadJson")}
              </Button>
              <Button size="sm" variant="secondary" onClick={() => void handleDownloadMarkdownReport()}>
                <Download className="size-4" aria-hidden="true" />
                {t("migration.report.downloadMd")}
              </Button>
              <Button size="sm" variant="ghost" onClick={() => void handleCleanupStaging()}>
                <Trash2 className="size-4" aria-hidden="true" />
                {t("migration.report.cleanupStaging")}
              </Button>
            </div>
          </div>

          {allIdentitiesValid && (
            <Alert variant="success" title={t("migration.report.identityPassed")}>
              integrity_check={report.integrityVerification.targetIntegrityCheck} · foreign_key_violations=
              {report.integrityVerification.targetForeignKeyCheckViolations} · content_hashes=
              {report.integrityVerification.contentHashMatchedCount}/{report.integrityVerification.contentHashSampleCount}
            </Alert>
          )}

          {/* Count Reconciliation Identity Table */}
          <div className="overflow-x-auto rounded-[var(--radius-sm)] border border-[var(--border)]">
            <table className="w-full border-collapse text-[13px]">
              <thead className="bg-[var(--muted)]/60 text-left text-[12px]">
                <tr>
                  <th className="px-3 py-2">Entity</th>
                  <th className="px-3 py-2 text-right">Source</th>
                  <th className="px-3 py-2 text-right">Imported</th>
                  <th className="px-3 py-2 text-right">Skipped (Idemp.)</th>
                  <th className="px-3 py-2 text-right">Quarantined</th>
                  <th className="px-3 py-2 text-right">Policy Skip</th>
                  <th className="px-3 py-2 text-center">Identity</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border)] tabular-nums">
                {summaryRows.map(({ key, row }) => {
                  const ok = verifyReconciliationIdentity(row);
                  return (
                    <tr key={key}>
                      <td className="px-3 py-2 font-medium">{key}</td>
                      <td className="px-3 py-2 text-right">{row.sourceCount}</td>
                      <td className="px-3 py-2 text-right text-[var(--success)] font-medium">{row.imported}</td>
                      <td className="px-3 py-2 text-right">{row.skippedIdempotent}</td>
                      <td className="px-3 py-2 text-right">{row.quarantinedOrphan}</td>
                      <td className="px-3 py-2 text-right">{row.skippedByPolicy}</td>
                      <td className="px-3 py-2 text-center">
                        {ok ? (
                          <CheckCircle2 className="inline size-4 text-[var(--success)]" aria-label="Identity verified" />
                        ) : (
                          <AlertTriangle className="inline size-4 text-[var(--destructive)]" aria-label="Identity mismatch" />
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>

          {/* Archived Unknown Extensions */}
          {report.extensionsArchived &&
            ((report.extensionsArchived.unknownTables?.length ?? 0) > 0 ||
              (report.extensionsArchived.unknownColumns?.length ?? 0) > 0 ||
              (report.extensionsArchived.unknownPayloadKeys?.length ?? 0) > 0) && (
              <div className="rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/70 p-4 space-y-2 text-[12px]">
                <h3 className="font-semibold text-[13px]">{t("migration.report.extensions")}</h3>
                <ul className="list-disc pl-4 space-y-0.5 text-[var(--muted-foreground)]">
                  {report.extensionsArchived.unknownTables?.map((tbl) => (
                    <li key={tbl.tableName}>
                      Table <code>{tbl.tableName}</code> ({tbl.rowCount} rows archived)
                    </li>
                  ))}
                  {report.extensionsArchived.unknownColumns?.map((col) => (
                    <li key={`${col.tableName}.${col.columnName}`}>
                      Column <code>{col.tableName}.{col.columnName}</code> ({col.nonNullRowCount} non-null rows archived)
                    </li>
                  ))}
                  {report.extensionsArchived.unknownPayloadKeys?.map((pk) => (
                    <li key={`${pk.tableName}.${pk.key}`}>
                      Payload key <code>{pk.tableName}.{pk.key}</code> ({pk.rowCount} rows archived)
                    </li>
                  ))}
                </ul>
              </div>
            )}

          {report.warnings.length > 0 && (
            <Alert variant="warning" title={`${t("migration.report.warnings")} (${report.warnings.length})`}>
              <ul className="mt-1 list-disc pl-4 space-y-0.5 text-[12px]">
                {report.warnings.map((w, i) => (
                  <li key={`${w.code}-${i}`}>
                    <strong>{w.code}</strong> {w.entityRef ? `(${w.entityRef})` : ""}: {w.detail}
                  </li>
                ))}
              </ul>
            </Alert>
          )}

          <div className="flex justify-end">
            <Button onClick={() => setStep(5)}>
              {t("migration.report.goSmoke")}
              <ArrowRight className="size-4" aria-hidden="true" />
            </Button>
          </div>
        </GlassCard>
      )}

      {/* STEP 5: One-Click Smoke Check */}
      {step === 5 && (
        <GlassCard tier="l2" className="p-6 space-y-4">
          <div className="flex items-start gap-3">
            <CheckCircle2 className="size-6 shrink-0 text-[var(--success)] mt-0.5" aria-hidden="true" />
            <div className="space-y-1">
              <h2 className="text-[18px] font-semibold">{t("migration.smoke.title")}</h2>
              <p className="text-[13px] text-[var(--muted-foreground)]">{t("migration.smoke.desc")}</p>
            </div>
          </div>

          <div className="flex flex-wrap gap-3 pt-2">
            <Link to="/">
              <Button>
                <FolderOpen className="size-4" aria-hidden="true" />
                {t("migration.smoke.openNotes")}
              </Button>
            </Link>
            <Link to="/attachments">
              <Button variant="secondary">
                <Paperclip className="size-4" aria-hidden="true" />
                {t("migration.smoke.openAttachments")}
              </Button>
            </Link>
            <Button
              variant="ghost"
              onClick={() => {
                saveActiveJobId(null);
                setJob(null);
                setPreflight(null);
                setReport(null);
                setDbFile(null);
                setWalFile(null);
                setShmFile(null);
                setAssetsZip(null);
                setHeaderProbe(null);
                setWalAckChecked(false);
                setStep(1);
              }}
            >
              {t("migration.smoke.newJob")}
            </Button>
          </div>
        </GlassCard>
      )}

      {/* Non-dismissible High-Risk WAL Missing Warning Modal */}
      {walModalOpen && (
        <div
          role="alertdialog"
          aria-modal="true"
          data-testid="migration-wal-warning-modal"
          className="fixed inset-0 z-[var(--z-modal,60)] flex items-center justify-center bg-black/55 p-4 backdrop-blur-xs"
        >
          <GlassCard tier="l3" className="w-full max-w-lg p-5 space-y-4 border border-[var(--warning)]">
            <div className="flex items-start gap-3">
              <ShieldAlert className="size-6 shrink-0 text-[var(--warning)] mt-0.5" aria-hidden="true" />
              <div className="space-y-1">
                <h2 className="text-[16px] font-semibold text-[var(--foreground)]">
                  {t("migration.walModal.title")}
                </h2>
                <p className="text-[13px] text-[var(--muted-foreground)] leading-relaxed">
                  {t("migration.walModal.body")}
                </p>
              </div>
            </div>

            <div className="flex flex-wrap gap-2">
              <Button
                variant="primary"
                size="sm"
                onClick={() => {
                  setWalModalOpen(false);
                  walInputRef.current?.click();
                }}
              >
                <Upload className="size-4" aria-hidden="true" />
                {t("migration.walModal.pickWal")}
              </Button>
            </div>

            <label className="flex items-start gap-2.5 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/80 p-3 text-[12px] cursor-pointer">
              <input
                type="checkbox"
                checked={walAckChecked}
                onChange={(e) => setWalAckChecked(e.target.checked)}
                className="mt-0.5"
              />
              <span>{t("migration.walModal.ackCheckbox")}</span>
            </label>

            <div className="flex justify-end gap-2">
              <Button
                variant="destructive"
                size="sm"
                disabled={!walAckChecked}
                onClick={() => setWalModalOpen(false)}
              >
                {t("migration.walModal.continue")}
              </Button>
            </div>
          </GlassCard>
        </div>
      )}
    </div>
  );
}
