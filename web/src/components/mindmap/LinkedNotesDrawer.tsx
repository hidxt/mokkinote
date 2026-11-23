import { useQuery } from "@tanstack/react-query";
import { ExternalLink, Link2, Plus, Search, Unlink, X } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import type { MindmapLinkedNoteItem } from "@/api/mindmaps";
import { notesApi } from "@/api/notes";
import { Button, GlassCard } from "@/components/ui";
import { useT } from "@/i18n";
import { cn } from "@/lib/cn";
import type { MindmapNode } from "./types";

export interface LinkedNotesDrawerProps {
  node: MindmapNode;
  serverLinks: MindmapLinkedNoteItem[];
  onLinkNote: (noteId: string) => void;
  onUnlinkNote: (noteId: string) => void;
  onClose: () => void;
}

export function LinkedNotesDrawer({
  node,
  serverLinks,
  onLinkNote,
  onUnlinkNote,
  onClose,
}: LinkedNotesDrawerProps) {
  const t = useT();
  const [searchQ, setSearchQ] = useState("");

  const searchQuery = useQuery({
    queryKey: ["mindmap-note-search", searchQ],
    queryFn: ({ signal }) =>
      notesApi.list({ status: "active", q: searchQ.trim() || undefined, limit: 12 }, signal).then((r) => r.data.items),
  });

  const serverLinkMap = useMemo(() => {
    const map = new Map<string, MindmapLinkedNoteItem>();
    for (const item of serverLinks) {
      if (item.nodeId === node.nodeId || !map.has(item.noteId)) {
        map.set(item.noteId, item);
      }
    }
    return map;
  }, [serverLinks, node.nodeId]);

  const candidates = useMemo(
    () => (searchQuery.data ?? []).filter((candidate) => !node.linkedNoteIds.includes(candidate.id)),
    [searchQuery.data, node.linkedNoteIds],
  );

  return (
    <div
      role="dialog"
      aria-label={t("mindmap.drawer.title")}
      className="fixed inset-y-0 right-0 z-[var(--z-modal,60)] flex w-full max-w-md justify-end bg-black/25 backdrop-blur-[2px]"
      onClick={onClose}
    >
      <GlassCard
        tier="l3"
        onClick={(e) => e.stopPropagation()}
        className="flex h-full w-full flex-col gap-4 rounded-none sm:rounded-l-[var(--radius-lg)] p-5 overflow-y-auto"
      >
        <div className="flex items-start justify-between gap-2 border-b border-[var(--border)] pb-3">
          <div className="min-w-0">
            <h2 className="flex items-center gap-1.5 text-[15px] font-semibold">
              <Link2 className="size-4 text-[var(--primary)]" aria-hidden="true" />
              {t("mindmap.drawer.title")}
            </h2>
            <p className="truncate text-[12px] text-[var(--muted-foreground)] mt-0.5">{node.text}</p>
          </div>
          <Button variant="ghost" size="icon" aria-label={t("common.close")} onClick={onClose}>
            <X className="size-4" aria-hidden="true" />
          </Button>
        </div>

        {/* Linked Notes (with graceful degradation for archived / deleted notes) */}
        <div className="space-y-2">
          <h3 className="text-[12px] font-semibold uppercase tracking-wide text-[var(--muted-foreground)]">
            {t("mindmap.drawer.linked")} ({node.linkedNoteIds.length})
          </h3>
          {node.linkedNoteIds.length === 0 ? (
            <p className="text-[13px] text-[var(--muted-foreground)]">{t("common.empty")}</p>
          ) : (
            <div className="space-y-2">
              {node.linkedNoteIds.map((noteId) => {
                const info = serverLinkMap.get(noteId);
                const status = info?.status ?? "active";
                const title = info?.title || noteId;

                return (
                  <div
                    key={noteId}
                    className={cn(
                      "mokki-note-chip",
                      status === "archived" && "mokki-note-chip--archived",
                      status === "deleted" && "mokki-note-chip--deleted",
                    )}
                  >
                    <div className="min-w-0 flex-1 space-y-0.5">
                      <div className="mokki-note-chip-title truncate text-[13px] font-medium">{title}</div>
                      {status === "archived" && (
                        <span className="inline-block text-[11px] text-[var(--muted-foreground)]">
                          {t("mindmap.drawer.archived")}
                        </span>
                      )}
                      {status === "deleted" && (
                        <span className="inline-block text-[11px] text-[var(--destructive)]">
                          {t("mindmap.drawer.deleted")}
                        </span>
                      )}
                    </div>

                    <div className="flex shrink-0 items-center gap-1">
                      {status !== "deleted" && (
                        <Link
                          to={`/notes/${encodeURIComponent(noteId)}`}
                          aria-label={t("mindmap.drawer.open")}
                          className="inline-flex size-8 items-center justify-center rounded-[var(--radius-xs)] text-[var(--primary)] hover:bg-[var(--accent)]"
                        >
                          <ExternalLink className="size-3.5" aria-hidden="true" />
                        </Link>
                      )}
                      <Button
                        size="icon"
                        variant="ghost"
                        aria-label={t("mindmap.drawer.unlink")}
                        onClick={() => onUnlinkNote(noteId)}
                        className="size-8 text-[var(--muted-foreground)] hover:text-[var(--destructive)]"
                      >
                        <Unlink className="size-3.5" aria-hidden="true" />
                      </Button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>

        {/* Search & Attach Existing Notes */}
        <div className="space-y-2.5 border-t border-[var(--border)] pt-3">
          <div className="relative">
            <Search
              className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 size-4 text-[var(--muted-foreground)]"
              aria-hidden="true"
            />
            <input
              type="search"
              value={searchQ}
              onChange={(e) => setSearchQ(e.target.value)}
              placeholder={t("mindmap.drawer.searchPlaceholder")}
              className="h-9 w-full rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] pl-9 pr-3 text-[13px]"
            />
          </div>

          <ul className="space-y-1.5">
            {candidates.map((note) => {
              const preview = (note.title || note.contentMd.split("\n")[0] || note.id).slice(0, 60);
              return (
                <li
                  key={note.id}
                  className="flex items-center justify-between gap-2 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/70 px-3 py-2 text-[13px]"
                >
                  <span className="min-w-0 flex-1 truncate">{preview}</span>
                  <Button size="sm" variant="secondary" onClick={() => onLinkNote(note.id)}>
                    <Plus className="size-3.5" aria-hidden="true" />
                    {t("mindmap.drawer.link")}
                  </Button>
                </li>
              );
            })}
          </ul>
        </div>
      </GlassCard>
    </div>
  );
}
