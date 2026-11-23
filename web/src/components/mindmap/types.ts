import {
  MINDMAP_MAX_BYTES,
  MINDMAP_MAX_DEPTH,
  MINDMAP_MAX_NODES,
  MINDMAP_MAX_NOTE_LEN,
  MINDMAP_MAX_TEXT_LEN,
  type MindmapDocument,
  type MindmapLayoutMode,
  type MindmapLinkedNoteItem,
  type MindmapNode,
  type MindmapNodeStyle,
} from "@/api/mindmaps";

export {
  MINDMAP_MAX_BYTES,
  MINDMAP_MAX_DEPTH,
  MINDMAP_MAX_NODES,
  MINDMAP_MAX_NOTE_LEN,
  MINDMAP_MAX_TEXT_LEN,
};

export type {
  MindmapDocument,
  MindmapLayoutMode,
  MindmapLinkedNoteItem,
  MindmapNode,
  MindmapNodeStyle,
};

export const MINDMAP_MAX_HISTORY = 100;

export const VALID_MINDMAP_LAYOUTS: readonly MindmapLayoutMode[] = [
  "mindmap_balanced",
  "logic_right",
  "logic_left",
  "org_down",
] as const;

export interface MindmapHistoryState {
  past: MindmapNode[];
  present: MindmapNode;
  future: MindmapNode[];
}

export interface LayoutNode {
  node: MindmapNode;
  parentId: string | null;
  depth: number;
  side: "root" | "right" | "left" | "down";
  x: number;
  y: number;
  width: number;
  height: number;
  hiddenDescendantCount: number;
}

export interface LayoutEdge {
  id: string;
  fromId: string;
  toId: string;
  pathD: string;
}

export interface ComputedMindmapLayout {
  nodes: LayoutNode[];
  edges: LayoutEdge[];
  bounds: {
    minX: number;
    minY: number;
    maxX: number;
    maxY: number;
    width: number;
    height: number;
  };
}

/**
 * Decoupled engine adapter interface (IMindmapEngine) so rendering implementations
 * remain swappable without changing the authoritative MindmapDocumentV1 tree schema.
 */
export interface IMindmapEngineProps {
  tree: MindmapNode;
  layout: MindmapLayoutMode;
  selectedNodeId: string;
  editingNodeId: string | null;
  canUndo: boolean;
  canRedo: boolean;
  onSelectNode: (nodeId: string) => void;
  onStartEdit: (nodeId: string) => void;
  onCommitEdit: (nodeId: string, nextText: string) => void;
  onCancelEdit: () => void;
  onAddChild: (parentId: string) => void;
  onAddSibling: (targetId: string) => void;
  onDeleteSubtree: (nodeId: string) => void;
  onToggleCollapse: (nodeId: string) => void;
  onReparent: (nodeId: string, newParentId: string) => void;
  onUndo: () => void;
  onRedo: () => void;
  onOpenLinks: (nodeId: string) => void;
  onChangeLayout: (layout: MindmapLayoutMode) => void;
}

let monotonicCounter = 0;

/**
 * Generates a collision-free UUIDv7-shaped node identifier (sortable timestamp prefix + random tail).
 */
export function generateNodeId(): string {
  const now = Date.now();
  monotonicCounter = (monotonicCounter + 1) & 0xfff;
  const tsHex = now.toString(16).padStart(12, "0");
  const randBytes = new Uint8Array(10);
  if (typeof crypto !== "undefined" && crypto.getRandomValues) {
    crypto.getRandomValues(randBytes);
  } else {
    for (let i = 0; i < randBytes.length; i++) {
      randBytes[i] = Math.floor(Math.random() * 256);
    }
  }
  const verSeq = ((0x7000 | monotonicCounter) >>> 0).toString(16).padStart(4, "0");
  const varByte = ((randBytes[0]! & 0x3f) | 0x80).toString(16).padStart(2, "0");
  const tail1 = randBytes[1]!.toString(16).padStart(2, "0");
  const tail2 = Array.from(randBytes.slice(2, 8))
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
  return `${tsHex.slice(0, 8)}-${tsHex.slice(8, 12)}-${verSeq}-${varByte}${tail1}-${tail2}`;
}

export function createDefaultMindmapTree(rootText = "中心主题", childText = "分支主题"): MindmapNode {
  return {
    nodeId: generateNodeId(),
    text: rootText,
    note: "",
    collapsed: false,
    linkedNoteIds: [],
    children: [
      {
        nodeId: generateNodeId(),
        text: `${childText} 1`,
        note: "",
        collapsed: false,
        linkedNoteIds: [],
        children: [],
      },
      {
        nodeId: generateNodeId(),
        text: `${childText} 2`,
        note: "",
        collapsed: false,
        linkedNoteIds: [],
        children: [],
      },
    ],
  };
}
