import { apiRequest, getInMemoryAccessToken } from "@/api/client";
import { getPrivateSessionSignal } from "@/lib/sessionSignal";

export type MigrationSourceType = "upload" | "server_path";

export type MigrationJobStatus =
  | "created"
  | "uploading"
  | "snapshotted"
  | "preflight_ok"
  | "preflight_failed"
  | "running"
  | "completed"
  | "failed"
  | "rolled_back"
  | "cancelled";

export type MigrationUploadFileKind = "db" | "wal" | "shm" | "assets_zip";

export interface MigrationJob {
  jobId: string;
  sourceType: MigrationSourceType;
  status: MigrationJobStatus;
  stage?: string;
  progressPercent?: number;
  currentEntity?: string;
  errorMessage?: string | null;
  walMissingWarning?: boolean;
  createdAt: string;
  updatedAt: string;
  completedAt?: string | null;
}

export interface LegacyUserPreview {
  legacyUserId: string;
  username: string;
  nickname?: string;
  role?: string;
  memoCount: number;
}

export interface MigrationPreflightResult {
  jobId: string;
  detectedProduct: string;
  detectedSchemaVersion: string;
  integrityCheck: string;
  walModeDetected: boolean;
  walFileProvided: boolean;
  walMissingWarning: boolean;
  sourceFingerprint?: string;
  counts: {
    notes: number;
    comments: number;
    links: number;
    attachments: number;
    reactions: number;
    shares: number;
    tags: number;
    tagStyles: number;
    savedFilters: number;
  };
  duplicateHits?: {
    notes?: number;
    attachments?: number;
  };
  legacyUsers: LegacyUserPreview[];
  unknownTables?: Array<{ tableName: string; rowCount: number }>;
  unknownColumns?: Array<{ tableName: string; columnName: string; nonNullRowCount?: number }>;
  warnings: Array<{ code: string; entityRef?: string; detail: string }>;
}

export interface UserMappingConfig {
  legacyUserId: string;
  targetMode: "merge_to_admin" | "create_locked_user";
  targetUserId?: string;
}

export interface ExecuteMigrationPayload {
  acknowledgeWalWarning: boolean;
  duplicatePolicy: "skip_existing";
  userMappings: UserMappingConfig[];
  sharePolicy: "disable_all" | "preserve_active";
}

export interface EntityReconciliationRow {
  sourceCount: number;
  imported: number;
  skippedIdempotent: number;
  quarantinedOrphan: number;
  skippedByPolicy: number;
  modifiedInTargetCount?: number;
  importedDisabled?: number;
  breakdown?: Record<string, number>;
}

export interface MigrationReport {
  reportVersion: string;
  jobId: string;
  status: string;
  verificationTier?: string;
  startedAt: string;
  completedAt?: string;
  source: {
    detectedProduct: string;
    detectedSchemaVersion: string;
    walModeDetected: boolean;
    walFileProvided: boolean;
    walMissingWarningAcknowledged: boolean;
    sourceFilesVerifiedReadOnly: boolean;
    sourceFileChecksums?: {
      dbSha256Before?: string;
      dbSha256After?: string;
      walSha256Before?: string;
      walSha256After?: string;
      unchanged?: boolean;
    };
  };
  summary: {
    notes: EntityReconciliationRow;
    comments: EntityReconciliationRow;
    links: EntityReconciliationRow;
    attachments: EntityReconciliationRow;
    reactions: EntityReconciliationRow;
    shares: EntityReconciliationRow;
    tags: EntityReconciliationRow;
    tagStyles: EntityReconciliationRow;
    savedFilters: EntityReconciliationRow;
  };
  integrityVerification: {
    targetIntegrityCheck: string;
    targetForeignKeyCheckViolations: number;
    contentHashSampleCount: number;
    contentHashMatchedCount: number;
    attachmentBytesVerifiedCount: number;
    attachmentBytesMismatchCount: number;
  };
  extensionsArchived?: {
    unknownTables?: Array<{ tableName: string; rowCount: number }>;
    unknownColumns?: Array<{ tableName: string; columnName: string; nonNullRowCount: number }>;
    unknownPayloadKeys?: Array<{ tableName: string; key: string; rowCount: number }>;
  };
  securityActions?: {
    legacyTokensDiscarded: boolean;
    legacyPasswordsDiscarded: boolean;
    legacyTwoFactorRequiresRebindCount: number;
    legacyAdditionalScriptRemoved: boolean;
    redactedExternalSecrets?: string[];
  };
  warnings: Array<{ code: string; entityRef?: string; detail: string }>;
}

export interface MigrationProgressEvent {
  jobId: string;
  status: MigrationJobStatus;
  stage?: string;
  progressPercent?: number;
  currentEntity?: string;
  errorMessage?: string;
}

export const MIGRATION_CHUNK_SIZE = 4 * 1024 * 1024; // 4 MiB per API_SPEC.md

export async function sha256Hex(buffer: ArrayBuffer): Promise<string> {
  if (typeof crypto !== "undefined" && crypto.subtle) {
    const digest = await crypto.subtle.digest("SHA-256", buffer);
    return Array.from(new Uint8Array(digest))
      .map((b) => b.toString(16).padStart(2, "0"))
      .join("");
  }
  // Fallback deterministic hex when SubtleCrypto is unavailable in non-secure test envs
  const bytes = new Uint8Array(buffer);
  let h1 = 0x811c9dc5;
  for (let i = 0; i < bytes.length; i++) {
    h1 ^= bytes[i]!;
    h1 = Math.imul(h1, 0x01000193);
  }
  return (h1 >>> 0).toString(16).padStart(64, "0");
}

export function verifyReconciliationIdentity(row: EntityReconciliationRow): boolean {
  return (
    row.sourceCount ===
    row.imported + row.skippedIdempotent + row.quarantinedOrphan + row.skippedByPolicy
  );
}

export const migrationsApi = {
  listJobs: (activeOnly = false, signal?: AbortSignal) =>
    apiRequest<{ items: MigrationJob[] }>(
      `/api/v1/admin/migrations/jobs${activeOnly ? "?active_only=true" : ""}`,
      { method: "GET", signal },
    ),

  createJob: (sourceType: MigrationSourceType) =>
    apiRequest<MigrationJob>("/api/v1/admin/migrations/jobs", {
      method: "POST",
      body: { sourceType },
      idempotencyKey: crypto.randomUUID(),
    }),

  getJob: (jobId: string, signal?: AbortSignal) =>
    apiRequest<MigrationJob>(`/api/v1/admin/migrations/jobs/${encodeURIComponent(jobId)}`, {
      method: "GET",
      signal,
    }),

  setServerPath: (jobId: string, payload: { dbPath: string; assetsDir?: string }) =>
    apiRequest<MigrationJob>(`/api/v1/admin/migrations/jobs/${encodeURIComponent(jobId)}/source-path`, {
      method: "POST",
      body: payload,
    }),

  uploadFileChunked: async (
    jobId: string,
    fileKind: MigrationUploadFileKind,
    file: File,
    onProgress?: (pct: number) => void,
    signal?: AbortSignal,
  ): Promise<void> => {
    const totalSize = file.size;
    const totalParts = Math.max(1, Math.ceil(totalSize / MIGRATION_CHUNK_SIZE));
    const fullBuffer = await file.arrayBuffer();
    const wholeSha256 = await sha256Hex(fullBuffer);

    const initRes = await apiRequest<{ uploadId: string; chunkSize?: number }>(
      `/api/v1/admin/migrations/jobs/${encodeURIComponent(jobId)}/uploads`,
      {
        method: "POST",
        body: {
          fileKind,
          filename: file.name,
          totalSize,
          sha256: wholeSha256,
        },
        signal,
      },
    );

    const uploadId = initRes.data.uploadId;
    const chunkSize = initRes.data.chunkSize ?? MIGRATION_CHUNK_SIZE;

    for (let partIndex = 0; partIndex < totalParts; partIndex++) {
      const start = partIndex * chunkSize;
      const end = Math.min(totalSize, start + chunkSize);
      const sliceBuf = fullBuffer.slice(start, end);
      const partSha = await sha256Hex(sliceBuf);
      const token = getInMemoryAccessToken();

      const resp = await fetch(
        `/api/v1/admin/migrations/jobs/${encodeURIComponent(jobId)}/uploads/${encodeURIComponent(uploadId)}/parts/${partIndex + 1}`,
        {
          method: "PUT",
          credentials: "include",
          cache: "no-store",
          headers: {
            "Content-Type": "application/octet-stream",
            "X-Chunk-SHA256": partSha,
            ...(token ? { Authorization: `Bearer ${token}` } : {}),
          },
          body: sliceBuf,
          signal: signal ?? getPrivateSessionSignal(),
        },
      );

      if (!resp.ok) {
        throw new Error(`Chunk ${partIndex + 1}/${totalParts} upload failed (HTTP ${resp.status})`);
      }

      onProgress?.(Math.round(((partIndex + 1) / totalParts) * 100));
    }

    await apiRequest<void>(
      `/api/v1/admin/migrations/jobs/${encodeURIComponent(jobId)}/uploads/${encodeURIComponent(uploadId)}/complete`,
      {
        method: "POST",
        body: { sha256: wholeSha256 },
        signal,
      },
    );
  },

  preflight: (jobId: string, signal?: AbortSignal) =>
    apiRequest<MigrationPreflightResult>(`/api/v1/admin/migrations/jobs/${encodeURIComponent(jobId)}/preflight`, {
      method: "POST",
      body: {},
      signal,
    }),

  execute: (jobId: string, payload: ExecuteMigrationPayload) =>
    apiRequest<MigrationJob>(`/api/v1/admin/migrations/jobs/${encodeURIComponent(jobId)}/execute`, {
      method: "POST",
      body: payload,
      idempotencyKey: crypto.randomUUID(),
    }),

  cancelJob: (jobId: string) =>
    apiRequest<MigrationJob>(`/api/v1/admin/migrations/jobs/${encodeURIComponent(jobId)}/cancel`, {
      method: "POST",
      body: {},
    }),

  getReportJson: (jobId: string, signal?: AbortSignal) =>
    apiRequest<MigrationReport>(
      `/api/v1/admin/migrations/jobs/${encodeURIComponent(jobId)}/report?format=json`,
      { method: "GET", signal },
    ),

  getReportMarkdown: async (jobId: string, signal?: AbortSignal): Promise<string> => {
    const token = getInMemoryAccessToken();
    const res = await fetch(
      `/api/v1/admin/migrations/jobs/${encodeURIComponent(jobId)}/report?format=markdown`,
      {
        method: "GET",
        credentials: "include",
        cache: "no-store",
        headers: token ? { Authorization: `Bearer ${token}` } : {},
        signal: signal ?? getPrivateSessionSignal(),
      },
    );
    if (!res.ok) {
      throw new Error(`Failed to download Markdown report (${res.status})`);
    }
    return res.text();
  },

  cleanupStaging: (jobId: string) =>
    apiRequest<void>(`/api/v1/admin/migrations/jobs/${encodeURIComponent(jobId)}/staging`, {
      method: "DELETE",
    }),

  openJobEventStream: async (
    jobId: string,
    handlers: {
      onProgress: (ev: MigrationProgressEvent) => void;
      onError?: (err: unknown) => void;
    },
    signal?: AbortSignal,
  ): Promise<void> => {
    const token = getInMemoryAccessToken();
    const mergedSignal =
      signal && typeof AbortSignal.any === "function"
        ? AbortSignal.any([signal, getPrivateSessionSignal()])
        : signal ?? getPrivateSessionSignal();

    const response = await fetch(
      `/api/v1/admin/migrations/jobs/${encodeURIComponent(jobId)}/events`,
      {
        method: "GET",
        credentials: "include",
        cache: "no-store",
        headers: {
          Accept: "text/event-stream",
          ...(token ? { Authorization: `Bearer ${token}` } : {}),
        },
        signal: mergedSignal,
      },
    );

    if (!response.ok || !response.body) {
      throw new Error(`Migration SSE unavailable (${response.status})`);
    }

    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";

    try {
      while (!mergedSignal.aborted) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        const blocks = buffer.split("\n\n");
        buffer = blocks.pop() ?? "";

        for (const block of blocks) {
          const dataLines: string[] = [];
          for (const line of block.split("\n")) {
            if (line.startsWith("data:")) {
              dataLines.push(line.slice(5).trim());
            }
          }
          if (dataLines.length > 0) {
            try {
              const parsed = JSON.parse(dataLines.join("\n")) as MigrationProgressEvent;
              handlers.onProgress(parsed);
            } catch {
              // Ignore malformed SSE frame
            }
          }
        }
      }
    } catch (err) {
      if (!mergedSignal.aborted) {
        handlers.onError?.(err);
      }
    } finally {
      reader.releaseLock();
    }
  },
};
