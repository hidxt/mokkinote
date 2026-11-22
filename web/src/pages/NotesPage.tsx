import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, CheckSquare, Filter, Pin, Search, X } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { ApiError } from "@/api/client";
import { type Note, type NoteVisibility, notesApi } from "@/api/notes";
import { MarkdownEditor } from "@/components/editor/MarkdownEditor";
import { ActivityHeatmap } from "@/components/notes/ActivityHeatmap";
import { NoteCard } from "@/components/notes/NoteCard";
import { TagTree } from "@/components/notes/TagTree";
import { Alert, Button, GlassCard, toast } from "@/components/ui";
import { useT } from "@/i18n";
import { useAuthStore } from "@/stores/authStore";
import { type ConflictResolutionAction, useConflictStore } from "@/stores/conflictStore";

export interface NotesPageProps {
  mode?: "active" | "archived";
}

function getCurrentYearMonth(): { year: number; month: number } {
  const now = new Date();
  return { year: now.getFullYear(), month: now.getMonth() + 1 };
}

export function NotesPage({ mode = "active" }: NotesPageProps) {
  const t = useT();
  const queryClient = useQueryClient();
  const bootstrapStatus = useAuthStore((s) => s.bootstrapStatus);
  const enqueueConflict = useConflictStore((s) => s.enqueueConflict);

  // Compose state
  const [composerContent, setComposerContent] = useState("");
  const [composerVisibility, setComposerVisibility] = useState<NoteVisibility>("private");
  const [composerAttachments, setComposerAttachments] = useState<string[]>([]);
  const [creating, setCreating] = useState(false);

  // Filters
  const [searchText, setSearchText] = useState("");
  const [selectedTag, setSelectedTag] = useState<string | undefined>(undefined);
  const [selectedDate, setSelectedDate] = useState<string | undefined>(undefined);
  const [pinnedOnly, setPinnedOnly] = useState(false);
  const [incompleteTasksOnly, setIncompleteTasksOnly] = useState(false);

  const initialYm = useMemo(() => getCurrentYearMonth(), []);
  const [calYear, setCalYear] = useState(initialYm.year);
  const [calMonth, setCalMonth] = useState(initialYm.month);

  const listParams = useMemo(
    () => ({
      status: mode,
      q: searchText.trim() || undefined,
      tag: selectedTag,
      date_from: selectedDate,
      date_to: selectedDate,
      pinned: pinnedOnly ? true : undefined,
      has_incomplete_tasks: incompleteTasksOnly ? true : undefined,
      order_by: "pinned_updated" as const,
      order_dir: "desc" as const,
      limit: 50,
    }),
    [mode, searchText, selectedTag, selectedDate, pinnedOnly, incompleteTasksOnly],
  );

  const notesQuery = useQuery({
    queryKey: ["notes", listParams],
    queryFn: ({ signal }) => notesApi.list(listParams, signal).then((r) => r.data.items),
  });

  const tagsQuery = useQuery({
    queryKey: ["tags"],
    queryFn: ({ signal }) => notesApi.listTags(signal).then((r) => r.data.items),
  });

  const calendarQuery = useQuery({
    queryKey: ["calendar", calYear, calMonth],
    queryFn: ({ signal }) => notesApi.getCalendarStats({ year: calYear, month: calMonth }, signal).then((r) => r.data),
  });

  const knownTags = useMemo(() => (tagsQuery.data ?? []).map((item) => item.name), [tagsQuery.data]);
  const notes = notesQuery.data ?? [];

  const invalidateNoteData = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["notes"] }),
      queryClient.invalidateQueries({ queryKey: ["tags"] }),
      queryClient.invalidateQueries({ queryKey: ["calendar"] }),
    ]);
  };

  const handleCreateNote = async () => {
    const trimmed = composerContent.trim();
    if (!trimmed || creating) return;
    setCreating(true);
    try {
      await notesApi.create({
        contentMd: composerContent,
        visibility: composerVisibility,
        attachmentIds: composerAttachments.length > 0 ? composerAttachments : undefined,
      });
      setComposerContent("");
      setComposerAttachments([]);
      await invalidateNoteData();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setCreating(false);
    }
  };

  const handleUpdateNote = async (note: Note, nextContent: string) => {
    try {
      await notesApi.update(note.id, {
        expectedRevision: note.revision,
        contentMd: nextContent,
      });
      await invalidateNoteData();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        const details = (err.details ?? {}) as {
          expectedRevision?: number;
          serverRevision?: number;
          serverSnapshot?: Partial<Note>;
        };
        let serverRevision = details.serverRevision ?? note.revision + 1;
        let serverContent = details.serverSnapshot?.contentMd;
        let serverUpdatedAt = details.serverSnapshot?.updatedAt;

        if (serverContent === undefined) {
          try {
            const latest = await notesApi.get(note.id);
            serverRevision = latest.data.revision;
            serverContent = latest.data.contentMd;
            serverUpdatedAt = latest.data.updatedAt;
          } catch {
            serverContent = note.contentMd;
          }
        }

        enqueueConflict({
          entityType: "note",
          entityId: note.id,
          title: note.title || note.id,
          localContent: nextContent,
          serverContent,
          expectedRevision: details.expectedRevision ?? note.revision,
          serverRevision,
          serverUpdatedAt,
          onResolve: async (action: ConflictResolutionAction) => {
            if (action === "keep_local") {
              await notesApi.update(note.id, {
                expectedRevision: serverRevision,
                contentMd: nextContent,
              });
            } else if (action === "save_copy") {
              await notesApi.create({
                contentMd: nextContent,
                visibility: note.visibility,
              });
            }
            await invalidateNoteData();
          },
        });
        return;
      }
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
      throw err;
    }
  };

  const handleTogglePin = async (note: Note) => {
    try {
      await notesApi.update(note.id, {
        expectedRevision: note.revision,
        isPinned: !note.isPinned,
      });
      await invalidateNoteData();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleToggleArchive = async (note: Note) => {
    try {
      await notesApi.update(note.id, {
        expectedRevision: note.revision,
        status: note.status === "archived" ? "active" : "archived",
      });
      await invalidateNoteData();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleDelete = async (note: Note) => {
    try {
      await notesApi.remove(note.id, note.revision, false);
      await invalidateNoteData();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleRestore = async (note: Note) => {
    try {
      await notesApi.restore(note.id);
      await invalidateNoteData();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleReaction = async (note: Note, emoji: string) => {
    try {
      await notesApi.toggleReaction(note.id, emoji);
      await queryClient.invalidateQueries({ queryKey: ["notes"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const hasActiveFilters = Boolean(searchText.trim() || selectedTag || selectedDate || pinnedOnly || incompleteTasksOnly);

  const clearFilters = () => {
    setSearchText("");
    setSelectedTag(undefined);
    setSelectedDate(undefined);
    setPinnedOnly(false);
    setIncompleteTasksOnly(false);
  };

  return (
    <div className="space-y-4">
      {bootstrapStatus && !bootstrapStatus.recoveryKeyConfirmed && (
        <Alert variant="warning" title={t("workspace.m1.recoveryPending")}>
          <div className="mt-2">
            <Link to="/setup">
              <Button variant="secondary" size="sm">
                <AlertTriangle className="size-4" aria-hidden="true" />
                {t("workspace.m1.goRecovery")}
              </Button>
            </Link>
          </div>
        </Alert>
      )}

      <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1fr)_272px] items-start">
        {/* Main Column */}
        <div className="min-w-0 space-y-4">
          {/* Header + Filter Bar */}
          <GlassCard tier="l2" className="p-3 sm:p-4 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h1 className="text-[20px] font-semibold tracking-tight">
                {mode === "archived" ? t("nav.archived") : t("nav.notes")}
              </h1>

              <div className="flex flex-wrap items-center gap-1.5">
                <Button
                  variant={pinnedOnly ? "primary" : "ghost"}
                  size="sm"
                  onClick={() => setPinnedOnly((v) => !v)}
                  className="h-8 px-2.5 text-[12px]"
                >
                  <Pin className="size-3.5" aria-hidden="true" />
                  {t("common.pin")}
                </Button>
                <Button
                  variant={incompleteTasksOnly ? "primary" : "ghost"}
                  size="sm"
                  onClick={() => setIncompleteTasksOnly((v) => !v)}
                  className="h-8 px-2.5 text-[12px]"
                >
                  <CheckSquare className="size-3.5" aria-hidden="true" />
                  TODO
                </Button>
                {hasActiveFilters && (
                  <Button variant="ghost" size="sm" onClick={clearFilters} className="h-8 px-2.5 text-[12px]">
                    <X className="size-3.5" aria-hidden="true" />
                    {t("notes.filter.clear")}
                  </Button>
                )}
              </div>
            </div>

            <div className="relative">
              <Search
                className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 size-4 text-[var(--muted-foreground)]"
                aria-hidden="true"
              />
              <input
                type="search"
                value={searchText}
                onChange={(e) => setSearchText(e.target.value)}
                placeholder={t("notes.searchPlaceholder")}
                aria-label={t("common.search")}
                className="h-10 w-full rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] pl-9 pr-3 text-[14px] text-[var(--foreground)] placeholder:text-[var(--muted-foreground)] focus:outline-none focus:ring-2 focus:ring-[var(--ring)]"
              />
            </div>

            {(selectedTag || selectedDate) && (
              <div className="flex flex-wrap items-center gap-1.5 text-[12px]">
                <Filter className="size-3.5 text-[var(--muted-foreground)]" aria-hidden="true" />
                {selectedTag && (
                  <button
                    type="button"
                    onClick={() => setSelectedTag(undefined)}
                    className="mokki-tag-chip cursor-pointer"
                  >
                    #{selectedTag} <X className="size-3" aria-hidden="true" />
                  </button>
                )}
                {selectedDate && (
                  <button
                    type="button"
                    onClick={() => setSelectedDate(undefined)}
                    className="mokki-tag-chip cursor-pointer"
                  >
                    {selectedDate} <X className="size-3" aria-hidden="true" />
                  </button>
                )}
              </div>
            )}
          </GlassCard>

          {/* Quick Composer (Active Notes mode) */}
          {mode === "active" && (
            <GlassCard tier="l2" className="p-3 sm:p-4 space-y-2.5">
              <MarkdownEditor
                value={composerContent}
                onChange={setComposerContent}
                onSave={() => void handleCreateNote()}
                onAttachmentUploaded={(id) => setComposerAttachments((prev) => [...prev, id])}
                knownTags={knownTags}
                saving={creating}
                showSaveButton
                minHeightClass="min-h-[150px]"
              />
              <div className="flex flex-wrap items-center justify-between gap-2 text-[12px] text-[var(--muted-foreground)]">
                <div className="flex items-center gap-2">
                  <select
                    aria-label="Visibility"
                    value={composerVisibility}
                    onChange={(e) => setComposerVisibility(e.target.value as NoteVisibility)}
                    className="h-8 rounded-[var(--radius-xs)] border border-[var(--border)] bg-[var(--card)] px-2 text-[12px] text-[var(--foreground)]"
                  >
                    <option value="private">{t("notes.visibility.private")}</option>
                    <option value="protected">{t("notes.visibility.protected")}</option>
                    <option value="public">{t("notes.visibility.public")}</option>
                  </select>
                  {composerAttachments.length > 0 && (
                    <span>{composerAttachments.length} attachment(s)</span>
                  )}
                </div>
                <span className="hidden sm:inline">Ctrl/⌘ + Enter</span>
              </div>
            </GlassCard>
          )}

          {/* Notes Feed */}
          {notesQuery.isLoading ? (
            <GlassCard tier="l2" className="p-8 text-center text-[14px] text-[var(--muted-foreground)]">
              {t("common.loading")}
            </GlassCard>
          ) : notesQuery.isError ? (
            <Alert variant="danger" title={t("auth.error.network")}>
              <div className="mt-2">
                <Button size="sm" variant="secondary" onClick={() => void notesQuery.refetch()}>
                  {t("common.retry")}
                </Button>
              </div>
            </Alert>
          ) : notes.length === 0 ? (
            <GlassCard tier="l2" className="p-10 text-center text-[14px] text-[var(--muted-foreground)]">
              {mode === "archived" ? t("notes.archivedEmpty") : t("notes.empty")}
            </GlassCard>
          ) : (
            <div className="space-y-3">
              {notes.map((note) => (
                <NoteCard
                  key={note.id}
                  note={note}
                  knownTags={knownTags}
                  onUpdate={handleUpdateNote}
                  onTogglePin={handleTogglePin}
                  onToggleArchive={handleToggleArchive}
                  onDelete={handleDelete}
                  onRestore={handleRestore}
                  onReaction={handleReaction}
                  onTagClick={(tag) => setSelectedTag((prev) => (prev === tag ? undefined : tag))}
                />
              ))}
            </div>
          )}
        </div>

        {/* Right Sidebar: Calendar Heatmap + Hierarchical Tag Tree */}
        <aside className="space-y-4 xl:sticky xl:top-6">
          <GlassCard tier="l2" className="p-4 space-y-2.5">
            <h2 className="text-[13px] font-semibold text-[var(--foreground)]">{t("notes.calendar.title")}</h2>
            <ActivityHeatmap
              year={calYear}
              month={calMonth}
              days={calendarQuery.data?.days ?? []}
              selectedDate={selectedDate}
              timezone={calendarQuery.data?.timezone}
              onSelectDate={setSelectedDate}
              onMonthChange={(y, m) => {
                setCalYear(y);
                setCalMonth(m);
              }}
            />
          </GlassCard>

          <GlassCard tier="l2" className="p-4 space-y-2.5">
            <h2 className="text-[13px] font-semibold text-[var(--foreground)]">{t("notes.tags.title")}</h2>
            {(tagsQuery.data ?? []).length === 0 ? (
              <p className="text-[12px] text-[var(--muted-foreground)]">{t("common.empty")}</p>
            ) : (
              <TagTree
                tags={tagsQuery.data ?? []}
                selectedTag={selectedTag}
                onSelectTag={setSelectedTag}
              />
            )}
          </GlassCard>
        </aside>
      </div>
    </div>
  );
}
