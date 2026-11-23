import { describe, expect, it } from "vitest";
import {
  exportMindmapToJson,
  exportMindmapToMarkdown,
  exportMindmapToSvg,
} from "@/components/mindmap/exporters";
import { computeMindmapLayout } from "@/components/mindmap/layout";
import {
  addChildNode,
  addSiblingNode,
  countNodes,
  createHistory,
  deleteSubtree,
  demoteNode,
  findNode,
  getTreeDepth,
  linkNoteToNode,
  moveNodeOrder,
  promoteNode,
  pushHistory,
  redoHistory,
  reparentNode,
  toggleNodeCollapse,
  undoHistory,
  unlinkNoteFromNode,
  updateNodeText,
} from "@/components/mindmap/treeOps";
import {
  MINDMAP_MAX_DEPTH,
  MINDMAP_MAX_HISTORY,
  MINDMAP_MAX_NODES,
  type MindmapNode,
} from "@/components/mindmap/types";

function makeSampleTree(): MindmapNode {
  return {
    nodeId: "root",
    text: "MokkiNote",
    note: "Top note",
    collapsed: false,
    linkedNoteIds: ["note-1"],
    children: [
      {
        nodeId: "c1",
        text: "Branch A",
        collapsed: false,
        linkedNoteIds: [],
        children: [
          {
            nodeId: "c1-1",
            text: "Leaf A1",
            collapsed: false,
            linkedNoteIds: [],
            children: [],
          },
        ],
      },
      {
        nodeId: "c2",
        text: "Branch B",
        collapsed: false,
        linkedNoteIds: [],
        children: [],
      },
    ],
  };
}

describe("mindmap treeOps, cycle guard, limits, 100-step history & exporters", () => {
  it("supports immutable addChild, addSibling, updateText, collapse, link/unlink, and deleteSubtree", () => {
    const t0 = makeSampleTree();

    const r1 = addChildNode(t0, "c2", "Leaf B1");
    expect(r1.ok).toBe(true);
    expect(r1.createdNodeId).toBeTruthy();
    expect(countNodes(r1.tree)).toBe(5);
    // Original tree unchanged (immutable)
    expect(countNodes(t0)).toBe(4);

    const r2 = addSiblingNode(r1.tree, "c1", "Branch A-Next");
    expect(r2.ok).toBe(true);
    expect(r2.tree.children[1]?.text).toBe("Branch A-Next");

    const r3 = updateNodeText(r2.tree, "c1", "Branch A Updated");
    expect(r3.ok).toBe(true);
    expect(findNode(r3.tree, "c1")?.text).toBe("Branch A Updated");

    const r4 = toggleNodeCollapse(r3.tree, "c1");
    expect(findNode(r4.tree, "c1")?.collapsed).toBe(true);

    const r5 = linkNoteToNode(r4.tree, "c2", "note-99");
    expect(findNode(r5.tree, "c2")?.linkedNoteIds).toEqual(["note-99"]);
    const r6 = unlinkNoteFromNode(r5.tree, "c2", "note-99");
    expect(findNode(r6.tree, "c2")?.linkedNoteIds).toEqual([]);

    const delRoot = deleteSubtree(r6.tree, "root");
    expect(delRoot.ok).toBe(false);
    expect(delRoot.error).toBe("ROOT_PROTECTED");

    const delSub = deleteSubtree(r6.tree, "c1");
    expect(delSub.ok).toBe(true);
    expect(findNode(delSub.tree, "c1")).toBeNull();
    expect(findNode(delSub.tree, "c1-1")).toBeNull();
  });

  it("reparents safely and strictly rejects moving a node into itself or its descendant (cycle guard)", () => {
    const t0 = makeSampleTree();

    // Valid move: c1-1 -> under c2
    const valid = reparentNode(t0, "c1-1", "c2");
    expect(valid.ok).toBe(true);
    expect(findNode(valid.tree, "c1")?.children).toHaveLength(0);
    expect(findNode(valid.tree, "c2")?.children.map((c) => c.nodeId)).toEqual(["c1-1"]);

    // Cycle: move c1 into itself
    const selfCycle = reparentNode(t0, "c1", "c1");
    expect(selfCycle.ok).toBe(false);
    expect(selfCycle.error).toBe("CYCLE");

    // Cycle: move c1 into its child c1-1
    const descCycle = reparentNode(t0, "c1", "c1-1");
    expect(descCycle.ok).toBe(false);
    expect(descCycle.error).toBe("CYCLE");
  });

  it("enforces depth <= 32 and total nodes <= 2000", () => {
    // Build a chain of exactly depth 32
    let tree: MindmapNode = { nodeId: "d1", text: "1", collapsed: false, linkedNoteIds: [], children: [] };
    let lastId = "d1";
    for (let depth = 2; depth <= MINDMAP_MAX_DEPTH; depth++) {
      const res = addChildNode(tree, lastId, `Level ${depth}`);
      expect(res.ok).toBe(true);
      tree = res.tree;
      lastId = res.createdNodeId!;
    }
    expect(getTreeDepth(tree)).toBe(MINDMAP_MAX_DEPTH);

    // Adding depth 33 must fail with DEPTH_LIMIT
    const overDepth = addChildNode(tree, lastId, "Too Deep");
    expect(overDepth.ok).toBe(false);
    expect(overDepth.error).toBe("DEPTH_LIMIT");

    // Build a tree with exactly 2000 nodes
    const flatChildren: MindmapNode[] = [];
    for (let i = 0; i < MINDMAP_MAX_NODES - 1; i++) {
      flatChildren.push({
        nodeId: `n-${i}`,
        text: `Node ${i}`,
        collapsed: false,
        linkedNoteIds: [],
        children: [],
      });
    }
    const maxTree: MindmapNode = {
      nodeId: "root",
      text: "Root",
      collapsed: false,
      linkedNoteIds: [],
      children: flatChildren,
    };
    expect(countNodes(maxTree)).toBe(MINDMAP_MAX_NODES);
    const overNodes = addChildNode(maxTree, "root", "Node 2001");
    expect(overNodes.ok).toBe(false);
    expect(overNodes.error).toBe("NODE_LIMIT");
  });

  it("supports mobile outline moveUp/moveDown/promote/demote", () => {
    const t0 = makeSampleTree();
    const moved = moveNodeOrder(t0, "c2", "up");
    expect(moved.tree.children.map((c) => c.nodeId)).toEqual(["c2", "c1"]);

    const demoted = demoteNode(t0, "c2");
    expect(findNode(demoted.tree, "c1")?.children.map((c) => c.nodeId)).toEqual(["c1-1", "c2"]);

    const promoted = promoteNode(demoted.tree, "c2");
    expect(promoted.tree.children.map((c) => c.nodeId)).toEqual(["c1", "c2"]);
  });

  it("caps Undo/Redo history stack at 100 steps", () => {
    let history = createHistory(makeSampleTree());
    for (let i = 1; i <= 115; i++) {
      const next = updateNodeText(history.present, "root", `Step ${i}`).tree;
      history = pushHistory(history, next);
    }
    expect(history.past).toHaveLength(MINDMAP_MAX_HISTORY);
    expect(history.present.text).toBe("Step 115");

    history = undoHistory(history);
    expect(history.present.text).toBe("Step 114");
    expect(history.future).toHaveLength(1);

    history = redoHistory(history);
    expect(history.present.text).toBe("Step 115");
    expect(history.future).toHaveLength(0);
  });

  it("computes all 4 flextree layouts and exports Markdown, JSON, and XSS-safe SVG", () => {
    const tree = makeSampleTree();
    tree.children[0]!.text = 'Branch <script>alert("xss")</script>';

    for (const mode of ["mindmap_balanced", "logic_right", "logic_left", "org_down"] as const) {
      const laid = computeMindmapLayout(tree, mode);
      expect(laid.nodes).toHaveLength(4);
      expect(laid.edges).toHaveLength(3);
    }

    const md = exportMindmapToMarkdown(tree, "Product Plan");
    expect(md).toContain("# Product Plan");
    expect(md).toContain("- Branch");
    expect(md).toContain("  - Leaf A1");

    const json = exportMindmapToJson({
      id: "mm-1",
      title: "Product Plan",
      schemaVersion: 1,
      layout: "mindmap_balanced",
      revision: 3,
      tree,
    });
    const parsed = JSON.parse(json) as { schemaVersion: number; tree: MindmapNode };
    expect(parsed.schemaVersion).toBe(1);
    expect(parsed.tree.nodeId).toBe("root");

    const svg = exportMindmapToSvg(tree, "mindmap_balanced", "Product Plan");
    expect(svg).toContain("<svg ");
    expect(svg).toContain("<path ");
    expect(svg).not.toContain("<script>");
    expect(svg).toContain("&lt;script&gt;");
  });
});
