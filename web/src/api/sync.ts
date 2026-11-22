import { apiRequest, getInMemoryAccessToken } from "@/api/client";
import { getPrivateSessionSignal } from "@/lib/sessionSignal";

export type SyncEntityType =
  | "note"
  | "note_comment"
  | "mindmap"
  | "attachment"
  | "tag"
  | "tag_style"
  | "saved_filter"
  | "user_preference";

export interface SyncChangeItem {
  seq: number;
  entityType: SyncEntityType;
  entityId: string;
  op: "upsert" | "delete";
  revision?: number;
  deletedAt?: string | null;
  updatedAt?: string;
}

export interface SyncChangesResponse {
  items: SyncChangeItem[];
  latestSeq: number;
  hasMore: boolean;
}

export interface SyncHintEvent {
  seq?: number;
  latestSeq?: number;
  entityType?: SyncEntityType;
  entityId?: string;
  op?: "upsert" | "delete";
  revision?: number;
}

export const syncApi = {
  getChanges: (sinceSeq: number, limit = 200, signal?: AbortSignal) =>
    apiRequest<SyncChangesResponse>(`/api/v1/sync/changes?since_seq=${encodeURIComponent(String(sinceSeq))}&limit=${limit}`, {
      method: "GET",
      signal,
    }),

  /**
   * Opens a Fetch-based SSE connection carrying Authorization: Bearer and Last-Event-ID.
   */
  openEventStream: async (params: {
    lastEventId?: string;
    signal: AbortSignal;
    onEvent: (event: SyncHintEvent) => void;
    onConnected?: () => void;
  }): Promise<void> => {
    const token = getInMemoryAccessToken();
    if (!token) {
      throw new Error("Missing access token for sync SSE");
    }

    const combinedSignal =
      typeof AbortSignal.any === "function"
        ? AbortSignal.any([params.signal, getPrivateSessionSignal()])
        : params.signal;

    const headers: Record<string, string> = {
      Accept: "text/event-stream",
      Authorization: `Bearer ${token}`,
    };
    if (params.lastEventId) {
      headers["Last-Event-ID"] = params.lastEventId;
    }

    const response = await fetch("/api/v1/sync/events", {
      method: "GET",
      credentials: "include",
      cache: "no-store",
      headers,
      signal: combinedSignal,
    });

    if (!response.ok || !response.body) {
      throw new Error(`Sync SSE failed with status ${response.status}`);
    }

    params.onConnected?.();

    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";

    try {
      while (!combinedSignal.aborted) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        const chunks = buffer.split("\n\n");
        buffer = chunks.pop() ?? "";

        for (const chunk of chunks) {
          if (!chunk.trim()) continue;
          for (const line of chunk.split("\n")) {
            if (line.startsWith("data:")) {
              const raw = line.slice(5).trim();
              if (!raw) continue;
              try {
                const parsed = JSON.parse(raw) as SyncHintEvent;
                params.onEvent(parsed);
              } catch {
                // Ignore non-JSON heartbeat or comment lines
              }
            }
          }
        }
      }
    } finally {
      try {
        await reader.cancel();
      } catch {
        // Ignore already closed stream
      }
    }
  },
};
