import { ApiError, apiRequest, getInMemoryAccessToken } from "@/api/client";
import type { Note } from "@/api/notes";
import { getPrivateSessionSignal } from "@/lib/sessionSignal";

// ============================================================================
// Admin BYOK Multimodal AI Provider Types (OpenAPI v1.1.0)
// ============================================================================

export type AIProviderType = "openai_compatible" | "anthropic" | "gemini";

export interface AdminAIProvider {
  id: string;
  name: string;
  providerType: AIProviderType;
  baseUrl: string;
  apiKeyHint: string;
  chatModel: string;
  visionModel: string;
  sttModel: string;
  enabled: boolean;
  isDefault: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface CreateAdminAIProviderRequest {
  name: string;
  providerType: AIProviderType;
  baseUrl: string;
  apiKey: string;
  chatModel?: string;
  visionModel?: string;
  sttModel?: string;
  enabled?: boolean;
  isDefault?: boolean;
}

export interface UpdateAdminAIProviderRequest {
  name?: string;
  providerType?: AIProviderType;
  baseUrl?: string;
  apiKey?: string;
  chatModel?: string;
  visionModel?: string;
  sttModel?: string;
  enabled?: boolean;
  isDefault?: boolean;
}

export interface TestAIProviderData {
  ok: boolean;
  latencyMs: number;
  checkedEndpoint?: string;
  errorDetail?: string | null;
}

// ============================================================================
// Niannian Workspace Types (OpenAPI v1.1.0)
// ============================================================================

export type NiannianParticleDensity = "low" | "medium" | "high";
export type NiannianMomentStatus = "chatting" | "diary_ready" | "saved";
export type NiannianMessageRole = "user" | "assistant";
export type NiannianInputMode = "text" | "voice" | "photo_greeting";
export type NiannianMemorySourceType = "auto_extracted" | "user_manual";

export interface NiannianSettings {
  companionName: string;
  personaPrompt: string;
  autoExtractMemories: boolean;
  particleDensity: NiannianParticleDensity;
  aiConfigured: boolean;
  sttConfigured: boolean;
  updatedAt: string;
}

export interface UpdateNiannianSettingsRequest {
  companionName?: string;
  personaPrompt?: string;
  autoExtractMemories?: boolean;
  particleDensity?: NiannianParticleDensity;
}

export interface NiannianMessage {
  id: string;
  momentId: string;
  seq: number;
  role: NiannianMessageRole;
  content: string;
  inputMode: NiannianInputMode;
  clientMessageId?: string | null;
  createdAt: string;
}

export interface NiannianMomentSummary {
  id: string;
  title: string;
  attachmentId?: string | null;
  attachmentUrl?: string | null;
  momentDate: string;
  status: NiannianMomentStatus;
  diaryTitle: string;
  diaryExcerpt: string;
  lastMessageExcerpt: string;
  messageCount: number;
  savedNoteId?: string | null;
  revision: number;
  createdAt: string;
  updatedAt: string;
}

export interface NiannianMomentDetail extends NiannianMomentSummary {
  diaryContent: string;
  diaryRevision: number;
  messages: NiannianMessage[];
}

export interface NiannianMemory {
  id: string;
  content: string;
  sourceType: NiannianMemorySourceType;
  sourceMomentId?: string | null;
  sourceMomentTitle?: string | null;
  sourceQuote: string;
  createdAt: string;
  updatedAt: string;
}

export interface NiannianChatResult {
  userMessage: NiannianMessage;
  assistantMessage: NiannianMessage;
  extractedMemories: NiannianMemory[];
}

export interface NiannianDiaryResult {
  momentId: string;
  diaryTitle: string;
  diaryContent: string;
  diaryRevision: number;
  status: NiannianMomentStatus;
  revision: number;
}

export interface SaveNiannianDiaryResult {
  moment: NiannianMomentDetail;
  note: Note;
  alreadySaved: boolean;
}

// ============================================================================
// Admin AI Provider API
// ============================================================================

export const adminAiApi = {
  listProviders: (signal?: AbortSignal) =>
    apiRequest<{ items: AdminAIProvider[] }>("/api/v1/admin/ai/providers", {
      method: "GET",
      signal,
    }),

  createProvider: (payload: CreateAdminAIProviderRequest) =>
    apiRequest<AdminAIProvider>("/api/v1/admin/ai/providers", {
      method: "POST",
      body: payload,
      idempotencyKey: crypto.randomUUID(),
    }),

  updateProvider: (providerId: string, payload: UpdateAdminAIProviderRequest) =>
    apiRequest<AdminAIProvider>(`/api/v1/admin/ai/providers/${encodeURIComponent(providerId)}`, {
      method: "PATCH",
      body: payload,
    }),

  deleteProvider: (providerId: string) =>
    apiRequest<void>(`/api/v1/admin/ai/providers/${encodeURIComponent(providerId)}`, {
      method: "DELETE",
    }),

  testProvider: (providerId: string) =>
    apiRequest<TestAIProviderData>(`/api/v1/admin/ai/providers/${encodeURIComponent(providerId)}/test`, {
      method: "POST",
      body: {},
    }),
};

// ============================================================================
// Internal SSE Frame Parser (bound to privateSessionSignal)
// ============================================================================

function mergeSignals(signal?: AbortSignal): AbortSignal {
  const sessionSig = getPrivateSessionSignal();
  if (signal && typeof AbortSignal.any === "function") {
    return AbortSignal.any([signal, sessionSig]);
  }
  return signal ?? sessionSig;
}

async function consumeSseResponse(
  response: Response,
  onFrame: (eventName: string, data: string) => void,
  signal: AbortSignal,
): Promise<void> {
  if (!response.body) return;
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";

  try {
    while (!signal.aborted) {
      const { done, value } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, "\n");
      const blocks = buffer.split("\n\n");
      buffer = blocks.pop() ?? "";

      for (const block of blocks) {
        let eventName = "message";
        const dataLines: string[] = [];
        for (const line of block.split("\n")) {
          if (line.startsWith("event:")) {
            eventName = line.slice(6).trim();
          } else if (line.startsWith("data:")) {
            dataLines.push(line.slice(5).trim());
          }
        }
        if (dataLines.length > 0) {
          onFrame(eventName, dataLines.join("\n"));
        }
      }
    }
  } finally {
    reader.releaseLock();
  }
}

async function parseErrorResponse(response: Response): Promise<ApiError> {
  let code = "INTERNAL_ERROR";
  let message = `Request failed (${response.status})`;
  let details: Record<string, unknown> | undefined;
  try {
    const body = (await response.json()) as {
      error?: { code?: string; message?: string; details?: Record<string, unknown> };
    };
    if (body?.error) {
      code = body.error.code ?? code;
      message = body.error.message ?? message;
      details = body.error.details;
    }
  } catch {
    // Non-JSON error body
  }
  return new ApiError({ status: response.status, code, message, details });
}

// ============================================================================
// Niannian Workspace API
// ============================================================================

export const niannianApi = {
  getSettings: (signal?: AbortSignal) =>
    apiRequest<NiannianSettings>("/api/v1/niannian/settings", {
      method: "GET",
      signal,
    }),

  updateSettings: (payload: UpdateNiannianSettingsRequest) =>
    apiRequest<NiannianSettings>("/api/v1/niannian/settings", {
      method: "PATCH",
      body: payload,
    }),

  listMoments: (
    params: { view?: "recent" | "calendar"; date?: string; limit?: number } = {},
    signal?: AbortSignal,
  ) => {
    const sp = new URLSearchParams();
    if (params.view) sp.set("view", params.view);
    if (params.date) sp.set("date", params.date);
    if (params.limit) sp.set("limit", String(params.limit));
    const qs = sp.toString();
    return apiRequest<{ items: NiannianMomentSummary[] }>(`/api/v1/niannian/moments${qs ? `?${qs}` : ""}`, {
      method: "GET",
      signal,
    });
  },

  createMoment: (payload: {
    attachmentId?: string | null;
    title?: string;
    momentDate?: string;
    triggerPhotoGreeting?: boolean;
  }) =>
    apiRequest<NiannianMomentDetail>("/api/v1/niannian/moments", {
      method: "POST",
      body: payload,
      idempotencyKey: crypto.randomUUID(),
    }),

  getMoment: (momentId: string, signal?: AbortSignal) =>
    apiRequest<NiannianMomentDetail>(`/api/v1/niannian/moments/${encodeURIComponent(momentId)}`, {
      method: "GET",
      signal,
    }),

  updateMoment: (
    momentId: string,
    payload: {
      expectedRevision?: number;
      title?: string;
      momentDate?: string;
      diaryTitle?: string;
      diaryContent?: string;
    },
  ) =>
    apiRequest<NiannianMomentDetail>(`/api/v1/niannian/moments/${encodeURIComponent(momentId)}`, {
      method: "PATCH",
      body: payload,
      ifMatch: payload.expectedRevision,
    }),

  deleteMoment: (momentId: string, permanent = false) =>
    apiRequest<void>(
      `/api/v1/niannian/moments/${encodeURIComponent(momentId)}${permanent ? "?permanent=true" : ""}`,
      { method: "DELETE" },
    ),

  /**
   * Streams AI chat reply + memory extraction over SSE, with seamless fallback if server returns JSON.
   */
  chatStream: async (
    momentId: string,
    payload: { content: string; inputMode?: NiannianInputMode; clientMessageId?: string },
    callbacks: {
      onDelta?: (chunk: string) => void;
      onMemoryExtracted?: (memories: NiannianMemory[]) => void;
      onDone?: (result: Partial<NiannianChatResult>) => void;
    },
    signal?: AbortSignal,
  ): Promise<Partial<NiannianChatResult>> => {
    const mergedSignal = mergeSignals(signal);
    const token = getInMemoryAccessToken();
    const response = await fetch(`/api/v1/niannian/moments/${encodeURIComponent(momentId)}/chat`, {
      method: "POST",
      credentials: "include",
      cache: "no-store",
      headers: {
        "Content-Type": "application/json",
        Accept: "text/event-stream, application/json",
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
      },
      body: JSON.stringify(payload),
      signal: mergedSignal,
    });

    if (!response.ok) {
      throw await parseErrorResponse(response);
    }

    const contentType = response.headers.get("content-type") ?? "";
    if (contentType.includes("application/json")) {
      const json = (await response.json()) as { data: NiannianChatResult };
      if (json.data.assistantMessage?.content) {
        callbacks.onDelta?.(json.data.assistantMessage.content);
      }
      if (json.data.extractedMemories?.length) {
        callbacks.onMemoryExtracted?.(json.data.extractedMemories);
      }
      callbacks.onDone?.(json.data);
      return json.data;
    }

    let finalResult: Partial<NiannianChatResult> = {};
    const extracted: NiannianMemory[] = [];

    await consumeSseResponse(
      response,
      (eventName, raw) => {
        if (raw === "[DONE]") return;
        try {
          const parsed = JSON.parse(raw) as Record<string, unknown>;
          if (eventName === "delta" || typeof parsed.delta === "string" || typeof parsed.text === "string") {
            const chunk =
              (typeof parsed.delta === "string" && parsed.delta) ||
              (typeof parsed.text === "string" && parsed.text) ||
              (typeof parsed.content === "string" && eventName === "delta" ? parsed.content : "");
            if (chunk) callbacks.onDelta?.(chunk);
          }
          if (eventName === "memory_extracted") {
            const items = Array.isArray(parsed.memories)
              ? (parsed.memories as NiannianMemory[])
              : parsed.memory
                ? [parsed.memory as NiannianMemory]
                : (parsed as unknown as NiannianMemory).id
                  ? [parsed as unknown as NiannianMemory]
                  : [];
            if (items.length > 0) {
              extracted.push(...items);
              callbacks.onMemoryExtracted?.(items);
            }
          }
          if (eventName === "message_done" || eventName === "done") {
            if (parsed.assistantMessage) {
              finalResult = {
                userMessage: parsed.userMessage as NiannianMessage | undefined,
                assistantMessage: parsed.assistantMessage as NiannianMessage | undefined,
                extractedMemories: (parsed.extractedMemories as NiannianMemory[] | undefined) ?? extracted,
              };
            } else if ((parsed as unknown as NiannianMessage).id && (parsed as unknown as NiannianMessage).role === "assistant") {
              finalResult = {
                ...finalResult,
                assistantMessage: parsed as unknown as NiannianMessage,
                extractedMemories: extracted,
              };
            }
          }
          if (eventName === "error") {
            throw new ApiError({
              status: 502,
              code: String(parsed.code ?? "AI_UPSTREAM_ERROR"),
              message: String(parsed.message ?? "AI chat stream failed"),
            });
          }
        } catch (err) {
          if (err instanceof ApiError) throw err;
          if (eventName === "delta" && raw) {
            callbacks.onDelta?.(raw);
          }
        }
      },
      mergedSignal,
    );

    callbacks.onDone?.(finalResult);
    return finalResult;
  },

  /**
   * Streams or fetches AI-generated first-person diary entry for the moment.
   */
  generateDiaryStream: async (
    momentId: string,
    payload: { stream?: boolean; styleHint?: string } = { stream: true },
    callbacks: {
      onDelta?: (chunk: string) => void;
      onDone?: (result: NiannianDiaryResult) => void;
    } = {},
    signal?: AbortSignal,
  ): Promise<NiannianDiaryResult | null> => {
    const mergedSignal = mergeSignals(signal);
    const token = getInMemoryAccessToken();
    const response = await fetch(`/api/v1/niannian/moments/${encodeURIComponent(momentId)}/diary:generate`, {
      method: "POST",
      credentials: "include",
      cache: "no-store",
      headers: {
        "Content-Type": "application/json",
        Accept: "text/event-stream, application/json",
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
      },
      body: JSON.stringify(payload),
      signal: mergedSignal,
    });

    if (!response.ok) {
      throw await parseErrorResponse(response);
    }

    const contentType = response.headers.get("content-type") ?? "";
    if (contentType.includes("application/json")) {
      const json = (await response.json()) as { data: NiannianDiaryResult };
      callbacks.onDone?.(json.data);
      return json.data;
    }

    let finalDiary: NiannianDiaryResult | null = null;
    await consumeSseResponse(
      response,
      (eventName, raw) => {
        if (raw === "[DONE]") return;
        try {
          const parsed = JSON.parse(raw) as Record<string, unknown>;
          if (eventName === "delta" || typeof parsed.delta === "string" || typeof parsed.text === "string") {
            const chunk =
              (typeof parsed.delta === "string" && parsed.delta) ||
              (typeof parsed.text === "string" && parsed.text) ||
              "";
            if (chunk) callbacks.onDelta?.(chunk);
          }
          if (eventName === "done" || eventName === "diary_done" || typeof parsed.diaryContent === "string") {
            finalDiary = parsed as unknown as NiannianDiaryResult;
          }
        } catch {
          if (eventName === "delta" && raw) callbacks.onDelta?.(raw);
        }
      },
      mergedSignal,
    );

    if (finalDiary) {
      callbacks.onDone?.(finalDiary);
    }
    return finalDiary;
  },

  saveDiaryAsNote: (momentId: string, idempotencyKey?: string) => {
    const key = idempotencyKey ?? crypto.randomUUID();
    return apiRequest<SaveNiannianDiaryResult>(
      `/api/v1/niannian/moments/${encodeURIComponent(momentId)}/diary:save-note`,
      {
        method: "POST",
        idempotencyKey: key,
        body: { idempotencyKey: key },
      },
    );
  },

  transcribeAudio: (audio: Blob, filename = "voice.webm", language?: string, signal?: AbortSignal) => {
    const form = new FormData();
    form.append("audio", audio, filename);
    if (language) form.append("language", language);
    return apiRequest<{ text: string; language?: string | null }>("/api/v1/niannian/transcribe", {
      method: "POST",
      body: form,
      signal,
    });
  },

  listMemories: (signal?: AbortSignal) =>
    apiRequest<{ items: NiannianMemory[] }>("/api/v1/niannian/memories", {
      method: "GET",
      signal,
    }),

  createMemory: (payload: { content: string; sourceMomentId?: string | null; sourceQuote?: string }) =>
    apiRequest<NiannianMemory>("/api/v1/niannian/memories", {
      method: "POST",
      body: payload,
      idempotencyKey: crypto.randomUUID(),
    }),

  deleteMemory: (memoryId: string) =>
    apiRequest<void>(`/api/v1/niannian/memories/${encodeURIComponent(memoryId)}`, {
      method: "DELETE",
    }),
};
