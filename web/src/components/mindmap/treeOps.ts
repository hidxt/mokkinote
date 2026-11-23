import {
  generateNodeId,
  MINDMAP_MAX_DEPTH,
  MINDMAP_MAX_HISTORY,
  MINDMAP_MAX_NODES,
  MINDMAP_MAX_NOTE_LEN,
  MINDMAP_MAX_TEXT_LEN,
  type MindmapHistoryState,
  type MindmapNode,
  type MindmapNodeStyle,
} from "./types";

export interface TreeMutationResult {
  ok: boolean;
  tree: MindmapNode;
  createdNodeId?: string;
  error?: "NOT_FOUND" | "CYCLE" | "DEPTH_LIMIT" | "NODE_LIMIT" | "ROOT_PROTECTED" | "TEXT_LIMIT";
}

export function findNode(root: MindmapNode, nodeId: string): MindmapNode | null {
  if (root.nodeId === nodeId) return root;
  for (const child of root.children) {
    const found = findNode(child, nodeId);
    if (found) return found;
  }
  return null;
}

export function findParentAndIndex(
  root: MindmapNode,
  targetId: string,
): { parent: MindmapNode; index: number } | null {
  for (let i = 0; i < root.children.length; i++) {
    const child = root.children[i]!;
    if (child.nodeId === targetId) {
      return { parent: root, index: i };
    }
    const deeper = findParentAndIndex(child, targetId);
    if (deeper) return deeper;
  }
  return null;
}

export function getNodeDepth(root: MindmapNode, targetId: string, currentDepth = 1): number {
  if (root.nodeId === targetId) return currentDepth;
  for (const child of root.children) {
    const found = getNodeDepth(child, targetId, currentDepth + 1);
    if (found > 0) return found;
  }
  return 0;
}

export function getSubtreeHeight(node: MindmapNode): number {
  if (node.children.length === 0) return 1;
  let maxChild = 0;
  for (const child of node.children) {
    maxChild = Math.max(maxChild, getSubtreeHeight(child));
  }
  return 1 + maxChild;
}

export function countNodes(root: MindmapNode): number {
  let total = 1;
  for (const child of root.children) {
    total += countNodes(child);
  }
  return total;
}

export function countDescendants(node: MindmapNode): number {
  return countNodes(node) - 1;
}

export function getTreeDepth(root: MindmapNode): number {
  return getSubtreeHeight(root);
}

/**
 * Returns true if `targetId` is inside the subtree rooted at `ancestorId` (including `ancestorId` itself).
 */
export function isDescendantOrSelf(root: MindmapNode, ancestorId: string, targetId: string): boolean {
  if (ancestorId === targetId) return true;
  const ancestor = findNode(root, ancestorId);
  if (!ancestor) return false;
  return findNode(ancestor, targetId) !== null;
}

function mapTree(node: MindmapNode, fn: (n: MindmapNode) => MindmapNode): MindmapNode {
  const mappedChildren = node.children.map((c) => mapTree(c, fn));
  const changed = mappedChildren.some((c, i) => c !== node.children[i]);
  const current = changed ? { ...node, children: mappedChildren } : node;
  return fn(current);
}

export function addChildNode(root: MindmapNode, parentId: string, text = "新分支"): TreeMutationResult {
  const parentDepth = getNodeDepth(root, parentId);
  if (parentDepth === 0) {
    return { ok: false, tree: root, error: "NOT_FOUND" };
  }
  if (parentDepth + 1 > MINDMAP_MAX_DEPTH) {
    return { ok: false, tree: root, error: "DEPTH_LIMIT" };
  }
  if (countNodes(root) + 1 > MINDMAP_MAX_NODES) {
    return { ok: false, tree: root, error: "NODE_LIMIT" };
  }
  if (text.length > MINDMAP_MAX_TEXT_LEN) {
    return { ok: false, tree: root, error: "TEXT_LIMIT" };
  }

  const createdNodeId = generateNodeId();
  const newNode: MindmapNode = {
    nodeId: createdNodeId,
    text,
    note: "",
    collapsed: false,
    linkedNoteIds: [],
    children: [],
  };

  const nextTree = mapTree(root, (n) =>
    n.nodeId === parentId
      ? {
          ...n,
          collapsed: false,
          children: [...n.children, newNode],
        }
      : n,
  );

  return { ok: true, tree: nextTree, createdNodeId };
}

export function addSiblingNode(root: MindmapNode, targetId: string, text = "新同级主题"): TreeMutationResult {
  if (root.nodeId === targetId) {
    return { ok: false, tree: root, error: "ROOT_PROTECTED" };
  }
  const loc = findParentAndIndex(root, targetId);
  if (!loc) {
    return { ok: false, tree: root, error: "NOT_FOUND" };
  }
  if (countNodes(root) + 1 > MINDMAP_MAX_NODES) {
    return { ok: false, tree: root, error: "NODE_LIMIT" };
  }
  if (text.length > MINDMAP_MAX_TEXT_LEN) {
    return { ok: false, tree: root, error: "TEXT_LIMIT" };
  }

  const createdNodeId = generateNodeId();
  const newNode: MindmapNode = {
    nodeId: createdNodeId,
    text,
    note: "",
    collapsed: false,
    linkedNoteIds: [],
    children: [],
  };

  const nextTree = mapTree(root, (n) => {
    if (n.nodeId !== loc.parent.nodeId) return n;
    const nextChildren = [...n.children];
    nextChildren.splice(loc.index + 1, 0, newNode);
    return { ...n, children: nextChildren };
  });

  return { ok: true, tree: nextTree, createdNodeId };
}

export function updateNodeText(root: MindmapNode, nodeId: string, nextText: string): TreeMutationResult {
  if (!findNode(root, nodeId)) {
    return { ok: false, tree: root, error: "NOT_FOUND" };
  }
  const trimmed = nextText.slice(0, MINDMAP_MAX_TEXT_LEN);
  if (nextText.length > MINDMAP_MAX_TEXT_LEN) {
    return { ok: false, tree: root, error: "TEXT_LIMIT" };
  }
  const nextTree = mapTree(root, (n) => (n.nodeId === nodeId ? { ...n, text: trimmed } : n));
  return { ok: true, tree: nextTree };
}

export function updateNodeNote(root: MindmapNode, nodeId: string, nextNote: string): TreeMutationResult {
  if (!findNode(root, nodeId)) {
    return { ok: false, tree: root, error: "NOT_FOUND" };
  }
  const safeNote = nextNote.slice(0, MINDMAP_MAX_NOTE_LEN);
  const nextTree = mapTree(root, (n) => (n.nodeId === nodeId ? { ...n, note: safeNote } : n));
  return { ok: true, tree: nextTree };
}

export function updateNodeStyle(root: MindmapNode, nodeId: string, style: MindmapNodeStyle): TreeMutationResult {
  if (!findNode(root, nodeId)) {
    return { ok: false, tree: root, error: "NOT_FOUND" };
  }
  const nextTree = mapTree(root, (n) =>
    n.nodeId === nodeId ? { ...n, style: { ...(n.style ?? {}), ...style } } : n,
  );
  return { ok: true, tree: nextTree };
}

export function toggleNodeCollapse(root: MindmapNode, nodeId: string): TreeMutationResult {
  const target = findNode(root, nodeId);
  if (!target) {
    return { ok: false, tree: root, error: "NOT_FOUND" };
  }
  if (target.children.length === 0) {
    return { ok: true, tree: root };
  }
  const nextTree = mapTree(root, (n) => (n.nodeId === nodeId ? { ...n, collapsed: !n.collapsed } : n));
  return { ok: true, tree: nextTree };
}

export function deleteSubtree(root: MindmapNode, nodeId: string): TreeMutationResult {
  if (root.nodeId === nodeId) {
    return { ok: false, tree: root, error: "ROOT_PROTECTED" };
  }
  if (!findNode(root, nodeId)) {
    return { ok: false, tree: root, error: "NOT_FOUND" };
  }
  const nextTree = mapTree(root, (n) => {
    const filtered = n.children.filter((c) => c.nodeId !== nodeId);
    return filtered.length === n.children.length ? n : { ...n, children: filtered };
  });
  return { ok: true, tree: nextTree };
}

/**
 * Moves a node (and its entire subtree) under `newParentId`.
 * Strictly enforces acyclicity (rejects moving root, self, or into any descendant)
 * and enforces MINDMAP_MAX_DEPTH <= 32.
 */
export function reparentNode(
  root: MindmapNode,
  nodeId: string,
  newParentId: string,
  insertIndex?: number,
): TreeMutationResult {
  if (root.nodeId === nodeId) {
    return { ok: false, tree: root, error: "ROOT_PROTECTED" };
  }
  const movingNode = findNode(root, nodeId);
  if (!movingNode) {
    return { ok: false, tree: root, error: "NOT_FOUND" };
  }
  const targetParentDepth = getNodeDepth(root, newParentId);
  if (targetParentDepth === 0) {
    return { ok: false, tree: root, error: "NOT_FOUND" };
  }
  if (isDescendantOrSelf(root, nodeId, newParentId)) {
    return { ok: false, tree: root, error: "CYCLE" };
  }

  const movingHeight = getSubtreeHeight(movingNode);
  if (targetParentDepth + movingHeight > MINDMAP_MAX_DEPTH) {
    return { ok: false, tree: root, error: "DEPTH_LIMIT" };
  }

  // Step 1: detach movingNode from its old parent
  const detached = mapTree(root, (n) => {
    const filtered = n.children.filter((c) => c.nodeId !== nodeId);
    return filtered.length === n.children.length ? n : { ...n, children: filtered };
  });

  // Step 2: attach movingNode under newParentId
  const reattached = mapTree(detached, (n) => {
    if (n.nodeId !== newParentId) return n;
    const nextChildren = [...n.children];
    if (insertIndex !== undefined && insertIndex >= 0 && insertIndex <= nextChildren.length) {
      nextChildren.splice(insertIndex, 0, movingNode);
    } else {
      nextChildren.push(movingNode);
    }
    return { ...n, collapsed: false, children: nextChildren };
  });

  return { ok: true, tree: reattached };
}

export function moveNodeOrder(root: MindmapNode, nodeId: string, direction: "up" | "down"): TreeMutationResult {
  if (root.nodeId === nodeId) {
    return { ok: false, tree: root, error: "ROOT_PROTECTED" };
  }
  const loc = findParentAndIndex(root, nodeId);
  if (!loc) {
    return { ok: false, tree: root, error: "NOT_FOUND" };
  }
  const targetIndex = direction === "up" ? loc.index - 1 : loc.index + 1;
  if (targetIndex < 0 || targetIndex >= loc.parent.children.length) {
    return { ok: true, tree: root };
  }

  const nextTree = mapTree(root, (n) => {
    if (n.nodeId !== loc.parent.nodeId) return n;
    const nextChildren = [...n.children];
    const [moved] = nextChildren.splice(loc.index, 1);
    nextChildren.splice(targetIndex, 0, moved!);
    return { ...n, children: nextChildren };
  });

  return { ok: true, tree: nextTree };
}

/**
 * Promotes a node one level up (becomes a sibling right after its current parent).
 */
export function promoteNode(root: MindmapNode, nodeId: string): TreeMutationResult {
  if (root.nodeId === nodeId) {
    return { ok: false, tree: root, error: "ROOT_PROTECTED" };
  }
  const loc = findParentAndIndex(root, nodeId);
  if (!loc) return { ok: false, tree: root, error: "NOT_FOUND" };
  if (loc.parent.nodeId === root.nodeId) {
    return { ok: false, tree: root, error: "ROOT_PROTECTED" };
  }
  const grandLoc = findParentAndIndex(root, loc.parent.nodeId);
  if (!grandLoc) return { ok: false, tree: root, error: "NOT_FOUND" };

  return reparentNode(root, nodeId, grandLoc.parent.nodeId, grandLoc.index + 1);
}

/**
 * Demotes a node to become the last child of its immediately preceding sibling.
 */
export function demoteNode(root: MindmapNode, nodeId: string): TreeMutationResult {
  if (root.nodeId === nodeId) {
    return { ok: false, tree: root, error: "ROOT_PROTECTED" };
  }
  const loc = findParentAndIndex(root, nodeId);
  if (!loc) return { ok: false, tree: root, error: "NOT_FOUND" };
  if (loc.index === 0) {
    return { ok: true, tree: root };
  }
  const prevSibling = loc.parent.children[loc.index - 1]!;
  return reparentNode(root, nodeId, prevSibling.nodeId);
}

export function linkNoteToNode(root: MindmapNode, nodeId: string, noteId: string): TreeMutationResult {
  if (!findNode(root, nodeId)) {
    return { ok: false, tree: root, error: "NOT_FOUND" };
  }
  const nextTree = mapTree(root, (n) => {
    if (n.nodeId !== nodeId) return n;
    if (n.linkedNoteIds.includes(noteId)) return n;
    return { ...n, linkedNoteIds: [...n.linkedNoteIds, noteId] };
  });
  return { ok: true, tree: nextTree };
}

export function unlinkNoteFromNode(root: MindmapNode, nodeId: string, noteId: string): TreeMutationResult {
  if (!findNode(root, nodeId)) {
    return { ok: false, tree: root, error: "NOT_FOUND" };
  }
  const nextTree = mapTree(root, (n) => {
    if (n.nodeId !== nodeId) return n;
    const filtered = n.linkedNoteIds.filter((id) => id !== noteId);
    return filtered.length === n.linkedNoteIds.length ? n : { ...n, linkedNoteIds: filtered };
  });
  return { ok: true, tree: nextTree };
}

// ============================================================================
// 100-Step Undo / Redo Command Stack
// ============================================================================

export function createHistory(initialTree: MindmapNode): MindmapHistoryState {
  return {
    past: [],
    present: initialTree,
    future: [],
  };
}

export function pushHistory(history: MindmapHistoryState, nextTree: MindmapNode): MindmapHistoryState {
  if (nextTree === history.present) return history;
  const nextPast = [...history.past, history.present];
  if (nextPast.length > MINDMAP_MAX_HISTORY) {
    nextPast.splice(0, nextPast.length - MINDMAP_MAX_HISTORY);
  }
  return {
    past: nextPast,
    present: nextTree,
    future: [],
  };
}

export function undoHistory(history: MindmapHistoryState): MindmapHistoryState {
  if (history.past.length === 0) return history;
  const previous = history.past[history.past.length - 1]!;
  const nextPast = history.past.slice(0, -1);
  const nextFuture = [history.present, ...history.future].slice(0, MINDMAP_MAX_HISTORY);
  return {
    past: nextPast,
    present: previous,
    future: nextFuture,
  };
}

export function redoHistory(history: MindmapHistoryState): MindmapHistoryState {
  if (history.future.length === 0) return history;
  const next = history.future[0]!;
  const nextFuture = history.future.slice(1);
  const nextPast = [...history.past, history.present].slice(-MINDMAP_MAX_HISTORY);
  return {
    past: nextPast,
    present: next,
    future: nextFuture,
  };
}
