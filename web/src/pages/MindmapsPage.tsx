import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  Download,
  GitBranch,
  LayoutGrid,
  ListTree,
  Plus,
  Save,
  Search,
  Trash2,
} from "lucide-react";
import { type FormEvent, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { ApiError } from "@/api/client";
import { type MindmapDocument, mindmapsApi } from "@/api/mindmaps";
import {
  exportMindmapToJson,
  exportMindmapToMarkdown,
  exportMindmapToPng,
  exportMindmapToSvg,
  exportMindmapToXmindPlaceholder,
  triggerFileDownload,
} from "@/components/mindmap/exporters";
import { FlextreeCanvas } from "@/components/mindmap/FlextreeCanvas";
import { LinkedNotesDrawer } from "@/components/mindmap/LinkedNotesDrawer";
import { MobileOutlineView } from "@/components/mindmap/MobileOutlineView";
import {
  addChildNode,
  addSiblingNode,
  countNodes,
  createHistory,
  deleteSubtree,
  demoteNode,
  findNode,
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
  createDefaultMindmapTree,
  type MindmapHistoryState,
  type MindmapLayoutMode,
  type MindmapNode,
} from "@/components/mindmap/types";
import { Alert, Button, GlassCard, toast } from "@/components/ui";
import { useT } from "@/i18n";
import { type ConflictResolutionAction, useConflictStore } from "@/stores/conflictStore";

function detectInitialViewMode(): "canvas" | "outline" {
  if (typeof window !== "undefined" && typeof window.matchMedia === "function") {
    return window.matchMedia("(max-width: 639px)").matches ? "outline" : "canvas";
  }
  return "canvas";
}

function MindmapListView() {
  const t = useT();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [searchQ, setSearchQ] = useState("");
  const [newTitle, setNewTitle] = useState("");
  const [creating, setCreating] = useState(false);

  const listQuery = useQuery({
    queryKey: ["mindmaps", searchQ],
    queryFn: ({ signal }) =>
      mindmapsApi.list({ status: "active", q: searchQ.trim() || undefined, limit: 50 }, signal).then((r) => r.data.items),
  });

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault();
    if (creating) return;
    setCreating(true);
    try {
      const title = newTitle.trim() || t("mindmap.defaultRoot");
      const tree = createDefaultMindmapTree(title, t("mindmap.defaultChild"));
      const res = await mindmapsApi.create({
        title,
        layout: "mindmap_balanced",
        schemaVersion: 1,
        tree,
      });
      setNewTitle("");
      await queryClient.invalidateQueries({ queryKey: ["mindmaps"] });
      navigate(`/mindmaps/${res.data.id}`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setCreating(false);
    }
  };

  const handleDelete = async (item: MindmapDocument) => {
    try {
      await mindmapsApi.remove(item.id, item.revision, false);
      await queryClient.invalidateQueries({ queryKey: ["mindmaps"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const items = listQuery.data ?? [];

  return (
    <div className="space-y-5">
      <GlassCard tier="l2" className="p-4 sm:p-5 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h1 className="flex items-center gap-2 text-[20px] font-semibold tracking-tight">
            <GitBranch className="size-5 text-[var(--primary)]" aria-hidden="true" />
            {t("mindmap.title")}
          </h1>

          <form onSubmit={handleCreate} className="flex flex-wrap items-center gap-2">
            <input
              type="text"
              value={newTitle}
              onChange={(e) => setNewTitle(e.target.value)}
              placeholder={t("mindmap.newTitle")}
              className="h-9 w-52 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-3 text-[13px]"
            />
            <Button type="submit" size="sm" loading={creating}>
              <Plus className="size-4" aria-hidden="true" />
              {t("mindmap.create")}
            </Button>
          </form>
        </div>

        <div className="relative max-w-md">
          <Search
            className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 size-4 text-[var(--muted-foreground)]"
            aria-hidden="true"
          />
          <input
            type="search"
            value={searchQ}
            onChange={(e) => setSearchQ(e.target.value)}
            placeholder={t("common.search")}
            className="h-9 w-full rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] pl-9 pr-3 text-[13px]"
          />
        </div>
      </GlassCard>

      {listQuery.isLoading ? (
        <GlassCard tier="l2" className="p-8 text-center text-[14px] text-[var(--muted-foreground)]">
          {t("common.loading")}
        </GlassCard>
      ) : listQuery.isError ? (
        <Alert variant="danger" title={t("auth.error.network")}>
          {t("auth.error.network")}
        </Alert>
      ) : items.length === 0 ? (
        <GlassCard tier="l2" className="p-10 text-center text-[14px] text-[var(--muted-foreground)]">
          {t("mindmap.empty")}
        </GlassCard>
      ) : (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {items.map((item) => (
            <GlassCard key={item.id} tier="l2" className="flex flex-col justify-between gap-3 p-4">
              <Link to={`/mindmaps/${item.id}`} className="space-y-1.5 group">
                <div className="text-[15px] font-semibold group-hover:text-[var(--primary)] truncate">
                  {item.title}
                </div>
                <div className="flex flex-wrap items-center gap-2 text-[12px] text-[var(--muted-foreground)]">
                  <span>{t(`mindmap.layout.${item.layout}`)}</span>
                  <span>·</span>
                  <span>{t("mindmap.nodesCount", { count: item.nodeCount ?? 1 })}</span>
                  {item.linkedNoteCount ? (
                    <>
                      <span>·</span>
                      <span>{t("mindmap.linksCount", { count: item.linkedNoteCount })}</span>
                    </>
                  ) : null}
                </div>
              </Link>

              <div className="flex items-center justify-between border-t border-[var(--border)]/60 pt-2 text-[11px] text-[var(--muted-foreground)]">
                <span>
                  v{item.revision} · {new Date(item.updatedAt).toLocaleDateString()}
                </span>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t("common.delete")}
                  onClick={() => void handleDelete(item)}
                  className="size-7 text-[var(--muted-foreground)] hover:text-[var(--destructive)]"
                >
                  <Trash2 className="size-3.5" aria-hidden="true" />
                </Button>
              </div>
            </GlassCard>
          ))}
        </div>
      )}
    </div>
  );
}

function MindmapEditorView({ mindmapId }: { mindmapId: string }) {
  const t = useT();
  const queryClient = useQueryClient();
  const enqueueConflict = useConflictStore((s) => s.enqueueConflict);

  const docQuery = useQuery({
    queryKey: ["mindmap", mindmapId],
    queryFn: ({ signal }) => mindmapsApi.get(mindmapId, signal).then((r) => r.data),
  });

  const linksQuery = useQuery({
    queryKey: ["mindmap-links", mindmapId],
    queryFn: ({ signal }) => mindmapsApi.getLinks(mindmapId, signal).then((r) => r.data.items),
  });

  const [title, setTitle] = useState("");
  const [layout, setLayout] = useState<MindmapLayoutMode>("mindmap_balanced");
  const [revision, setRevision] = useState<number>(1);
  const [history, setHistory] = useState<MindmapHistoryState | null>(null);
  const [selectedNodeId, setSelectedNodeId] = useState<string>("");
  const [editingNodeId, setEditingNodeId] = useState<string | null>(null);
  const [viewMode, setViewMode] = useState<"canvas" | "outline">(detectInitialViewMode);
  const [linksDrawerOpen, setLinksDrawerOpen] = useState(false);
  const [exportMenuOpen, setExportMenuOpen] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);

  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  // Hydrate editor state when document loads
  useEffect(() => {
    const doc = docQuery.data;
    if (!doc) return;
    setTitle(doc.title);
    setLayout(doc.layout);
    setRevision(doc.revision);
    setHistory(createHistory(doc.tree));
    setSelectedNodeId((prev) => (prev && findNode(doc.tree, prev) ? prev : doc.tree.nodeId));
    setDirty(false);
  }, [docQuery.data]);

  const persistDocument = useCallback(
    async (nextTitle: string, nextLayout: MindmapLayoutMode, nextTree: MindmapNode, expectedRev: number) => {
      setSaving(true);
      try {
        const res = await mindmapsApi.update(mindmapId, {
          expectedRevision: expectedRev,
          title: nextTitle.trim() || t("mindmap.defaultRoot"),
          layout: nextLayout,
          tree: nextTree,
        });
        setRevision(res.data.revision);
        setDirty(false);
        await queryClient.invalidateQueries({ queryKey: ["mindmaps"] });
        await queryClient.invalidateQueries({ queryKey: ["mindmap-links", mindmapId] });
      } catch (err) {
        if (err instanceof ApiError && err.status === 409) {
          const details = (err.details ?? {}) as {
            expectedRevision?: number;
            serverRevision?: number;
            serverSnapshot?: Partial<MindmapDocument>;
          };
          let serverRev = details.serverRevision ?? expectedRev + 1;
          let serverSnapshot = details.serverSnapshot;
          if (!serverSnapshot?.tree) {
            try {
              const latest = await mindmapsApi.get(mindmapId);
              serverRev = latest.data.revision;
              serverSnapshot = latest.data;
            } catch {
              // Fallback to local snapshot
            }
          }

          const localOutline = exportMindmapToMarkdown(nextTree, nextTitle);
          const serverOutline = serverSnapshot?.tree
            ? exportMindmapToMarkdown(serverSnapshot.tree, serverSnapshot.title)
            : "";

          enqueueConflict({
            entityType: "mindmap",
            entityId: mindmapId,
            title: nextTitle,
            localContent: localOutline,
            serverContent: serverOutline,
            expectedRevision: details.expectedRevision ?? expectedRev,
            serverRevision: serverRev,
            serverUpdatedAt: serverSnapshot?.updatedAt,
            onResolve: async (action: ConflictResolutionAction) => {
              if (action === "keep_local") {
                const updated = await mindmapsApi.update(mindmapId, {
                  expectedRevision: serverRev,
                  title: nextTitle,
                  layout: nextLayout,
                  tree: nextTree,
                });
                setRevision(updated.data.revision);
                setDirty(false);
              } else if (action === "save_copy") {
                await mindmapsApi.create({
                  title: `${nextTitle} (Conflict Copy)`,
                  layout: nextLayout,
                  schemaVersion: 1,
                  tree: nextTree,
                });
                await docQuery.refetch();
              } else {
                await docQuery.refetch();
              }
              await queryClient.invalidateQueries({ queryKey: ["mindmaps"] });
            },
          });
          return;
        }
        toast.error(err instanceof Error ? err.message : t("auth.error.network"));
      } finally {
        setSaving(false);
      }
    },
    [docQuery, enqueueConflict, mindmapId, queryClient, t],
  );

  // Debounced auto-save when dirty
  useEffect(() => {
    if (!dirty || !history) return;
    if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
    saveTimerRef.current = setTimeout(() => {
      void persistDocument(title, layout, history.present, revision);
    }, 800);
    return () => {
      if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
    };
  }, [dirty, history, layout, persistDocument, revision, title]);

  const applyTreeChange = (
    res: { ok: boolean; tree: MindmapNode; createdNodeId?: string; error?: string },
    selectCreated = false,
  ) => {
    if (!res.ok) {
      if (res.error === "CYCLE") {
        toast.warning(t("mindmap.error.cycle"));
      } else if (res.error === "DEPTH_LIMIT" || res.error === "NODE_LIMIT") {
        toast.warning(t("mindmap.error.limit"));
      }
      return;
    }
    setHistory((prev) => (prev ? pushHistory(prev, res.tree) : prev));
    setDirty(true);
    if (selectCreated && res.createdNodeId) {
      setSelectedNodeId(res.createdNodeId);
      setEditingNodeId(res.createdNodeId);
    }
  };

  const currentTree = history?.present ?? null;
  const selectedNode = useMemo(
    () => (currentTree && selectedNodeId ? findNode(currentTree, selectedNodeId) ?? currentTree : currentTree),
    [currentTree, selectedNodeId],
  );

  if (docQuery.isLoading || !currentTree) {
    return (
      <GlassCard tier="l2" className="p-8 text-center text-[14px] text-[var(--muted-foreground)]">
        {t("common.loading")}
      </GlassCard>
    );
  }

  if (docQuery.isError) {
    return (
      <Alert variant="danger" title={t("auth.error.network")}>
        {t("auth.error.network")}
      </Alert>
    );
  }

  const handleExport = async (format: "png" | "svg" | "markdown" | "json" | "xmind") => {
    setExportMenuOpen(false);
    const safeName = title.trim() || currentTree.text || "mindmap";
    try {
      if (format === "xmind") {
        exportMindmapToXmindPlaceholder();
        toast.info(t("mindmap.export.xmindHint"));
        return;
      }
      if (format === "markdown") {
        const md = exportMindmapToMarkdown(currentTree, title);
        triggerFileDownload(`${safeName}.md`, md, "text/markdown;charset=utf-8");
        return;
      }
      if (format === "json") {
        const json = exportMindmapToJson({
          id: mindmapId,
          title,
          schemaVersion: 1,
          layout,
          revision,
          tree: currentTree,
        });
        triggerFileDownload(`${safeName}.json`, json, "application/json;charset=utf-8");
        return;
      }
      if (format === "svg") {
        const svg = exportMindmapToSvg(currentTree, layout, title);
        triggerFileDownload(`${safeName}.svg`, svg, "image/svg+xml;charset=utf-8");
        return;
      }
      await exportMindmapToPng(currentTree, layout, title);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Export failed");
    }
  };

  return (
    <div className="space-y-3">
      {/* Top Mindmap Header Bar */}
      <GlassCard tier="l2" className="flex flex-wrap items-center justify-between gap-2.5 px-4 py-3">
        <div className="flex min-w-0 flex-1 items-center gap-2.5">
          <Link
            to="/mindmaps"
            aria-label={t("mindmap.title")}
            className="inline-flex size-8 shrink-0 items-center justify-center rounded-[var(--radius-sm)] text-[var(--muted-foreground)] hover:bg-[var(--accent)] hover:text-[var(--foreground)]"
          >
            <ArrowLeft className="size-4" aria-hidden="true" />
          </Link>

          <input
            type="text"
            value={title}
            onChange={(e) => {
              setTitle(e.target.value);
              setDirty(true);
            }}
            aria-label={t("mindmap.newTitle")}
            className="min-w-[140px] flex-1 rounded-[var(--radius-xs)] bg-transparent px-1.5 text-[16px] font-semibold tracking-tight focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--ring)]"
          />

          <span className="hidden md:inline text-[12px] text-[var(--muted-foreground)] tabular-nums">
            {t("mindmap.nodesCount", { count: countNodes(currentTree) })} · v{revision} ·{" "}
            {saving ? t("mindmap.saving") : dirty ? "*" : t("mindmap.saved")}
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            data-testid="mindmap-outline-toggle"
            size="sm"
            variant="secondary"
            onClick={() => setViewMode((m) => (m === "canvas" ? "outline" : "canvas"))}
          >
            {viewMode === "canvas" ? (
              <>
                <ListTree className="size-4" aria-hidden="true" />
                <span>{t("mindmap.view.outline")}</span>
              </>
            ) : (
              <>
                <LayoutGrid className="size-4" aria-hidden="true" />
                <span>{t("mindmap.view.canvas")}</span>
              </>
            )}
          </Button>

          <div className="relative">
            <Button
              data-testid="mindmap-export-btn"
              size="sm"
              variant="secondary"
              onClick={() => setExportMenuOpen((v) => !v)}
            >
              <Download className="size-4" aria-hidden="true" />
              <span>{t("mindmap.action.export")}</span>
            </Button>

            {exportMenuOpen && (
              <div className="glass-popover glass-surface absolute right-0 top-10 z-[var(--z-overlay,50)] w-52 rounded-[var(--radius-md)] p-1.5 shadow-lg space-y-0.5 text-[13px]">
                <button
                  type="button"
                  onClick={() => void handleExport("png")}
                  className="flex w-full items-center rounded-[var(--radius-xs)] px-2.5 py-1.5 text-left hover:bg-[var(--accent)] cursor-pointer"
                >
                  {t("mindmap.export.png")}
                </button>
                <button
                  type="button"
                  onClick={() => void handleExport("svg")}
                  className="flex w-full items-center rounded-[var(--radius-xs)] px-2.5 py-1.5 text-left hover:bg-[var(--accent)] cursor-pointer"
                >
                  {t("mindmap.export.svg")}
                </button>
                <button
                  type="button"
                  onClick={() => void handleExport("markdown")}
                  className="flex w-full items-center rounded-[var(--radius-xs)] px-2.5 py-1.5 text-left hover:bg-[var(--accent)] cursor-pointer"
                >
                  {t("mindmap.export.markdown")}
                </button>
                <button
                  type="button"
                  onClick={() => void handleExport("json")}
                  className="flex w-full items-center rounded-[var(--radius-xs)] px-2.5 py-1.5 text-left hover:bg-[var(--accent)] cursor-pointer"
                >
                  {t("mindmap.export.json")}
                </button>
                <button
                  type="button"
                  onClick={() => void handleExport("xmind")}
                  className="flex w-full items-center rounded-[var(--radius-xs)] px-2.5 py-1.5 text-left text-[var(--muted-foreground)] hover:bg-[var(--accent)] cursor-pointer"
                >
                  {t("mindmap.export.xmind")}
                </button>
              </div>
            )}
          </div>

          <Button
            size="sm"
            loading={saving}
            onClick={() => void persistDocument(title, layout, currentTree, revision)}
          >
            <Save className="size-4" aria-hidden="true" />
            <span>{t("common.save")}</span>
          </Button>
        </div>
      </GlassCard>

      {/* Main Editor Surface: Flextree Canvas vs Mobile/Touch Outline */}
      {viewMode === "canvas" ? (
        <FlextreeCanvas
          tree={currentTree}
          layout={layout}
          selectedNodeId={selectedNodeId || currentTree.nodeId}
          editingNodeId={editingNodeId}
          canUndo={(history?.past.length ?? 0) > 0}
          canRedo={(history?.future.length ?? 0) > 0}
          onSelectNode={setSelectedNodeId}
          onStartEdit={setEditingNodeId}
          onCommitEdit={(nodeId, nextText) => {
            setEditingNodeId(null);
            applyTreeChange(updateNodeText(currentTree, nodeId, nextText));
          }}
          onCancelEdit={() => setEditingNodeId(null)}
          onAddChild={(parentId) => applyTreeChange(addChildNode(currentTree, parentId, t("mindmap.defaultChild")), true)}
          onAddSibling={(targetId) => applyTreeChange(addSiblingNode(currentTree, targetId, t("mindmap.defaultChild")), true)}
          onDeleteSubtree={(nodeId) => {
            applyTreeChange(deleteSubtree(currentTree, nodeId));
            setSelectedNodeId(currentTree.nodeId);
          }}
          onToggleCollapse={(nodeId) => applyTreeChange(toggleNodeCollapse(currentTree, nodeId))}
          onReparent={(nodeId, newParentId) => applyTreeChange(reparentNode(currentTree, nodeId, newParentId))}
          onUndo={() => {
            setHistory((prev) => (prev ? undoHistory(prev) : prev));
            setDirty(true);
          }}
          onRedo={() => {
            setHistory((prev) => (prev ? redoHistory(prev) : prev));
            setDirty(true);
          }}
          onOpenLinks={(nodeId) => {
            setSelectedNodeId(nodeId);
            setLinksDrawerOpen(true);
          }}
          onChangeLayout={(nextLayout) => {
            setLayout(nextLayout);
            setDirty(true);
          }}
        />
      ) : (
        <MobileOutlineView
          tree={currentTree}
          selectedNodeId={selectedNodeId || currentTree.nodeId}
          editingNodeId={editingNodeId}
          onSelectNode={setSelectedNodeId}
          onStartEdit={setEditingNodeId}
          onCommitEdit={(nodeId, nextText) => {
            setEditingNodeId(null);
            applyTreeChange(updateNodeText(currentTree, nodeId, nextText));
          }}
          onCancelEdit={() => setEditingNodeId(null)}
          onAddChild={(parentId) => applyTreeChange(addChildNode(currentTree, parentId, t("mindmap.defaultChild")), true)}
          onAddSibling={(targetId) => applyTreeChange(addSiblingNode(currentTree, targetId, t("mindmap.defaultChild")), true)}
          onDeleteSubtree={(nodeId) => {
            applyTreeChange(deleteSubtree(currentTree, nodeId));
            setSelectedNodeId(currentTree.nodeId);
          }}
          onToggleCollapse={(nodeId) => applyTreeChange(toggleNodeCollapse(currentTree, nodeId))}
          onMoveUp={(nodeId) => applyTreeChange(moveNodeOrder(currentTree, nodeId, "up"))}
          onMoveDown={(nodeId) => applyTreeChange(moveNodeOrder(currentTree, nodeId, "down"))}
          onPromote={(nodeId) => applyTreeChange(promoteNode(currentTree, nodeId))}
          onDemote={(nodeId) => applyTreeChange(demoteNode(currentTree, nodeId))}
          onOpenLinks={(nodeId) => {
            setSelectedNodeId(nodeId);
            setLinksDrawerOpen(true);
          }}
        />
      )}

      {linksDrawerOpen && selectedNode && (
        <LinkedNotesDrawer
          node={selectedNode}
          serverLinks={linksQuery.data ?? []}
          onLinkNote={(noteId) => applyTreeChange(linkNoteToNode(currentTree, selectedNode.nodeId, noteId))}
          onUnlinkNote={(noteId) => applyTreeChange(unlinkNoteFromNode(currentTree, selectedNode.nodeId, noteId))}
          onClose={() => setLinksDrawerOpen(false)}
        />
      )}
    </div>
  );
}

export function MindmapsPage() {
  const { mindmapId } = useParams<{ mindmapId?: string }>();
  if (mindmapId) {
    return <MindmapEditorView mindmapId={mindmapId} />;
  }
  return <MindmapListView />;
}
