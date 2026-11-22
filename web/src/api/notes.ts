import { apiRequest } from "@/api/client";

export type NoteStatus = "active" | "archived" | "deleted";
export type NoteVisibility = "private" | "protected" | "public";

export interface NoteProperties {
  hasLink?: boolean;
  hasTaskList?: boolean;
  hasCode?: boolean;
  hasIncompleteTasks?: boolean;
}

export interface NoteLocation {
  placeholder?: string;
  latitude?: number;
  longitude?: number;
}

export interface NoteReactionSummary {
  id: string;
  emoji: string;
  creatorId: string;
  createdAt?: string;
}

export interface Note {
  id: string;
  legacyUid?: string | null;
  ownerId: string;
  title?: string;
  contentMd: string;
  status: NoteStatus;
  visibility: NoteVisibility;
  isPinned: boolean;
  tags: string[];
  blurContent: boolean;
  properties?: NoteProperties;
  location?: NoteLocation | null;
  attachmentIds: string[];
  linkedMindmapIds?: string[];
  reactions?: NoteReactionSummary[];
  commentCount: number;
  revision: number;
  createdAt: string;
  updatedAt: string;
  deletedAt?: string | null;
}

export interface NoteComment {
  id: string;
  noteId: string;
  ownerId: string;
  parentCommentId?: string | null;
  contentMd: string;
  attachmentIds?: string[];
  revision: number;
  createdAt: string;
  updatedAt: string;
}

export interface NoteLinkRef {
  noteId: string;
  title?: string;
  snippet?: string;
  targetStatus: NoteStatus;
}

export interface NoteLinksResponse {
  links: NoteLinkRef[];
  backlinks: NoteLinkRef[];
}

export interface NoteShare {
  id: string;
  noteId: string;
  shareToken: string;
  enabled: boolean;
  expiresAt?: string | null;
  createdAt: string;
}

export interface TagItem {
  id: string;
  name: string;
  noteCount: number;
  backgroundColor?: string | null;
  blurContent?: boolean;
}

export interface TagStyle {
  id: string;
  pattern: string;
  backgroundColor?: string | null;
  blurContent: boolean;
}

export interface SavedFilter {
  id: string;
  title: string;
  expression: string;
  createdAt?: string;
}

export interface CalendarDayCount {
  date: string;
  count: number;
}

export interface CalendarStatsResponse {
  timezone: string;
  days: CalendarDayCount[];
}

export interface ListNotesParams {
  status?: NoteStatus;
  visibility?: NoteVisibility;
  tag?: string;
  pinned?: boolean;
  has_attachments?: boolean;
  has_incomplete_tasks?: boolean;
  date_from?: string;
  date_to?: string;
  q?: string;
  order_by?: "pinned_updated" | "updated_at" | "created_at";
  order_dir?: "desc" | "asc";
  cursor?: string;
  limit?: number;
}

function buildQuery(params: Record<string, string | number | boolean | undefined | null>): string {
  const sp = new URLSearchParams();
  for (const [key, val] of Object.entries(params)) {
    if (val !== undefined && val !== null && val !== "") {
      sp.set(key, String(val));
    }
  }
  const str = sp.toString();
  return str ? `?${str}` : "";
}

export const notesApi = {
  list: (params: ListNotesParams = {}, signal?: AbortSignal) =>
    apiRequest<{ items: Note[] }>(`/api/v1/notes${buildQuery(params as Record<string, string | number | boolean | undefined>)}`, {
      method: "GET",
      signal,
    }),

  get: (noteId: string, signal?: AbortSignal) =>
    apiRequest<Note>(`/api/v1/notes/${encodeURIComponent(noteId)}`, {
      method: "GET",
      signal,
    }),

  create: (
    payload: {
      contentMd: string;
      title?: string;
      visibility?: NoteVisibility;
      isPinned?: boolean;
      attachmentIds?: string[];
      linkedNoteIds?: string[];
      location?: NoteLocation | null;
      createdAt?: string;
    },
    idempotencyKey?: string,
  ) =>
    apiRequest<Note>("/api/v1/notes", {
      method: "POST",
      body: payload,
      idempotencyKey: idempotencyKey ?? crypto.randomUUID(),
    }),

  update: (
    noteId: string,
    payload: {
      expectedRevision: number;
      contentMd?: string;
      title?: string;
      visibility?: NoteVisibility;
      isPinned?: boolean;
      status?: NoteStatus;
      attachmentIds?: string[];
      linkedNoteIds?: string[];
      location?: NoteLocation | null;
      createdAt?: string;
    },
    idempotencyKey?: string,
  ) =>
    apiRequest<Note>(`/api/v1/notes/${encodeURIComponent(noteId)}`, {
      method: "PATCH",
      body: payload,
      ifMatch: payload.expectedRevision,
      idempotencyKey: idempotencyKey ?? crypto.randomUUID(),
    }),

  remove: (noteId: string, expectedRevision: number, permanent = false) =>
    apiRequest<void>(`/api/v1/notes/${encodeURIComponent(noteId)}${permanent ? "?permanent=true" : ""}`, {
      method: "DELETE",
      ifMatch: expectedRevision,
    }),

  restore: (noteId: string) =>
    apiRequest<Note>(`/api/v1/notes/${encodeURIComponent(noteId)}/restore`, {
      method: "POST",
      body: {},
    }),

  listComments: (noteId: string, signal?: AbortSignal) =>
    apiRequest<{ items: NoteComment[] }>(`/api/v1/notes/${encodeURIComponent(noteId)}/comments`, {
      method: "GET",
      signal,
    }),

  createComment: (noteId: string, payload: { contentMd: string; parentCommentId?: string | null; attachmentIds?: string[] }) =>
    apiRequest<NoteComment>(`/api/v1/notes/${encodeURIComponent(noteId)}/comments`, {
      method: "POST",
      body: payload,
      idempotencyKey: crypto.randomUUID(),
    }),

  deleteComment: (noteId: string, commentId: string) =>
    apiRequest<void>(`/api/v1/notes/${encodeURIComponent(noteId)}/comments/${encodeURIComponent(commentId)}`, {
      method: "DELETE",
    }),

  getLinks: (noteId: string, signal?: AbortSignal) =>
    apiRequest<NoteLinksResponse>(`/api/v1/notes/${encodeURIComponent(noteId)}/links`, {
      method: "GET",
      signal,
    }),

  replaceLinks: (noteId: string, linkedNoteIds: string[]) =>
    apiRequest<NoteLinksResponse>(`/api/v1/notes/${encodeURIComponent(noteId)}/links`, {
      method: "PUT",
      body: { linkedNoteIds },
    }),

  toggleReaction: (noteId: string, emoji: string) =>
    apiRequest<NoteReactionSummary>(`/api/v1/notes/${encodeURIComponent(noteId)}/reactions`, {
      method: "POST",
      body: { emoji },
    }),

  deleteReaction: (noteId: string, reactionId: string) =>
    apiRequest<void>(`/api/v1/notes/${encodeURIComponent(noteId)}/reactions/${encodeURIComponent(reactionId)}`, {
      method: "DELETE",
    }),

  listShares: (noteId: string) =>
    apiRequest<{ items: NoteShare[] }>(`/api/v1/notes/${encodeURIComponent(noteId)}/shares`, {
      method: "GET",
    }),

  createShare: (noteId: string, payload: { expiresAt?: string | null; enabled?: boolean }) =>
    apiRequest<NoteShare>(`/api/v1/notes/${encodeURIComponent(noteId)}/shares`, {
      method: "POST",
      body: payload,
    }),

  updateShare: (noteId: string, shareId: string, payload: { enabled?: boolean; expiresAt?: string | null }) =>
    apiRequest<NoteShare>(`/api/v1/notes/${encodeURIComponent(noteId)}/shares/${encodeURIComponent(shareId)}`, {
      method: "PATCH",
      body: payload,
    }),

  deleteShare: (noteId: string, shareId: string) =>
    apiRequest<void>(`/api/v1/notes/${encodeURIComponent(noteId)}/shares/${encodeURIComponent(shareId)}`, {
      method: "DELETE",
    }),

  getPublicShare: (shareToken: string, signal?: AbortSignal) =>
    apiRequest<{ note: Note; attachments?: Array<{ id: string; filename: string; mimeType: string; sizeBytes: number }> }>(
      `/api/v1/public/shares/${encodeURIComponent(shareToken)}`,
      { method: "GET", public: true, signal },
    ),

  listTags: (signal?: AbortSignal) =>
    apiRequest<{ items: TagItem[] }>("/api/v1/tags", {
      method: "GET",
      signal,
    }),

  renameTag: (oldName: string, newName: string) =>
    apiRequest<void>("/api/v1/tags/rename", {
      method: "POST",
      body: { oldName, newName },
    }),

  listTagStyles: (signal?: AbortSignal) =>
    apiRequest<{ items: TagStyle[] }>("/api/v1/tag-styles", {
      method: "GET",
      signal,
    }),

  upsertTagStyle: (payload: { pattern: string; backgroundColor?: string | null; blurContent: boolean }) =>
    apiRequest<TagStyle>("/api/v1/tag-styles", {
      method: "PUT",
      body: payload,
    }),

  deleteTagStyle: (styleId: string) =>
    apiRequest<void>(`/api/v1/tag-styles/${encodeURIComponent(styleId)}`, {
      method: "DELETE",
    }),

  listSavedFilters: (signal?: AbortSignal) =>
    apiRequest<{ items: SavedFilter[] }>("/api/v1/saved-filters", {
      method: "GET",
      signal,
    }),

  getCalendarStats: (params: { year?: number; month?: number; from?: string; to?: string }, signal?: AbortSignal) =>
    apiRequest<CalendarStatsResponse>(
      `/api/v1/stats/calendar${buildQuery(params as Record<string, string | number | undefined>)}`,
      { method: "GET", signal },
    ),
};
