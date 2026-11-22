import { apiRequest } from "@/api/client";
import type { AppearancePreference, MaterialPreference, PaletteId } from "@/utils/theme";
import type { Locale } from "@/i18n";
import type { NoteVisibility } from "@/api/notes";

export interface UserPreferences {
  appearance: AppearancePreference;
  material: MaterialPreference;
  palette: PaletteId;
  locale: Locale;
  defaultVisibility: NoteVisibility;
  weekStartDay: number;
  editorMode: "split" | "source" | "preview";
  revision: number;
}

export interface TwoFactorStatus {
  enabled: boolean;
  recoveryCodesRemaining: number;
}

export interface TwoFactorSetupResponse {
  secret: string;
  otpauthUri: string;
}

export interface ActiveSessionItem {
  id: string;
  deviceName?: string;
  clientType?: string;
  ipAddress?: string;
  lastActiveAt: string;
  createdAt: string;
  isCurrent: boolean;
}

export interface PersonalAccessTokenItem {
  id: string;
  name: string;
  prefixHint: string;
  expiresAt?: string | null;
  lastUsedAt?: string | null;
  createdAt: string;
}

export interface AdminInstanceSettings {
  siteTitle: string;
  siteDescription: string;
  instanceTimezone: string;
  maxUploadSizeMb: number;
  defaultContentLengthLimit: number;
  defaultReactions: string[];
}

export const settingsApi = {
  preferences: {
    get: (signal?: AbortSignal) =>
      apiRequest<UserPreferences>("/api/v1/me/preferences", { method: "GET", signal }),

    update: (payload: Partial<Omit<UserPreferences, "revision">> & { expectedRevision?: number }) =>
      apiRequest<UserPreferences>("/api/v1/me/preferences", {
        method: "PATCH",
        body: payload,
        ifMatch: payload.expectedRevision,
      }),
  },

  twoFactor: {
    getStatus: (signal?: AbortSignal) =>
      apiRequest<TwoFactorStatus>("/api/v1/auth/2fa/status", { method: "GET", signal }),

    setup: () =>
      apiRequest<TwoFactorSetupResponse>("/api/v1/auth/2fa/setup", { method: "POST", body: {} }),

    enable: (totpCode: string) =>
      apiRequest<{ recoveryCodes: string[] }>("/api/v1/auth/2fa/enable", {
        method: "POST",
        body: { totpCode },
      }),

    disable: (payload: { password: string; totpCode?: string; recoveryCode?: string }) =>
      apiRequest<void>("/api/v1/auth/2fa/disable", {
        method: "POST",
        body: payload,
      }),

    regenerateRecoveryCodes: (totpCode: string) =>
      apiRequest<{ recoveryCodes: string[] }>("/api/v1/auth/2fa/recovery-codes/regenerate", {
        method: "POST",
        body: { totpCode },
      }),
  },

  sessions: {
    list: (signal?: AbortSignal) =>
      apiRequest<{ items: ActiveSessionItem[] }>("/api/v1/auth/sessions", { method: "GET", signal }),

    revoke: (sessionId: string) =>
      apiRequest<void>(`/api/v1/auth/sessions/${encodeURIComponent(sessionId)}`, { method: "DELETE" }),

    logoutAll: () =>
      apiRequest<void>("/api/v1/auth/logout-all", { method: "POST", body: {} }),
  },

  tokens: {
    list: (signal?: AbortSignal) =>
      apiRequest<{ items: PersonalAccessTokenItem[] }>("/api/v1/auth/tokens", { method: "GET", signal }),

    create: (payload: { name: string; expiresInDays?: number | null }) =>
      apiRequest<{ token: PersonalAccessTokenItem; plaintextToken: string }>("/api/v1/auth/tokens", {
        method: "POST",
        body: payload,
      }),

    revoke: (tokenId: string) =>
      apiRequest<void>(`/api/v1/auth/tokens/${encodeURIComponent(tokenId)}`, { method: "DELETE" }),
  },

  adminSettings: {
    get: (signal?: AbortSignal) =>
      apiRequest<AdminInstanceSettings>("/api/v1/admin/settings", { method: "GET", signal }),

    update: (payload: Partial<AdminInstanceSettings>) =>
      apiRequest<AdminInstanceSettings>("/api/v1/admin/settings", {
        method: "PATCH",
        body: payload,
      }),
  },
};
