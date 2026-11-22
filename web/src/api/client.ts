import { getPrivateSessionSignal, resetPrivateSession } from "@/lib/sessionSignal";

export interface ApiEnvelope<T> {
  data: T;
  meta?: {
    requestId?: string;
    serverTime?: string;
    nextCursor?: string;
    hasMore?: boolean;
    total?: number;
  };
}

export interface ApiErrorPayload {
  error?: {
    code?: string;
    message?: string;
    details?: Record<string, unknown>;
    requestId?: string;
  };
}

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details?: Record<string, unknown>;
  readonly requestId?: string;
  readonly retryAfterSeconds?: number;

  constructor(params: {
    status: number;
    code: string;
    message: string;
    details?: Record<string, unknown>;
    requestId?: string;
    retryAfterSeconds?: number;
  }) {
    super(params.message);
    this.name = "ApiError";
    this.status = params.status;
    this.code = params.code;
    this.details = params.details;
    this.requestId = params.requestId;
    this.retryAfterSeconds = params.retryAfterSeconds;
  }
}

export interface BootstrapStatus {
  initialized: boolean;
  recoveryKeyConfirmed: boolean;
  setupTokenRequired: boolean;
  version: string;
}

export interface AuthUser {
  id: string;
  username: string;
  displayName?: string;
  email?: string;
  role: "ADMIN" | "USER";
  twoFactorEnabled?: boolean;
  recoveryCodesRemaining?: number;
}

export interface BootstrapInitRequest {
  setupToken: string;
  username: string;
  displayName: string;
  password: string;
  instanceTimezone: string;
  siteTitle?: string;
}

export interface BootstrapInitResponse {
  user: AuthUser;
  accessToken: string;
  accessTokenExpiresAt: string;
  recoveryKey?: string;
  recoveryKeyFingerprint: string;
  recoveryKeyAcknowledgementRequired: boolean;
}

export interface AcknowledgeRecoveryRequest {
  recoveryKeyChecksum: string;
}

export interface LoginResponse {
  user: AuthUser;
  accessToken: string;
  accessTokenExpiresAt: string;
}

export interface TwoFactorChallengeDetails {
  challengeToken: string;
  expiresAt: string;
  methods: Array<"totp" | "recovery_code">;
}

export interface VerifyTwoFactorRequest {
  challengeToken: string;
  code: string;
  method: "totp" | "recovery_code";
}

// ============================================================================
// In-Memory Access Token & Cross-Tab BroadcastChannel ("mokkinote_auth")
// ============================================================================

const AUTH_CHANNEL_NAME = "mokkinote_auth";
const TOKEN_REFRESH_BUFFER_MS = 30_000;

interface AuthBroadcastMessage {
  type: "TOKEN_REFRESHED" | "LOGGED_OUT";
  accessToken?: string;
  expiresAt?: string;
}

let inMemoryAccessToken: string | null = null;
let inMemoryExpiresAtMs: number | null = null;
let refreshInFlight: Promise<string> | null = null;
let authChannel: BroadcastChannel | null = null;
const remoteLogoutListeners = new Set<() => void>();

function ensureAuthChannel(): BroadcastChannel | null {
  if (authChannel) return authChannel;
  if (typeof BroadcastChannel === "undefined") return null;
  try {
    authChannel = new BroadcastChannel(AUTH_CHANNEL_NAME);
    authChannel.onmessage = (event: MessageEvent<AuthBroadcastMessage>) => {
      const msg = event.data;
      if (!msg || typeof msg !== "object") return;
      if (msg.type === "TOKEN_REFRESHED" && msg.accessToken) {
        inMemoryAccessToken = msg.accessToken;
        inMemoryExpiresAtMs = msg.expiresAt ? Date.parse(msg.expiresAt) : null;
      } else if (msg.type === "LOGGED_OUT") {
        inMemoryAccessToken = null;
        inMemoryExpiresAtMs = null;
        for (const listener of remoteLogoutListeners) {
          listener();
        }
      }
    };
  } catch {
    authChannel = null;
  }
  return authChannel;
}

ensureAuthChannel();

export function onRemoteLogout(listener: () => void): () => void {
  remoteLogoutListeners.add(listener);
  return () => {
    remoteLogoutListeners.delete(listener);
  };
}

export function getInMemoryAccessToken(): string | null {
  return inMemoryAccessToken;
}

export function setInMemoryAccessToken(
  token: string | null,
  expiresAtIso?: string,
  options: { broadcast?: boolean } = { broadcast: true },
): void {
  inMemoryAccessToken = token;
  inMemoryExpiresAtMs = expiresAtIso ? Date.parse(expiresAtIso) : null;
  if (token) {
    resetPrivateSession();
  }
  if (options.broadcast) {
    const channel = ensureAuthChannel();
    if (channel) {
      try {
        if (token) {
          channel.postMessage({
            type: "TOKEN_REFRESHED",
            accessToken: token,
            expiresAt: expiresAtIso,
          } satisfies AuthBroadcastMessage);
        } else {
          channel.postMessage({ type: "LOGGED_OUT" } satisfies AuthBroadcastMessage);
        }
      } catch {
        // Ignore channel errors in restricted environments
      }
    }
  }
}

export function clearInMemoryAccessToken(options: { broadcast?: boolean } = { broadcast: true }): void {
  setInMemoryAccessToken(null, undefined, options);
}

function isTokenNearExpiry(): boolean {
  if (!inMemoryAccessToken) return true;
  if (inMemoryExpiresAtMs === null || Number.isNaN(inMemoryExpiresAtMs)) return false;
  return Date.now() >= inMemoryExpiresAtMs - TOKEN_REFRESH_BUFFER_MS;
}

// ============================================================================
// Signal Composition & Error Parsing
// ============================================================================

function combineSignals(a?: AbortSignal, b?: AbortSignal): AbortSignal | undefined {
  if (!a) return b;
  if (!b) return a;
  if (typeof AbortSignal.any === "function") {
    return AbortSignal.any([a, b]);
  }
  const ctrl = new AbortController();
  const onAbort = () => ctrl.abort(a.aborted ? a.reason : b.reason);
  if (a.aborted || b.aborted) {
    onAbort();
    return ctrl.signal;
  }
  a.addEventListener("abort", onAbort, { once: true });
  b.addEventListener("abort", onAbort, { once: true });
  return ctrl.signal;
}

async function parseApiError(response: Response): Promise<ApiError> {
  const retryAfterHeader = response.headers.get("Retry-After");
  const retryAfterParsed = retryAfterHeader ? Number.parseInt(retryAfterHeader, 10) : undefined;
  let code = "HTTP_ERROR";
  let message = `Request failed with status ${response.status}`;
  let details: Record<string, unknown> | undefined;
  let requestId: string | undefined;

  try {
    const payload = (await response.json()) as ApiErrorPayload;
    if (payload?.error) {
      code = payload.error.code || code;
      message = payload.error.message || message;
      details = payload.error.details;
      requestId = payload.error.requestId;
    }
  } catch {
    // Response may not contain JSON body
  }

  return new ApiError({
    status: response.status,
    code,
    message,
    details,
    requestId,
    retryAfterSeconds: Number.isFinite(retryAfterParsed) ? retryAfterParsed : undefined,
  });
}

// ============================================================================
// Single-Flight Token Refresh
// ============================================================================

export async function refreshAccessToken(): Promise<string> {
  if (refreshInFlight) {
    return refreshInFlight;
  }

  refreshInFlight = (async () => {
    const response = await fetch("/api/v1/auth/refresh", {
      method: "POST",
      credentials: "include",
      cache: "no-store",
      headers: {
        "Content-Type": "application/json",
        "X-Requested-With": "MokkiNote",
      },
      body: "{}",
    });

    if (!response.ok) {
      clearInMemoryAccessToken({ broadcast: false });
      throw await parseApiError(response);
    }

    const envelope = (await response.json()) as ApiEnvelope<{
      accessToken: string;
      accessTokenExpiresAt?: string;
    }>;

    const token = envelope.data?.accessToken;
    if (!token) {
      throw new ApiError({
        status: 500,
        code: "INVALID_REFRESH_RESPONSE",
        message: "Refresh response missing accessToken",
      });
    }

    setInMemoryAccessToken(token, envelope.data.accessTokenExpiresAt, { broadcast: true });
    return token;
  })().finally(() => {
    refreshInFlight = null;
  });

  return refreshInFlight;
}

// ============================================================================
// Core Request Helper
// ============================================================================

export interface ApiRequestOptions {
  method?: "GET" | "POST" | "PUT" | "PATCH" | "DELETE";
  body?: unknown;
  headers?: Record<string, string>;
  signal?: AbortSignal;
  /** Public endpoints skip bearer injection, privateSessionSignal binding, and 401 refresh. */
  public?: boolean;
  /** Cookie-authenticated endpoints attach X-Requested-With: MokkiNote for CSRF protection. */
  cookieCsrf?: boolean;
  idempotencyKey?: string;
  ifMatch?: string | number;
}

export async function apiRequest<T>(path: string, options: ApiRequestOptions = {}): Promise<ApiEnvelope<T>> {
  const {
    method = "GET",
    body,
    headers: customHeaders = {},
    signal,
    public: isPublic = false,
    cookieCsrf = false,
    idempotencyKey,
    ifMatch,
  } = options;

  const effectiveSignal = isPublic ? signal : combineSignals(signal, getPrivateSessionSignal());

  const execute = async (token: string | null): Promise<Response> => {
    const headers = new Headers(customHeaders);
    if (body !== undefined && !(body instanceof FormData) && !headers.has("Content-Type")) {
      headers.set("Content-Type", "application/json; charset=utf-8");
    }
    if (cookieCsrf) {
      headers.set("X-Requested-With", "MokkiNote");
    }
    if (idempotencyKey) {
      headers.set("Idempotency-Key", idempotencyKey);
    }
    if (ifMatch !== undefined) {
      headers.set("If-Match", `"${String(ifMatch)}"`);
    }
    if (!isPublic && token) {
      headers.set("Authorization", `Bearer ${token}`);
    }

    return fetch(path, {
      method,
      credentials: "include",
      cache: "no-store",
      headers,
      signal: effectiveSignal,
      body:
        body === undefined
          ? undefined
          : body instanceof FormData
            ? body
            : JSON.stringify(body),
    });
  };

  let token = inMemoryAccessToken;
  if (!isPublic && isTokenNearExpiry() && token) {
    try {
      token = await refreshAccessToken();
    } catch {
      // Fall through and let reactive 401 path decide
    }
  }

  let response = await execute(token);

  // Single-flight reactive 401 refresh retry (never triggered on 428 TWO_FACTOR_REQUIRED or public endpoints)
  if (!isPublic && response.status === 401) {
    try {
      const freshToken = await refreshAccessToken();
      response = await execute(freshToken);
    } catch {
      throw await parseApiError(response);
    }
  }

  if (!response.ok) {
    throw await parseApiError(response);
  }

  if (response.status === 204) {
    return { data: undefined as T };
  }

  return (await response.json()) as ApiEnvelope<T>;
}

// ============================================================================
// Typed M1 API Endpoints
// ============================================================================

export const apiClient = {
  bootstrap: {
    getStatus: (signal?: AbortSignal) =>
      apiRequest<BootstrapStatus>("/api/v1/bootstrap/status", {
        method: "GET",
        public: true,
        signal,
      }),

    init: (payload: BootstrapInitRequest, idempotencyKey?: string) =>
      apiRequest<BootstrapInitResponse>("/api/v1/bootstrap/init", {
        method: "POST",
        public: true,
        body: payload,
        idempotencyKey,
      }),

    acknowledgeRecovery: (payload: AcknowledgeRecoveryRequest) =>
      apiRequest<{ recoveryKeyConfirmed: boolean }>("/api/v1/bootstrap/acknowledge-recovery", {
        method: "POST",
        body: payload,
      }),
  },

  auth: {
    login: (payload: { username: string; password: string }) =>
      apiRequest<LoginResponse>("/api/v1/auth/login", {
        method: "POST",
        public: true,
        body: payload,
      }),

    verifyTwoFactor: (payload: VerifyTwoFactorRequest) =>
      apiRequest<LoginResponse>("/api/v1/auth/2fa/verify", {
        method: "POST",
        public: true,
        headers: {
          Authorization: `Bearer ${payload.challengeToken}`,
        },
        body: payload,
      }),

    getMe: (signal?: AbortSignal) =>
      apiRequest<AuthUser>("/api/v1/auth/me", {
        method: "GET",
        signal,
      }),

    logout: () =>
      apiRequest<void>("/api/v1/auth/logout", {
        method: "POST",
        public: true,
        cookieCsrf: true,
        body: {},
      }),
  },
};
