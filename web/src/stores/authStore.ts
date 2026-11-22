import { create } from "zustand";
import {
  apiClient,
  type AuthUser,
  type BootstrapStatus,
  clearInMemoryAccessToken,
  onRemoteLogout,
  refreshAccessToken,
  setInMemoryAccessToken,
} from "@/api/client";
import { abortPrivateSession, resetPrivateSession } from "@/lib/sessionSignal";

export type SyncStatus = "synced" | "syncing" | "offline" | "conflict" | "resyncing";

let queryCacheClearHook: (() => void) | null = null;

export function registerQueryCacheClearHook(clearFn: () => void): void {
  queryCacheClearHook = clearFn;
}

function purgeSensitiveClientState(): void {
  abortPrivateSession();
  queryCacheClearHook?.();
  try {
    sessionStorage.clear();
  } catch {
    // Ignore restricted storage
  }
}

interface AuthStoreState {
  bootstrapStatus: BootstrapStatus | null;
  user: AuthUser | null;
  isInitialized: boolean;
  isLoading: boolean;
  initError: string | null;
  syncStatus: SyncStatus;
  conflictCount: number;

  initialize: () => Promise<void>;
  refreshBootstrapStatus: () => Promise<BootstrapStatus | null>;
  setAuthenticatedSession: (params: {
    user: AuthUser;
    accessToken: string;
    accessTokenExpiresAt?: string;
  }) => void;
  markInitializedWithPendingRecovery: () => void;
  markRecoveryKeyConfirmed: () => void;
  setSyncStatus: (status: SyncStatus, conflictCount?: number) => void;
  logout: () => Promise<void>;
}

export const useAuthStore = create<AuthStoreState>((set, get) => ({
  bootstrapStatus: null,
  user: null,
  isInitialized: false,
  isLoading: false,
  initError: null,
  syncStatus: "synced",
  conflictCount: 0,

  initialize: async () => {
    set({ isLoading: true, initError: null });
    try {
      const statusRes = await apiClient.bootstrap.getStatus();
      const bootstrapStatus = statusRes.data;
      set({ bootstrapStatus });

      if (!bootstrapStatus.initialized) {
        set({ user: null, isInitialized: true, isLoading: false });
        return;
      }

      // Attempt silent cookie-based access token recovery on page load
      try {
        await refreshAccessToken();
        resetPrivateSession();
        const meRes = await apiClient.auth.getMe();
        set({
          user: meRes.data,
          isInitialized: true,
          isLoading: false,
        });
      } catch {
        clearInMemoryAccessToken({ broadcast: false });
        set({
          user: null,
          isInitialized: true,
          isLoading: false,
        });
      }
    } catch (err) {
      set({
        isInitialized: true,
        isLoading: false,
        initError: err instanceof Error ? err.message : "Failed to connect to server",
      });
    }
  },

  refreshBootstrapStatus: async () => {
    try {
      const res = await apiClient.bootstrap.getStatus();
      set({ bootstrapStatus: res.data });
      return res.data;
    } catch {
      return null;
    }
  },

  setAuthenticatedSession: ({ user, accessToken, accessTokenExpiresAt }) => {
    resetPrivateSession();
    setInMemoryAccessToken(accessToken, accessTokenExpiresAt, { broadcast: true });
    set({ user, initError: null });
  },

  markInitializedWithPendingRecovery: () => {
    const prev = get().bootstrapStatus;
    set({
      bootstrapStatus: {
        initialized: true,
        recoveryKeyConfirmed: false,
        setupTokenRequired: false,
        version: prev?.version ?? "0.1.0",
      },
    });
  },

  markRecoveryKeyConfirmed: () => {
    const prev = get().bootstrapStatus;
    if (!prev) return;
    set({
      bootstrapStatus: {
        ...prev,
        initialized: true,
        recoveryKeyConfirmed: true,
      },
    });
  },

  setSyncStatus: (syncStatus, conflictCount) => {
    set((prev) => ({
      syncStatus,
      conflictCount: conflictCount !== undefined ? conflictCount : prev.conflictCount,
    }));
  },

  logout: async () => {
    // Synchronously invalidate private session & memory caches BEFORE any network await
    purgeSensitiveClientState();
    clearInMemoryAccessToken({ broadcast: true });
    set({
      user: null,
      syncStatus: "synced",
      conflictCount: 0,
    });

    try {
      await apiClient.auth.logout();
    } catch {
      // Best-effort server logout; local state is already purged
    }
  },
}));

// Keep tabs synchronized on cross-tab logout broadcasts
onRemoteLogout(() => {
  purgeSensitiveClientState();
  useAuthStore.setState({
    user: null,
    syncStatus: "synced",
    conflictCount: 0,
  });
});
