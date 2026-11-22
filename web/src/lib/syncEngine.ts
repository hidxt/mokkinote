import type { QueryClient } from "@tanstack/react-query";
import { ApiError } from "@/api/client";
import { type SyncChangeItem, syncApi } from "@/api/sync";
import { getPrivateSessionSignal, subscribePrivateSessionAbort } from "@/lib/sessionSignal";
import { useAuthStore } from "@/stores/authStore";
import { useConflictStore } from "@/stores/conflictStore";

const INITIAL_BACKOFF_MS = 1000;
const MAX_BACKOFF_MS = 30_000;
const PULL_DEBOUNCE_MS = 200;

export class SyncEngine {
  private queryClient: QueryClient;
  private running = false;
  private lastSeq = 0;
  private loopAbort: AbortController | null = null;
  private pullTimer: ReturnType<typeof setTimeout> | null = null;
  private pulling = false;
  private unsubscribeSessionAbort: (() => void) | null = null;
  private remoteListeners = new Set<(item: SyncChangeItem) => void>();

  constructor(queryClient: QueryClient) {
    this.queryClient = queryClient;
  }

  getLastSeq(): number {
    return this.lastSeq;
  }

  onRemoteChange(listener: (item: SyncChangeItem) => void): () => void {
    this.remoteListeners.add(listener);
    return () => {
      this.remoteListeners.delete(listener);
    };
  }

  start(): void {
    if (this.running) return;
    this.running = true;
    this.loopAbort = new AbortController();

    this.unsubscribeSessionAbort = subscribePrivateSessionAbort(() => {
      this.stop();
      useConflictStore.getState().clearAll();
    });

    window.addEventListener("online", this.handleOnline);
    window.addEventListener("offline", this.handleOffline);
    document.addEventListener("visibilitychange", this.handleVisibility);

    void this.pullDelta();
    void this.runSseLoop();
  }

  stop(): void {
    this.running = false;
    if (this.pullTimer) {
      clearTimeout(this.pullTimer);
      this.pullTimer = null;
    }
    this.loopAbort?.abort();
    this.loopAbort = null;
    this.unsubscribeSessionAbort?.();
    this.unsubscribeSessionAbort = null;
    window.removeEventListener("online", this.handleOnline);
    window.removeEventListener("offline", this.handleOffline);
    document.removeEventListener("visibilitychange", this.handleVisibility);
  }

  private handleOnline = () => {
    if (!this.running) return;
    void this.pullDelta();
  };

  private handleOffline = () => {
    if (!this.running) return;
    if (useConflictStore.getState().queue.length === 0) {
      useAuthStore.getState().setSyncStatus("offline");
    }
  };

  private handleVisibility = () => {
    if (!this.running || document.visibilityState !== "visible") return;
    void this.pullDelta();
  };

  private schedulePull(): void {
    if (this.pullTimer) return;
    this.pullTimer = setTimeout(() => {
      this.pullTimer = null;
      void this.pullDelta();
    }, PULL_DEBOUNCE_MS);
  }

  async pullDelta(): Promise<void> {
    if (!this.running || this.pulling) return;
    if (typeof navigator !== "undefined" && !navigator.onLine) {
      useAuthStore.getState().setSyncStatus("offline");
      return;
    }

    this.pulling = true;
    const auth = useAuthStore.getState();
    const hasConflicts = useConflictStore.getState().queue.length > 0;
    if (!hasConflicts) {
      auth.setSyncStatus("syncing");
    }

    try {
      let hasMore = true;
      let iterations = 0;

      while (hasMore && iterations < 20 && this.running && !getPrivateSessionSignal().aborted) {
        iterations++;
        const res = await syncApi.getChanges(this.lastSeq, 200, this.loopAbort?.signal);
        const { items, latestSeq, hasMore: more } = res.data;

        for (const item of items) {
          this.applyChange(item);
        }

        if (typeof latestSeq === "number" && latestSeq > this.lastSeq) {
          this.lastSeq = latestSeq;
        }
        hasMore = Boolean(more && items.length > 0);
      }

      if (useConflictStore.getState().queue.length === 0) {
        useAuthStore.getState().setSyncStatus("synced", 0);
      }
    } catch (err) {
      if (err instanceof ApiError && (err.status === 410 || err.code === "SYNC_CURSOR_EXPIRED")) {
        // 410 SYNC_CURSOR_EXPIRED -> rebuild full baseline
        useAuthStore.getState().setSyncStatus("resyncing");
        this.lastSeq = 0;
        await this.queryClient.invalidateQueries();
        try {
          const resetRes = await syncApi.getChanges(0, 1, this.loopAbort?.signal);
          this.lastSeq = resetRes.data.latestSeq ?? 0;
        } catch {
          // Ignore follow-up failure
        }
        if (useConflictStore.getState().queue.length === 0) {
          useAuthStore.getState().setSyncStatus("synced", 0);
        }
      } else if (typeof navigator !== "undefined" && !navigator.onLine) {
        useAuthStore.getState().setSyncStatus("offline");
      } else if (useConflictStore.getState().queue.length === 0) {
        useAuthStore.getState().setSyncStatus("synced", 0);
      }
    } finally {
      this.pulling = false;
    }
  }

  private applyChange(item: SyncChangeItem): void {
    for (const listener of this.remoteListeners) {
      try {
        listener(item);
      } catch {
        // Isolate listener error
      }
    }

    switch (item.entityType) {
      case "note":
        if (item.op === "delete") {
          this.queryClient.removeQueries({ queryKey: ["notes", "detail", item.entityId] });
        } else {
          void this.queryClient.invalidateQueries({ queryKey: ["notes", "detail", item.entityId] });
        }
        void this.queryClient.invalidateQueries({ queryKey: ["notes", "list"] });
        void this.queryClient.invalidateQueries({ queryKey: ["tags"] });
        void this.queryClient.invalidateQueries({ queryKey: ["calendar"] });
        break;
      case "note_comment":
        void this.queryClient.invalidateQueries({ queryKey: ["notes", "comments"] });
        void this.queryClient.invalidateQueries({ queryKey: ["notes", "detail"] });
        break;
      case "mindmap":
        void this.queryClient.invalidateQueries({ queryKey: ["mindmaps"] });
        break;
      case "attachment":
        void this.queryClient.invalidateQueries({ queryKey: ["attachments"] });
        break;
      case "tag":
      case "tag_style":
        void this.queryClient.invalidateQueries({ queryKey: ["tags"] });
        void this.queryClient.invalidateQueries({ queryKey: ["tag-styles"] });
        void this.queryClient.invalidateQueries({ queryKey: ["notes", "list"] });
        break;
      case "saved_filter":
        void this.queryClient.invalidateQueries({ queryKey: ["saved-filters"] });
        break;
      case "user_preference":
        void this.queryClient.invalidateQueries({ queryKey: ["preferences"] });
        break;
    }
  }

  private async runSseLoop(): Promise<void> {
    let delay = INITIAL_BACKOFF_MS;

    while (this.running && !getPrivateSessionSignal().aborted && this.loopAbort && !this.loopAbort.signal.aborted) {
      try {
        await syncApi.openEventStream({
          lastEventId: this.lastSeq > 0 ? String(this.lastSeq) : undefined,
          signal: this.loopAbort.signal,
          onConnected: () => {
            delay = INITIAL_BACKOFF_MS;
          },
          onEvent: () => {
            this.schedulePull();
          },
        });
      } catch {
        if (!this.running || getPrivateSessionSignal().aborted) break;
      }

      await new Promise<void>((resolve) => {
        const timer = setTimeout(resolve, delay);
        this.loopAbort?.signal.addEventListener(
          "abort",
          () => {
            clearTimeout(timer);
            resolve();
          },
          { once: true },
        );
      });

      delay = Math.min(delay * 2, MAX_BACKOFF_MS);
    }
  }
}
