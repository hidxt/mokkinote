import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, Edit3, Hash, Link2, MessageSquare, Send, Share2, Trash2 } from "lucide-react";
import { type FormEvent, useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { ApiError } from "@/api/client";
import { type Note, notesApi } from "@/api/notes";
import { MarkdownEditor } from "@/components/editor/MarkdownEditor";
import { extractHeadings, MarkdownRenderer } from "@/components/editor/MarkdownRenderer";
import { ShareNoteDialog } from "@/components/notes/ShareNoteDialog";
import { Alert, Button, GlassCard, toast } from "@/components/ui";
import { useT } from "@/i18n";
import { type ConflictResolutionAction, useConflictStore } from "@/stores/conflictStore";

function toggleMarkdownTaskAt(markdown: string, targetIndex: number, nextChecked: boolean): string {
  let seen = 0;
  return markdown.replace(/^(\s*[-*+]\s+\[)([ xX])(\])/gm, (full, prefix: string, _mark: string, suffix: string) => {
    const current = seen++;
    if (current !== targetIndex) return full;
    return `${prefix}${nextChecked ? "x" : " "}${suffix}`;
  });
}

export function NoteDetailPage() {
  const { id } = useParams<{ id: string }>();
  const navigate = useNavigate();
  const t = useT();
  const queryClient = useQueryClient();
  const enqueueConflict = useConflictStore((s) => s.enqueueConflict);

  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState("");
  const [saving, setSaving] = useState(false);
  const [shareOpen, setShareOpen] = useState(false);
  const [commentText, setCommentText] = useState("");
  const [postingComment, setPostingComment] = useState(false);

  const noteQuery = useQuery({
    queryKey: ["note", id],
    enabled: Boolean(id),
    queryFn: ({ signal }) => notesApi.get(id!, signal).then((r) => r.data),
  });

  const commentsQuery = useQuery({
    queryKey: ["note-comments", id],
    enabled: Boolean(id),
    queryFn: ({ signal }) => notesApi.listComments(id!, signal).then((r) => r.data.items),
  });

  const linksQuery = useQuery({
    queryKey: ["note-links", id],
    enabled: Boolean(id),
    queryFn: ({ signal }) => notesApi.getLinks(id!, signal).then((r) => r.data),
  });

  const note = noteQuery.data;
  const headings = useMemo(() => (note ? extractHeadings(note.contentMd) : []), [note]);

  const saveContent = async (targetNote: Note, nextContent: string) => {
    setSaving(true);
    try {
      await notesApi.update(targetNote.id, {
        expectedRevision: targetNote.revision,
        contentMd: nextContent,
      });
      setEditing(false);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["note", targetNote.id] }),
        queryClient.invalidateQueries({ queryKey: ["notes"] }),
      ]);
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        const details = (err.details ?? {}) as {
          expectedRevision?: number;
          serverRevision?: number;
          serverSnapshot?: Partial<Note>;
        };
        let serverRevision = details.serverRevision ?? targetNote.revision + 1;
        let serverContent = details.serverSnapshot?.contentMd;
        let serverUpdatedAt = details.serverSnapshot?.updatedAt;

        if (serverContent === undefined) {
          try {
            const latest = await notesApi.get(targetNote.id);
            serverRevision = latest.data.revision;
            serverContent = latest.data.contentMd;
            serverUpdatedAt = latest.data.updatedAt;
          } catch {
            serverContent = targetNote.contentMd;
          }
        }

        enqueueConflict({
          entityType: "note",
          entityId: targetNote.id,
          title: targetNote.title || targetNote.id,
          localContent: nextContent,
          serverContent,
          expectedRevision: details.expectedRevision ?? targetNote.revision,
          serverRevision,
          serverUpdatedAt,
          onResolve: async (action: ConflictResolutionAction) => {
            if (action === "keep_local") {
              await notesApi.update(targetNote.id, {
                expectedRevision: serverRevision,
                contentMd: nextContent,
              });
            } else if (action === "save_copy") {
              await notesApi.create({
                contentMd: nextContent,
                visibility: targetNote.visibility,
              });
            }
            setEditing(false);
            await queryClient.invalidateQueries({ queryKey: ["note", targetNote.id] });
            await queryClient.invalidateQueries({ queryKey: ["notes"] });
          },
        });
        return;
      }
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setSaving(false);
    }
  };

  const handleCreateComment = async (e: FormEvent) => {
    e.preventDefault();
    if (!id || !commentText.trim() || postingComment) return;
    setPostingComment(true);
    try {
      await notesApi.createComment(id, { contentMd: commentText.trim() });
      setCommentText("");
      await queryClient.invalidateQueries({ queryKey: ["note-comments", id] });
      await queryClient.invalidateQueries({ queryKey: ["note", id] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setPostingComment(false);
    }
  };

  const handleDeleteComment = async (commentId: string) => {
    if (!id) return;
    try {
      await notesApi.deleteComment(id, commentId);
      await queryClient.invalidateQueries({ queryKey: ["note-comments", id] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  if (noteQuery.isLoading) {
    return (
      <GlassCard tier="l2" className="p-8 text-center text-[14px] text-[var(--muted-foreground)]">
        {t("common.loading")}
      </GlassCard>
    );
  }

  if (noteQuery.isError || !note) {
    return (
      <Alert variant="danger" title={t("auth.error.network")}>
        <div className="mt-2">
          <Button size="sm" variant="secondary" onClick={() => navigate("/")}>
            {t("nav.notes")}
          </Button>
        </div>
      </Alert>
    );
  }

  const comments = commentsQuery.data ?? [];
  const links = linksQuery.data?.links ?? [];
  const backlinks = linksQuery.data?.backlinks ?? [];

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Link to="/" className="inline-flex items-center gap-1.5 text-[13px] text-[var(--muted-foreground)] hover:text-[var(--foreground)]">
          <ArrowLeft className="size-4" aria-hidden="true" />
          {t("nav.notes")}
        </Link>

        <div className="flex items-center gap-2">
          <Button
            variant="secondary"
            size="sm"
            onClick={() => {
              setDraft(note.contentMd);
              setEditing((v) => !v);
            }}
          >
            <Edit3 className="size-4" aria-hidden="true" />
            {editing ? t("common.cancel") : t("common.edit")}
          </Button>
          <Button variant="secondary" size="sm" onClick={() => setShareOpen(true)}>
            <Share2 className="size-4" aria-hidden="true" />
            {t("common.share")}
          </Button>
        </div>
      </div>

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-[minmax(0,1fr)_260px] items-start">
        <div className="min-w-0 space-y-4">
          <GlassCard tier="l2" className="p-5 sm:p-6 space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2 text-[12px] text-[var(--muted-foreground)]">
              <div className="flex items-center gap-2">
                <span>{new Date(note.updatedAt).toLocaleString()}</span>
                <span>·</span>
                <span>v{note.revision}</span>
                <span>·</span>
                <span>{t(`notes.visibility.${note.visibility}`)}</span>
              </div>
              {note.tags.length > 0 && (
                <div className="flex flex-wrap gap-1">
                  {note.tags.map((tag) => (
                    <span key={tag} className="mokki-tag-chip">
                      <Hash className="size-3" aria-hidden="true" />
                      {tag}
                    </span>
                  ))}
                </div>
              )}
            </div>

            {editing ? (
              <MarkdownEditor
                value={draft}
                onChange={setDraft}
                onSave={() => void saveContent(note, draft)}
                saving={saving}
                showSaveButton
                minHeightClass="min-h-[320px]"
              />
            ) : (
              <MarkdownRenderer
                content={note.contentMd}
                onTaskToggle={(idx, nextChecked) => {
                  const nextMd = toggleMarkdownTaskAt(note.contentMd, idx, nextChecked);
                  void saveContent(note, nextMd);
                }}
              />
            )}
          </GlassCard>

          {/* Isolated Note Comments (note_comments) */}
          <GlassCard tier="l2" className="p-5 space-y-4">
            <h2 className="flex items-center gap-2 text-[15px] font-semibold">
              <MessageSquare className="size-4" aria-hidden="true" />
              {t("notes.detail.comments", { count: comments.length })}
            </h2>

            <form onSubmit={handleCreateComment} className="flex gap-2">
              <input
                type="text"
                value={commentText}
                onChange={(e) => setCommentText(e.target.value)}
                placeholder={t("notes.detail.addComment")}
                className="h-10 flex-1 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-3 text-[14px] text-[var(--foreground)] placeholder:text-[var(--muted-foreground)] focus:outline-none focus:ring-2 focus:ring-[var(--ring)]"
              />
              <Button type="submit" disabled={!commentText.trim() || postingComment}>
                <Send className="size-4" aria-hidden="true" />
              </Button>
            </form>

            {comments.length === 0 ? (
              <p className="text-[13px] text-[var(--muted-foreground)]">{t("common.empty")}</p>
            ) : (
              <ul className="space-y-2.5">
                {comments.map((comment) => (
                  <li
                    key={comment.id}
                    className="rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/70 p-3 space-y-1.5"
                  >
                    <div className="flex items-center justify-between text-[11px] text-[var(--muted-foreground)]">
                      <span>{new Date(comment.createdAt).toLocaleString()}</span>
                      <button
                        type="button"
                        aria-label={t("common.delete")}
                        onClick={() => void handleDeleteComment(comment.id)}
                        className="text-[var(--muted-foreground)] hover:text-[var(--destructive)] cursor-pointer"
                      >
                        <Trash2 className="size-3.5" aria-hidden="true" />
                      </button>
                    </div>
                    <MarkdownRenderer content={comment.contentMd} />
                  </li>
                ))}
              </ul>
            )}
          </GlassCard>
        </div>

        {/* Right Sidebar: Outline TOC & Bidirectional Links */}
        <aside className="space-y-4 lg:sticky lg:top-6">
          <GlassCard tier="l2" className="p-4 space-y-2">
            <h2 className="text-[13px] font-semibold">{t("notes.detail.outline")}</h2>
            {headings.length === 0 ? (
              <p className="text-[12px] text-[var(--muted-foreground)]">{t("notes.detail.noOutline")}</p>
            ) : (
              <ul className="space-y-1 text-[13px]">
                {headings.map((h) => (
                  <li key={`${h.id}-${h.text}`} style={{ paddingLeft: `${(h.level - 1) * 10}px` }}>
                    <a
                      href={`#${h.id}`}
                      className="block truncate text-[var(--muted-foreground)] hover:text-[var(--primary)]"
                    >
                      {h.text}
                    </a>
                  </li>
                ))}
              </ul>
            )}
          </GlassCard>

          <GlassCard tier="l2" className="p-4 space-y-3">
            <div className="space-y-1.5">
              <h2 className="flex items-center gap-1.5 text-[13px] font-semibold">
                <Link2 className="size-3.5" aria-hidden="true" />
                {t("notes.detail.links")} ({links.length})
              </h2>
              {links.length === 0 ? (
                <p className="text-[12px] text-[var(--muted-foreground)]">{t("common.empty")}</p>
              ) : (
                <ul className="space-y-1 text-[13px]">
                  {links.map((ref) => (
                    <li key={ref.noteId}>
                      <Link to={`/notes/${ref.noteId}`} className="block truncate text-[var(--primary)] hover:underline">
                        {ref.title || ref.snippet || ref.noteId}
                      </Link>
                    </li>
                  ))}
                </ul>
              )}
            </div>

            <div className="space-y-1.5 border-t border-[var(--border)] pt-3">
              <h3 className="text-[13px] font-semibold">
                {t("notes.detail.backlinks")} ({backlinks.length})
              </h3>
              {backlinks.length === 0 ? (
                <p className="text-[12px] text-[var(--muted-foreground)]">{t("common.empty")}</p>
              ) : (
                <ul className="space-y-1 text-[13px]">
                  {backlinks.map((ref) => (
                    <li key={ref.noteId}>
                      <Link to={`/notes/${ref.noteId}`} className="block truncate text-[var(--primary)] hover:underline">
                        {ref.title || ref.snippet || ref.noteId}
                      </Link>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </GlassCard>
        </aside>
      </div>

      {shareOpen && <ShareNoteDialog note={note} onClose={() => setShareOpen(false)} />}
    </div>
  );
}
