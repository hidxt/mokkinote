import {
  ChevronDown,
  ChevronRight,
  GitBranchPlus,
  Link2,
  Maximize2,
  Plus,
  Redo2,
  Trash2,
  Undo2,
  ZoomIn,
  ZoomOut,
} from "lucide-react";
import { type DragEvent, type KeyboardEvent, type PointerEvent, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useT } from "@/i18n";
import { cn } from "@/lib/cn";
import { computeMindmapLayout } from "./layout";
import { isDescendantOrSelf } from "./treeOps";
import { type IMindmapEngineProps, type MindmapLayoutMode, VALID_MINDMAP_LAYOUTS } from "./types";

const MIN_SCALE = 0.35;
const MAX_SCALE = 2.4;

export function FlextreeCanvas({
  tree,
  layout,
  selectedNodeId,
  editingNodeId,
  canUndo,
  canRedo,
  onSelectNode,
  onStartEdit,
  onCommitEdit,
  onCancelEdit,
  onAddChild,
  onAddSibling,
  onDeleteSubtree,
  onToggleCollapse,
  onReparent,
  onUndo,
  onRedo,
  onOpenLinks,
  onChangeLayout,
}: IMindmapEngineProps) {
  const t = useT();
  const containerRef = useRef<HTMLDivElement>(null);
  const editInputRef = useRef<HTMLInputElement>(null);

  const [scale, setScale] = useState(1);
  const [translate, setTranslate] = useState({ x: 380, y: 260 });
  const [panning, setPanning] = useState(false);
  const panOriginRef = useRef<{ x: number; y: number; tx: number; ty: number } | null>(null);

  const [editDraft, setEditDraft] = useState("");
  const [draggingNodeId, setDraggingNodeId] = useState<string | null>(null);
  const [dropTargetId, setDropTargetId] = useState<string | null>(null);

  const computed = useMemo(() => computeMindmapLayout(tree, layout), [tree, layout]);

  const fitToView = useCallback(() => {
    const el = containerRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const viewW = Math.max(320, rect.width || 800);
    const viewH = Math.max(280, rect.height || 520);
    const { minX, minY, width, height } = computed.bounds;
    const nextScale = Math.max(MIN_SCALE, Math.min(1.15, Math.min((viewW - 48) / width, (viewH - 80) / height)));
    const centerX = minX + width / 2;
    const centerY = minY + height / 2;
    setScale(Number(nextScale.toFixed(2)));
    setTranslate({
      x: viewW / 2 - centerX * nextScale,
      y: viewH / 2 - centerY * nextScale,
    });
  }, [computed.bounds]);

  // Fit on initial mount or layout switch
  useEffect(() => {
    fitToView();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [layout]);

  // Focus inline edit input when entering edit mode
  useEffect(() => {
    if (!editingNodeId) return;
    const target = computed.nodes.find((n) => n.node.nodeId === editingNodeId);
    setEditDraft(target?.node.text ?? "");
    requestAnimationFrame(() => {
      editInputRef.current?.focus();
      editInputRef.current?.select();
    });
  }, [editingNodeId, computed.nodes]);

  // Mouse wheel zoom
  const handleWheel = (e: React.WheelEvent<HTMLDivElement>) => {
    e.preventDefault();
    const factor = e.deltaY < 0 ? 1.1 : 0.9;
    setScale((prev) => Number(Math.max(MIN_SCALE, Math.min(MAX_SCALE, prev * factor)).toFixed(2)));
  };

  // Drag-to-pan background
  const handlePointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    const target = e.target as HTMLElement;
    if (target.closest("[data-mindmap-node]") || target.closest("[data-mindmap-toolbar]")) {
      return;
    }
    setPanning(true);
    panOriginRef.current = { x: e.clientX, y: e.clientY, tx: translate.x, ty: translate.y };
    e.currentTarget.setPointerCapture(e.pointerId);
  };

  const handlePointerMove = (e: PointerEvent<HTMLDivElement>) => {
    if (!panning || !panOriginRef.current) return;
    const dx = e.clientX - panOriginRef.current.x;
    const dy = e.clientY - panOriginRef.current.y;
    setTranslate({
      x: panOriginRef.current.tx + dx,
      y: panOriginRef.current.ty + dy,
    });
  };

  const handlePointerUp = () => {
    setPanning(false);
    panOriginRef.current = null;
  };

  // XMind-style keyboard shortcuts on canvas
  const handleKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (editingNodeId) return;
    const isMod = e.metaKey || e.ctrlKey;

    if (isMod && e.key.toLowerCase() === "z") {
      e.preventDefault();
      if (e.shiftKey) {
        onRedo();
      } else {
        onUndo();
      }
      return;
    }
    if (isMod && e.key.toLowerCase() === "y") {
      e.preventDefault();
      onRedo();
      return;
    }
    if (e.key === "Tab") {
      e.preventDefault();
      onAddChild(selectedNodeId);
      return;
    }
    if (e.key === "Enter") {
      e.preventDefault();
      if (selectedNodeId === tree.nodeId) {
        onAddChild(selectedNodeId);
      } else {
        onAddSibling(selectedNodeId);
      }
      return;
    }
    if (e.key === " ") {
      e.preventDefault();
      onStartEdit(selectedNodeId);
      return;
    }
    if ((e.key === "Delete" || e.key === "Backspace") && selectedNodeId !== tree.nodeId) {
      e.preventDefault();
      onDeleteSubtree(selectedNodeId);
    }
  };

  // HTML5 Drag & Drop reparenting with strict cycle guard
  const handleNodeDragStart = (e: DragEvent<HTMLDivElement>, nodeId: string) => {
    if (nodeId === tree.nodeId) {
      e.preventDefault();
      return;
    }
    setDraggingNodeId(nodeId);
    e.dataTransfer.setData("text/plain", nodeId);
    e.dataTransfer.effectAllowed = "move";
  };

  const handleNodeDragOver = (e: DragEvent<HTMLDivElement>, candidateParentId: string) => {
    if (!draggingNodeId) return;
    if (isDescendantOrSelf(tree, draggingNodeId, candidateParentId)) {
      e.dataTransfer.dropEffect = "none";
      return;
    }
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    if (dropTargetId !== candidateParentId) {
      setDropTargetId(candidateParentId);
    }
  };

  const handleNodeDrop = (e: DragEvent<HTMLDivElement>, candidateParentId: string) => {
    e.preventDefault();
    const sourceId = draggingNodeId || e.dataTransfer.getData("text/plain");
    setDraggingNodeId(null);
    setDropTargetId(null);
    if (!sourceId || sourceId === tree.nodeId) return;
    onReparent(sourceId, candidateParentId);
  };

  const handleNodeDragEnd = () => {
    setDraggingNodeId(null);
    setDropTargetId(null);
  };

  const isRootSelected = selectedNodeId === tree.nodeId;

  return (
    <div
      ref={containerRef}
      data-testid="mindmap-canvas"
      data-panning={panning ? "true" : "false"}
      tabIndex={0}
      onWheel={handleWheel}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={handlePointerUp}
      onKeyDown={handleKeyDown}
      className="mokki-mindmap-canvas min-h-[480px] h-[calc(100dvh-230px)] rounded-[var(--radius-lg)] border border-[var(--glass-l2-border,var(--border))] focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--ring)]"
    >
      {/* Floating Glass Action Toolbar */}
      <div
        data-mindmap-toolbar="true"
        className="mokki-mindmap-toolbar absolute left-3 top-3 flex-wrap max-w-[calc(100%-1.5rem)]"
      >
        <button
          type="button"
          onClick={() => onAddChild(selectedNodeId)}
          title={t("mindmap.action.addChild")}
          aria-label={t("mindmap.action.addChild")}
          className="inline-flex h-8 items-center gap-1 rounded-[var(--radius-pill)] px-2.5 text-[12px] font-medium hover:bg-[var(--accent)] cursor-pointer"
        >
          <GitBranchPlus className="size-3.5" aria-hidden="true" />
          <span className="hidden md:inline">{t("mindmap.action.addChild")}</span>
        </button>

        <button
          type="button"
          disabled={isRootSelected}
          onClick={() => onAddSibling(selectedNodeId)}
          title={t("mindmap.action.addSibling")}
          aria-label={t("mindmap.action.addSibling")}
          className="inline-flex h-8 items-center gap-1 rounded-[var(--radius-pill)] px-2.5 text-[12px] font-medium hover:bg-[var(--accent)] disabled:opacity-40 cursor-pointer"
        >
          <Plus className="size-3.5" aria-hidden="true" />
          <span className="hidden md:inline">{t("mindmap.action.addSibling")}</span>
        </button>

        <button
          type="button"
          disabled={isRootSelected}
          onClick={() => onDeleteSubtree(selectedNodeId)}
          title={t("mindmap.action.delete")}
          aria-label={t("mindmap.action.delete")}
          className="inline-flex size-8 items-center justify-center rounded-[var(--radius-pill)] text-[var(--destructive)] hover:bg-[var(--accent)] disabled:opacity-40 cursor-pointer"
        >
          <Trash2 className="size-3.5" aria-hidden="true" />
        </button>

        <span className="h-4 w-px bg-[var(--border)] mx-0.5" />

        <button
          type="button"
          disabled={!canUndo}
          onClick={onUndo}
          title={t("mindmap.action.undo")}
          aria-label={t("mindmap.action.undo")}
          className="inline-flex size-8 items-center justify-center rounded-[var(--radius-pill)] hover:bg-[var(--accent)] disabled:opacity-40 cursor-pointer"
        >
          <Undo2 className="size-3.5" aria-hidden="true" />
        </button>

        <button
          type="button"
          disabled={!canRedo}
          onClick={onRedo}
          title={t("mindmap.action.redo")}
          aria-label={t("mindmap.action.redo")}
          className="inline-flex size-8 items-center justify-center rounded-[var(--radius-pill)] hover:bg-[var(--accent)] disabled:opacity-40 cursor-pointer"
        >
          <Redo2 className="size-3.5" aria-hidden="true" />
        </button>

        <span className="h-4 w-px bg-[var(--border)] mx-0.5" />

        <select
          aria-label="Mindmap layout"
          value={layout}
          onChange={(e) => onChangeLayout(e.target.value as MindmapLayoutMode)}
          className="h-7 rounded-[var(--radius-pill)] border border-[var(--border)] bg-[var(--card)] px-2 text-[12px] text-[var(--foreground)] cursor-pointer"
        >
          {VALID_MINDMAP_LAYOUTS.map((mode) => (
            <option key={mode} value={mode}>
              {t(`mindmap.layout.${mode}`)}
            </option>
          ))}
        </select>

        <button
          type="button"
          onClick={() => onOpenLinks(selectedNodeId)}
          title={t("mindmap.action.linkNotes")}
          aria-label={t("mindmap.action.linkNotes")}
          className="inline-flex h-8 items-center gap-1 rounded-[var(--radius-pill)] px-2.5 text-[12px] font-medium hover:bg-[var(--accent)] cursor-pointer"
        >
          <Link2 className="size-3.5" aria-hidden="true" />
          <span className="hidden lg:inline">{t("mindmap.action.linkNotes")}</span>
        </button>
      </div>

      {/* Bottom-Right Zoom & Fit Controls */}
      <div
        data-mindmap-toolbar="true"
        className="mokki-mindmap-toolbar absolute bottom-3 right-3"
      >
        <button
          type="button"
          onClick={() => setScale((s) => Number(Math.max(MIN_SCALE, s - 0.15).toFixed(2)))}
          title={t("mindmap.action.zoomOut")}
          aria-label={t("mindmap.action.zoomOut")}
          className="inline-flex size-7 items-center justify-center rounded-full hover:bg-[var(--accent)] cursor-pointer"
        >
          <ZoomOut className="size-3.5" aria-hidden="true" />
        </button>
        <span className="min-w-[40px] text-center text-[11px] font-medium tabular-nums text-[var(--muted-foreground)]">
          {Math.round(scale * 100)}%
        </span>
        <button
          type="button"
          onClick={() => setScale((s) => Number(Math.min(MAX_SCALE, s + 0.15).toFixed(2)))}
          title={t("mindmap.action.zoomIn")}
          aria-label={t("mindmap.action.zoomIn")}
          className="inline-flex size-7 items-center justify-center rounded-full hover:bg-[var(--accent)] cursor-pointer"
        >
          <ZoomIn className="size-3.5" aria-hidden="true" />
        </button>
        <button
          type="button"
          onClick={fitToView}
          title={t("mindmap.action.fit")}
          aria-label={t("mindmap.action.fit")}
          className="inline-flex size-7 items-center justify-center rounded-full hover:bg-[var(--accent)] cursor-pointer"
        >
          <Maximize2 className="size-3.5" aria-hidden="true" />
        </button>
      </div>

      {/* Transformed World Layer: SVG Bézier Edges + Glass Node Cards */}
      <div
        style={{
          transform: `translate(${translate.x}px, ${translate.y}px) scale(${scale})`,
          transformOrigin: "0 0",
        }}
        className="pointer-events-none absolute left-0 top-0"
      >
        <svg
          className="overflow-visible"
          width={1}
          height={1}
          style={{ position: "absolute", left: 0, top: 0 }}
          aria-hidden="true"
        >
          {computed.edges.map((edge) => {
            const highlighted = edge.fromId === selectedNodeId || edge.toId === selectedNodeId;
            return (
              <path
                key={edge.id}
                d={edge.pathD}
                className="mokki-mindmap-edge"
                data-highlighted={highlighted ? "true" : "false"}
              />
            );
          })}
        </svg>

        {computed.nodes.map((placed) => {
          const { node, depth, x, y, width, height, hiddenDescendantCount } = placed;
          const isRoot = depth === 0;
          const isSelected = node.nodeId === selectedNodeId;
          const isEditing = node.nodeId === editingNodeId;
          const isDropTarget = node.nodeId === dropTargetId;
          const hasChildren = node.children.length > 0;

          return (
            <div
              key={node.nodeId}
              data-mindmap-node={node.nodeId}
              data-selected={isSelected ? "true" : "false"}
              data-drop-target={isDropTarget ? "true" : "false"}
              draggable={!isRoot && !isEditing}
              onDragStart={(e) => handleNodeDragStart(e, node.nodeId)}
              onDragOver={(e) => handleNodeDragOver(e, node.nodeId)}
              onDragLeave={() => {
                if (dropTargetId === node.nodeId) setDropTargetId(null);
              }}
              onDrop={(e) => handleNodeDrop(e, node.nodeId)}
              onDragEnd={handleNodeDragEnd}
              onClick={(e) => {
                e.stopPropagation();
                onSelectNode(node.nodeId);
              }}
              onDoubleClick={(e) => {
                e.stopPropagation();
                onSelectNode(node.nodeId);
                onStartEdit(node.nodeId);
              }}
              style={{
                position: "absolute",
                left: `${x - width / 2}px`,
                top: `${y - height / 2}px`,
                width: `${width}px`,
                minHeight: `${height}px`,
                ...(node.style?.fill ? { backgroundColor: node.style.fill } : {}),
                ...(node.style?.stroke ? { borderColor: node.style.stroke } : {}),
                ...(node.style?.textColor ? { color: node.style.textColor } : {}),
              }}
              className={cn(
                "mokki-mindmap-node pointer-events-auto justify-between",
                isRoot && "mokki-mindmap-node--root",
              )}
            >
              {isEditing ? (
                <input
                  ref={editInputRef}
                  type="text"
                  value={editDraft}
                  onChange={(e) => setEditDraft(e.target.value)}
                  onBlur={() => onCommitEdit(node.nodeId, editDraft.trim() || node.text)}
                  onKeyDown={(e) => {
                    e.stopPropagation();
                    if (e.key === "Enter") {
                      e.preventDefault();
                      onCommitEdit(node.nodeId, editDraft.trim() || node.text);
                    } else if (e.key === "Escape") {
                      e.preventDefault();
                      onCancelEdit();
                    }
                  }}
                  className="w-full min-w-[72px] rounded bg-[var(--card)] px-1.5 py-0.5 text-[inherit] text-[var(--foreground)] focus:outline-none focus:ring-1 focus:ring-[var(--primary)]"
                />
              ) : (
                <span className="min-w-0 flex-1 truncate text-left" title={node.text}>
                  {node.text}
                </span>
              )}

              <div className="flex shrink-0 items-center gap-1">
                {node.linkedNoteIds.length > 0 && (
                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      onSelectNode(node.nodeId);
                      onOpenLinks(node.nodeId);
                    }}
                    title={t("mindmap.action.linkNotes")}
                    className="mokki-mindmap-link-badge cursor-pointer"
                  >
                    <Link2 className="size-2.5" aria-hidden="true" />
                    <span>{node.linkedNoteIds.length}</span>
                  </button>
                )}

                {hasChildren && (
                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      onToggleCollapse(node.nodeId);
                    }}
                    aria-label={node.collapsed ? "Expand branch" : "Collapse branch"}
                    className="mokki-mindmap-collapse-badge cursor-pointer"
                  >
                    {node.collapsed ? (
                      <span>+{hiddenDescendantCount}</span>
                    ) : (
                      <ChevronDown className="size-3" aria-hidden="true" />
                    )}
                  </button>
                )}
                {!hasChildren && node.collapsed && <ChevronRight className="size-3 opacity-50" aria-hidden="true" />}
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}
