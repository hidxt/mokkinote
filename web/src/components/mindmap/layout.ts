import { flextree } from "d3-flextree";
import { countDescendants } from "./treeOps";
import type { ComputedMindmapLayout, LayoutEdge, LayoutNode, MindmapLayoutMode, MindmapNode } from "./types";

interface FlexInput {
  node: MindmapNode;
  depth: number;
  width: number;
  height: number;
  children?: FlexInput[];
}

const NODE_H_GAP = 56;
const NODE_V_GAP = 22;

function measureNodeBox(node: MindmapNode, isRoot: boolean): { width: number; height: number } {
  const textLen = Math.max(4, node.text.trim().length);
  const badgeExtra = (node.linkedNoteIds.length > 0 ? 36 : 0) + (node.collapsed && node.children.length > 0 ? 32 : 0);
  const charPx = isRoot ? 11 : 9.2;
  const minW = isRoot ? 152 : 108;
  const maxW = isRoot ? 268 : 244;
  const width = Math.min(maxW, Math.max(minW, Math.round(textLen * charPx + 42 + badgeExtra)));
  const approxLines = Math.max(1, Math.ceil((textLen * charPx) / Math.max(1, maxW - 36)));
  const height = isRoot ? Math.max(46, 26 + approxLines * 20) : Math.max(38, 18 + approxLines * 19);
  return { width, height };
}

function buildFlexInput(node: MindmapNode, depth: number, childSubset?: MindmapNode[]): FlexInput {
  const { width, height } = measureNodeBox(node, depth === 0);
  const rawChildren = childSubset ?? (node.collapsed ? [] : node.children);
  return {
    node,
    depth,
    width,
    height,
    children: rawChildren.map((child) => buildFlexInput(child, depth + 1)),
  };
}

function makeHorizontalEdgePath(
  fromX: number,
  fromY: number,
  toX: number,
  toY: number,
): string {
  const midX = fromX + (toX - fromX) * 0.52;
  return `M ${fromX.toFixed(1)} ${fromY.toFixed(1)} C ${midX.toFixed(1)} ${fromY.toFixed(1)}, ${midX.toFixed(1)} ${toY.toFixed(1)}, ${toX.toFixed(1)} ${toY.toFixed(1)}`;
}

function makeVerticalEdgePath(
  fromX: number,
  fromY: number,
  toX: number,
  toY: number,
): string {
  const midY = fromY + (toY - fromY) * 0.52;
  return `M ${fromX.toFixed(1)} ${fromY.toFixed(1)} C ${fromX.toFixed(1)} ${midY.toFixed(1)}, ${toX.toFixed(1)} ${midY.toFixed(1)}, ${toX.toFixed(1)} ${toY.toFixed(1)}`;
}

function layoutHorizontalBranch(
  root: MindmapNode,
  childrenSubset: MindmapNode[],
  direction: "right" | "left",
): { nodes: LayoutNode[]; edges: LayoutEdge[] } {
  const input = buildFlexInput(root, 0, childrenSubset);
  const engine = flextree<FlexInput>({
    nodeSize: (h) => [h.data.height + NODE_V_GAP, h.data.width + NODE_H_GAP],
    spacing: (a, b) => (a.parent === b.parent ? 12 : 24),
  });

  const hierarchy = engine.hierarchy(input);
  engine(hierarchy);

  const rootX0 = hierarchy.x;
  const rootY0 = hierarchy.y;
  const nodes: LayoutNode[] = [];
  const edges: LayoutEdge[] = [];
  const placedMap = new Map<string, LayoutNode>();

  hierarchy.each((item) => {
    const isRoot = item.depth === 0;
    const relDepthAxis = item.y - rootY0;
    const relCrossAxis = item.x - rootX0;
    const centerX = isRoot ? 0 : direction === "right" ? relDepthAxis : -relDepthAxis;
    const centerY = relCrossAxis;

    const placed: LayoutNode = {
      node: item.data.node,
      parentId: item.parent ? item.parent.data.node.nodeId : null,
      depth: item.data.depth,
      side: isRoot ? "root" : direction,
      x: centerX,
      y: centerY,
      width: item.data.width,
      height: item.data.height,
      hiddenDescendantCount: item.data.node.collapsed ? countDescendants(item.data.node) : 0,
    };
    placedMap.set(placed.node.nodeId, placed);
    if (!isRoot) {
      nodes.push(placed);
    }
  });

  for (const placed of nodes) {
    if (!placed.parentId) continue;
    const parent = placedMap.get(placed.parentId);
    if (!parent) continue;
    const fromX = direction === "right" ? parent.x + parent.width / 2 : parent.x - parent.width / 2;
    const toX = direction === "right" ? placed.x - placed.width / 2 : placed.x + placed.width / 2;
    edges.push({
      id: `${parent.node.nodeId}->${placed.node.nodeId}`,
      fromId: parent.node.nodeId,
      toId: placed.node.nodeId,
      pathD: makeHorizontalEdgePath(fromX, parent.y, toX, placed.y),
    });
  }

  return { nodes, edges };
}

function layoutOrgDown(root: MindmapNode): { nodes: LayoutNode[]; edges: LayoutEdge[] } {
  const input = buildFlexInput(root, 0);
  const engine = flextree<FlexInput>({
    nodeSize: (h) => [h.data.width + 32, h.data.height + 54],
    spacing: (a, b) => (a.parent === b.parent ? 14 : 28),
  });

  const hierarchy = engine.hierarchy(input);
  engine(hierarchy);

  const rootX0 = hierarchy.x;
  const rootY0 = hierarchy.y;
  const nodes: LayoutNode[] = [];
  const edges: LayoutEdge[] = [];
  const placedMap = new Map<string, LayoutNode>();

  hierarchy.each((item) => {
    const isRoot = item.depth === 0;
    const placed: LayoutNode = {
      node: item.data.node,
      parentId: item.parent ? item.parent.data.node.nodeId : null,
      depth: item.data.depth,
      side: isRoot ? "root" : "down",
      x: item.x - rootX0,
      y: item.y - rootY0,
      width: item.data.width,
      height: item.data.height,
      hiddenDescendantCount: item.data.node.collapsed ? countDescendants(item.data.node) : 0,
    };
    placedMap.set(placed.node.nodeId, placed);
    nodes.push(placed);
  });

  for (const placed of nodes) {
    if (!placed.parentId) continue;
    const parent = placedMap.get(placed.parentId);
    if (!parent) continue;
    edges.push({
      id: `${parent.node.nodeId}->${placed.node.nodeId}`,
      fromId: parent.node.nodeId,
      toId: placed.node.nodeId,
      pathD: makeVerticalEdgePath(parent.x, parent.y + parent.height / 2, placed.x, placed.y - placed.height / 2),
    });
  }

  return { nodes, edges };
}

/**
 * Computes crisp hierarchical XMind-style layout coordinates via d3-flextree
 * across all 4 frozen MindmapLayoutMode variants.
 */
export function computeMindmapLayout(root: MindmapNode, layout: MindmapLayoutMode): ComputedMindmapLayout {
  const rootBox = measureNodeBox(root, true);
  const rootPlaced: LayoutNode = {
    node: root,
    parentId: null,
    depth: 0,
    side: "root",
    x: 0,
    y: 0,
    width: rootBox.width,
    height: rootBox.height,
    hiddenDescendantCount: root.collapsed ? countDescendants(root) : 0,
  };

  let nodes: LayoutNode[] = [];
  let edges: LayoutEdge[] = [];

  if (layout === "org_down") {
    const org = layoutOrgDown(root);
    nodes = org.nodes;
    edges = org.edges;
  } else if (layout === "logic_right") {
    const visibleChildren = root.collapsed ? [] : root.children;
    const right = layoutHorizontalBranch(root, visibleChildren, "right");
    nodes = [rootPlaced, ...right.nodes];
    edges = right.edges;
  } else if (layout === "logic_left") {
    const visibleChildren = root.collapsed ? [] : root.children;
    const left = layoutHorizontalBranch(root, visibleChildren, "left");
    nodes = [rootPlaced, ...left.nodes];
    edges = left.edges;
  } else {
    // mindmap_balanced: evenly distribute top-level branches right & left
    const visibleChildren = root.collapsed ? [] : root.children;
    const rightChildren: MindmapNode[] = [];
    const leftChildren: MindmapNode[] = [];
    visibleChildren.forEach((child, idx) => {
      if (idx % 2 === 0) {
        rightChildren.push(child);
      } else {
        leftChildren.push(child);
      }
    });
    const right = layoutHorizontalBranch(root, rightChildren, "right");
    const left = layoutHorizontalBranch(root, leftChildren, "left");
    nodes = [rootPlaced, ...right.nodes, ...left.nodes];
    edges = [...right.edges, ...left.edges];
  }

  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;

  for (const n of nodes) {
    minX = Math.min(minX, n.x - n.width / 2);
    maxX = Math.max(maxX, n.x + n.width / 2);
    minY = Math.min(minY, n.y - n.height / 2);
    maxY = Math.max(maxY, n.y + n.height / 2);
  }

  if (!Number.isFinite(minX)) {
    minX = -100;
    maxX = 100;
    minY = -50;
    maxY = 50;
  }

  const padding = 48;
  minX -= padding;
  minY -= padding;
  maxX += padding;
  maxY += padding;

  return {
    nodes,
    edges,
    bounds: {
      minX,
      minY,
      maxX,
      maxY,
      width: Math.max(1, maxX - minX),
      height: Math.max(1, maxY - minY),
    },
  };
}
