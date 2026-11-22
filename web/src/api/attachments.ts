import { apiRequest, getInMemoryAccessToken } from "@/api/client";
import { getPrivateSessionSignal, registerObjectUrl } from "@/lib/sessionSignal";

export type AttachmentCategory = "image" | "audio" | "video" | "document" | "other";
export type AttachmentEncryptionState = "plain" | "encrypting" | "encrypted" | "decrypting";
export type AttachmentBlobStatus = "ready" | "missing_blob" | "external";

export interface Attachment {
  id: string;
  filename: string;
  mimeType: string;
  sizeBytes: number;
  category: AttachmentCategory;
  encryptionState: AttachmentEncryptionState;
  blobStatus: AttachmentBlobStatus;
  externalUrl?: string | null;
  noteIds?: string[];
  createdAt: string;
}

export interface MediaTicketResponse {
  mediaTicket: string;
  expiresAt: string;
}

export interface StorageEncryptionStatus {
  enabled: boolean;
  state: AttachmentEncryptionState;
  counts: {
    plain: number;
    encrypting: number;
    encrypted: number;
    decrypting: number;
  };
  activeJob?: StorageEncryptionJob | null;
}

export interface StorageEncryptionJob {
  jobId: string;
  targetEnabled: boolean;
  status: "pending" | "running" | "completed" | "failed" | "partial_failed";
  total: number;
  processed: number;
  failed: number;
  failedAttachmentIds?: string[];
  updatedAt?: string;
}

export function getAttachmentContentUrl(
  attachmentId: string,
  options?: { mediaTicket?: string; shareToken?: string; thumbnail?: boolean },
): string {
  const sp = new URLSearchParams();
  if (options?.mediaTicket) sp.set("media_ticket", options.mediaTicket);
  if (options?.shareToken) sp.set("share_token", options.shareToken);
  if (options?.thumbnail) sp.set("thumbnail", "true");
  const qs = sp.toString();
  return `/api/v1/attachments/${encodeURIComponent(attachmentId)}/content${qs ? `?${qs}` : ""}`;
}

export async function fetchAuthenticatedAttachmentBlobUrl(
  attachmentId: string,
  options?: { thumbnail?: boolean; signal?: AbortSignal },
): Promise<string> {
  const token = getInMemoryAccessToken();
  const signal =
    options?.signal && typeof AbortSignal.any === "function"
      ? AbortSignal.any([options.signal, getPrivateSessionSignal()])
      : options?.signal ?? getPrivateSessionSignal();

  const response = await fetch(getAttachmentContentUrl(attachmentId, { thumbnail: options?.thumbnail }), {
    method: "GET",
    credentials: "include",
    cache: "no-store",
    headers: token ? { Authorization: `Bearer ${token}` } : {},
    signal,
  });

  if (!response.ok) {
    throw new Error(`Failed to fetch attachment (${response.status})`);
  }

  const blob = await response.blob();
  return registerObjectUrl(URL.createObjectURL(blob));
}

export const attachmentsApi = {
  list: (
    params: { category?: AttachmentCategory; unlinked?: boolean; q?: string; cursor?: string; limit?: number } = {},
    signal?: AbortSignal,
  ) => {
    const sp = new URLSearchParams();
    if (params.category) sp.set("category", params.category);
    if (params.unlinked) sp.set("unlinked", "true");
    if (params.q) sp.set("q", params.q);
    if (params.cursor) sp.set("cursor", params.cursor);
    if (params.limit) sp.set("limit", String(params.limit));
    const qs = sp.toString();
    return apiRequest<{ items: Attachment[] }>(`/api/v1/attachments${qs ? `?${qs}` : ""}`, {
      method: "GET",
      signal,
    });
  },

  upload: (file: File, signal?: AbortSignal) => {
    const form = new FormData();
    form.append("file", file, file.name);
    return apiRequest<Attachment>("/api/v1/attachments", {
      method: "POST",
      body: form,
      signal,
      idempotencyKey: crypto.randomUUID(),
    });
  },

  remove: (attachmentId: string) =>
    apiRequest<void>(`/api/v1/attachments/${encodeURIComponent(attachmentId)}`, {
      method: "DELETE",
    }),

  deleteUnused: (attachmentIds: string[]) =>
    apiRequest<{ deletedCount: number }>("/api/v1/attachments/unused", {
      method: "DELETE",
      body: { attachmentIds },
    }),

  createMediaTicket: (attachmentId: string) =>
    apiRequest<MediaTicketResponse>(`/api/v1/attachments/${encodeURIComponent(attachmentId)}/media-ticket`, {
      method: "POST",
      body: {},
    }),

  adminEncryption: {
    getStatus: (signal?: AbortSignal) =>
      apiRequest<StorageEncryptionStatus>("/api/v1/admin/storage/encryption", {
        method: "GET",
        signal,
      }),

    toggle: (enabled: boolean, confirmPassword: string) =>
      apiRequest<StorageEncryptionJob>("/api/v1/admin/storage/encryption/toggle", {
        method: "POST",
        body: { enabled, confirmPassword },
      }),

    getJob: (jobId: string, signal?: AbortSignal) =>
      apiRequest<StorageEncryptionJob>(`/api/v1/admin/storage/encryption/jobs/${encodeURIComponent(jobId)}`, {
        method: "GET",
        signal,
      }),

    retryJob: (jobId: string) =>
      apiRequest<StorageEncryptionJob>(`/api/v1/admin/storage/encryption/jobs/${encodeURIComponent(jobId)}/retry`, {
        method: "POST",
        body: {},
      }),
  },
};
