import {
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ChevronDown,
  ChevronRight,
  Edit3,
  GitBranchPlus,
  Link2,
  Plus,
  Trash2,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Button, GlassCard } from "@/components/ui";
import { useT } from "@/i18n";
import { countDescendants } from "./treeOps";
import type { MindmapNode } from "./types";

export interface MobileOutlineViewProps {
  tree: MindmapNode;
  selectedNodeId: string;
  editingNodeId: string | null;
  onSelectNode: (nodeId: string) => void;
  onStartEdit: (nodeId: string) => void;
  onCommitEdit: (nodeId: string, nextText: string) => void;
  onCancelEdit: () => void;
  onAddChild: (parentId: string) => void;
  onAddSibling: (targetId: string) => void;
  onDeleteSubtree: (nodeId: string) => void;
  onToggleCollapse: (nodeId: string) => void;
  onMoveUp: (nodeId: string) => void;
  onMoveDown: (nodeId: string) => void;
  onPromote: (nodeId: string) => void;
  onDemote: (nodeId: string) => void;
  onOpenLinks: (nodeId: string) => void;
}

export function MobileOutlineView({
  tree,
  selectedNodeId,
  editingNodeId,
  onSelectNode,
  onStartEdit,
  onCommitEdit,
  onCancelEdit,
  onAddChild,
  onAddSibling,
  onDeleteSubtree,
  onToggleCollapse,
  onMoveUp,
  onMoveDown,
  onPromote,
  onDemote,
  onOpenLinks,
}: MobileOutlineViewProps) {
  const t = useT();
  const [editDraft, setEditDraft] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!editingNodeId) return;
    const findText = (node: MindmapNode): string | null => {
      if (node.nodeId === editingNodeId) return node.text;
      for (const c of node.children) {
        const res = findText(c);
        if (res !== null) return res;
      }
      return null;
    };
    setEditDraft(findText(tree) ?? "");
    requestAnimationFrame(() => inputRef.current?.focus());
  }, [editingNodeId, tree]);

  const isRootSelected = selectedNodeId === tree.nodeId;

  const renderBranch = (node: MindmapNode, depth: number) => {
    const isSelected = node.nodeId === selectedNodeId;
    const isEditing = node.nodeId === editingNodeId;
    const hasChildren = node.children.length > 0;

    return (
      <div key={node.nodeId}>
        <div
          data-selected={isSelected ? "true" : "false"}
          style={{ paddingLeft: `${depth * 18 + 8}px` }}
          onClick={() => onSelectNode(node.nodeId)}
          className="mokki-mindmap-outline-item cursor-pointer"
        >
          {hasChildren ? (
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                onToggleCollapse(node.nodeId);
              }}
              aria-label={node.collapsed ? "Expand" : "Collapse"}
              className="inline-flex size-6 shrink-0 items-center justify-center rounded text-[var(--muted-foreground)] hover:bg-[var(--accent)] cursor-pointer"
            >
              {node.collapsed ? <ChevronRight className="size-4" /> : <ChevronDown className="size-4" />}
            </button>
          ) : (
            <span className="inline-block size-6 shrink-0" />
          )}

          {isEditing ? (
            <input
              ref={inputRef}
              type="text"
              value={editDraft}
              onChange={(e) => setEditDraft(e.target.value)}
              onBlur={() => onCommitEdit(node.nodeId, editDraft.trim() || node.text)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  onCommitEdit(node.nodeId, editDraft.trim() || node.text);
                } else if (e.key === "Escape") {
                  e.preventDefault();
                  onCancelEdit();
                }
              }}
              className="flex-1 rounded border border-[var(--primary)] bg-[var(--card)] px-2 py-1 text-[14px]"
            />
          ) : (
            <span
              className={depth === 0 ? "flex-1 font-semibold text-[15px]" : "flex-1 text-[14px]"}
              onDoubleClick={() => onStartEdit(node.nodeId)}
            >
              {node.text}
            </span>
          )}

          {node.collapsed && hasChildren && (
            <span className="mokki-mindmap-collapse-badge">+{countDescendants(node)}</span>
          )}

          {node.linkedNoteIds.length > 0 && (
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                onSelectNode(node.nodeId);
                onOpenLinks(node.nodeId);
              }}
              className="mokki-mindmap-link-badge cursor-pointer"
            >
              <Link2 className="size-2.5" aria-hidden="true" />
              {node.linkedNoteIds.length}
            </button>
          )}
        </div>

        {hasChildren && !node.collapsed && node.children.map((child) => renderBranch(child, depth + 1))}
      </div>
    );
  };

  return (
    <GlassCard tier="l2" className="p-3 sm:p-4 space-y-3" data-testid="mindmap-outline-view">
      {/* Deterministic Mobile/Touch Hierarchy Toolbar */}
      <div className="flex flex-wrap items-center gap-1.5 border-b border-[var(--border)] pb-3">
        <Button size="sm" variant="secondary" className="mokki-touch-target" onClick={() => onAddChild(selectedNodeId)}>
          <GitBranchPlus className="size-4" aria-hidden="true" />
          <span className="text-[12px]">{t("mindmap.action.addChild")}</span>
        </Button>

        <Button
          size="sm"
          variant="secondary"
          disabled={isRootSelected}
          className="mokki-touch-target"
          onClick={() => onAddSibling(selectedNodeId)}
        >
          <Plus className="size-4" aria-hidden="true" />
          <span className="text-[12px]">{t("mindmap.action.addSibling")}</span>
        </Button>

        <Button
          size="icon"
          variant="ghost"
          aria-label={t("mindmap.action.edit")}
          className="mokki-touch-target"
          onClick={() => onStartEdit(selectedNodeId)}
        >
          <Edit3 className="size-4" aria-hidden="true" />
        </Button>

        <Button
          size="icon"
          variant="ghost"
          disabled={isRootSelected}
          aria-label={t("mindmap.action.moveUp")}
          className="mokki-touch-target"
          onClick={() => onMoveUp(selectedNodeId)}
        >
          <ArrowUp className="size-4" aria-hidden="true" />
        </Button>

        <Button
          size="icon"
          variant="ghost"
          disabled={isRootSelected}
          aria-label={t("mindmap.action.moveDown")}
          className="mokki-touch-target"
          onClick={() => onMoveDown(selectedNodeId)}
        >
          <ArrowDown className="size-4" aria-hidden="true" />
        </Button>

        <Button
          size="icon"
          variant="ghost"
          disabled={isRootSelected}
          aria-label={t("mindmap.action.promote")}
          className="mokki-touch-target"
          onClick={() => onPromote(selectedNodeId)}
        >
          <ArrowLeft className="size-4" aria-hidden="true" />
        </Button>

        <Button
          size="icon"
          variant="ghost"
          disabled={isRootSelected}
          aria-label={t("mindmap.action.demote")}
          className="mokki-touch-target"
          onClick={() => onDemote(selectedNodeId)}
        >
          <ArrowRight className="size-4" aria-hidden="true" />
        </Button>

        <Button
          size="icon"
          variant="ghost"
          aria-label={t("mindmap.action.linkNotes")}
          className="mokki-touch-target"
          onClick={() => onOpenLinks(selectedNodeId)}
        >
          <Link2 className="size-4" aria-hidden="true" />
        </Button>

        <Button
          size="icon"
          variant="ghost"
          disabled={isRootSelected}
          aria-label={t("mindmap.action.delete")}
          className="mokki-touch-target text-[var(--destructive)]"
          onClick={() => onDeleteSubtree(selectedNodeId)}
        >
          <Trash2 className="size-4" aria-hidden="true" />
        </Button>
      </div>

      {/* Collapsible Hierarchical Tree */}
      <div className="space-y-0.5 max-h-[65dvh] overflow-y-auto">{renderBranch(tree, 0)}</div>
    </GlassCard>
  );
}
