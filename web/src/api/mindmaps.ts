import { apiRequest } from "@/api/client";

export type MindmapLayoutMode = "mindmap_balanced" | "logic_right" | "logic_left" | "org_down";

export interface MindmapNodeStyle {
  fill?: string;
  stroke?: string;
  textColor?: string;
  shape?: "rounded" | "pill" | "underline" | "rect";
  icon?: string;
}

export interface MindmapLinkedNoteItem {
  nodeId: string;
  noteId: string;
  title: string;
  status: "active" | "archived" | "deleted";
  updatedAt?: string | null;
}

export interface MindmapNode {
  nodeId: string;
  text: string;
  note?: string;
  collapsed: boolean;
  style?: MindmapNodeStyle;
  linkedNoteIds: string[];
  children: MindmapNode[];
}

export interface MindmapDocument {
  id: string;
  title: string;
  schemaVersion: 1;
  layout: MindmapLayoutMode;
  revision: number;
  tree: MindmapNode;
  nodeCount?: number;
  linkedNoteCount?: number;
  status?: "active" | "archived" | "deleted";
  createdAt: string;
  updatedAt: string;
}

export const MINDMAP_MAX_DEPTH = 32;
export const MINDMAP_MAX_NODES = 2000;
export const MINDMAP_MAX_TEXT_LEN = 1000;
export const MINDMAP_MAX_NOTE_LEN = 10000;
export const MINDMAP_MAX_BYTES = 2 * 1024 * 1024;

export interface MindmapValidationResult {
  valid: boolean;
  error?: string;
  nodeCount: number;
  maxDepth: number;
}

export function validateMindmapTree(root: MindmapNode): MindmapValidationResult {
  const seenIds = new Set<string>();
  const visiting = new Set<MindmapNode>();
  let nodeCount = 0;
  let maxDepth = 0;

  function dfs(node: MindmapNode, depth: number): string | null {
    if (depth > MINDMAP_MAX_DEPTH) {
      return `Mindmap depth exceeds limit (${MINDMAP_MAX_DEPTH})`;
    }
    if (visiting.has(node)) {
      return "Cycle detected in mindmap tree";
    }
    if (!node.nodeId || seenIds.has(node.nodeId)) {
      return `Duplicate or empty nodeId: ${node.nodeId}`;
    }
    if (node.text.length > MINDMAP_MAX_TEXT_LEN) {
      return `Node text exceeds ${MINDMAP_MAX_TEXT_LEN} characters`;
    }
    if (node.note && node.note.length > MINDMAP_MAX_NOTE_LEN) {
      return `Node note exceeds ${MINDMAP_MAX_NOTE_LEN} characters`;
    }
    nodeCount++;
    if (nodeCount > MINDMAP_MAX_NODES) {
      return `Mindmap node count exceeds limit (${MINDMAP_MAX_NODES})`;
    }
    maxDepth = Math.max(maxDepth, depth);
    seenIds.add(node.nodeId);
    visiting.add(node);

    for (const child of node.children ?? []) {
      const err = dfs(child, depth + 1);
      if (err) return err;
    }

    visiting.delete(node);
    return null;
  }

  const err = dfs(root, 1);
  if (err) {
    return { valid: false, error: err, nodeCount, maxDepth };
  }

  const encoded = new TextEncoder().encode(JSON.stringify(root)).byteLength;
  if (encoded > MINDMAP_MAX_BYTES) {
    return { valid: false, error: "Mindmap document exceeds 2 MiB limit", nodeCount, maxDepth };
  }

  return { valid: true, nodeCount, maxDepth };
}

export const mindmapsApi = {
  list: (params: { status?: "active" | "archived" | "deleted"; q?: string; cursor?: string; limit?: number } = {}, signal?: AbortSignal) => {
    const sp = new URLSearchParams();
    if (params.status) sp.set("status", params.status);
    if (params.q) sp.set("q", params.q);
    if (params.cursor) sp.set("cursor", params.cursor);
    if (params.limit) sp.set("limit", String(params.limit));
    const qs = sp.toString();
    return apiRequest<{ items: MindmapDocument[] }>(`/api/v1/mindmaps${qs ? `?${qs}` : ""}`, {
      method: "GET",
      signal,
    });
  },

  get: (mindmapId: string, signal?: AbortSignal) =>
    apiRequest<MindmapDocument>(`/api/v1/mindmaps/${encodeURIComponent(mindmapId)}`, {
      method: "GET",
      signal,
    }),

  create: (payload: { title: string; layout: MindmapLayoutMode; schemaVersion: 1; tree: MindmapNode }) =>
    apiRequest<MindmapDocument>("/api/v1/mindmaps", {
      method: "POST",
      body: payload,
      idempotencyKey: crypto.randomUUID(),
    }),

  update: (
    mindmapId: string,
    payload: {
      expectedRevision: number;
      title?: string;
      layout?: MindmapLayoutMode;
      tree?: MindmapNode;
      status?: "active" | "archived";
    },
  ) =>
    apiRequest<MindmapDocument>(`/api/v1/mindmaps/${encodeURIComponent(mindmapId)}`, {
      method: "PATCH",
      body: payload,
      ifMatch: payload.expectedRevision,
      idempotencyKey: crypto.randomUUID(),
    }),

  remove: (mindmapId: string, expectedRevision: number, permanent = false) =>
    apiRequest<void>(`/api/v1/mindmaps/${encodeURIComponent(mindmapId)}${permanent ? "?permanent=true" : ""}`, {
      method: "DELETE",
      ifMatch: expectedRevision,
    }),

  restore: (mindmapId: string) =>
    apiRequest<MindmapDocument>(`/api/v1/mindmaps/${encodeURIComponent(mindmapId)}/restore`, {
      method: "POST",
      body: {},
    }),

  getLinks: (mindmapId: string, signal?: AbortSignal) =>
    apiRequest<{ items: MindmapLinkedNoteItem[] }>(`/api/v1/mindmaps/${encodeURIComponent(mindmapId)}/links`, {
      method: "GET",
      signal,
    }),

  exportDoc: (mindmapId: string, format: "json" | "markdown" | "svg" | "png") =>
    apiRequest<{ format: string; content: string; filename?: string }>(
      `/api/v1/mindmaps/${encodeURIComponent(mindmapId)}/export`,
      { method: "POST", body: { format } },
    ),
};
