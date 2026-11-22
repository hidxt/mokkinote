import {
  Archive,
  ArchiveRestore,
  Bookmark,
  Edit3,
  Eye,
  EyeOff,
  MessageSquare,
  Share2,
  SmilePlus,
  Trash2,
} from "lucide-react";
import { useState } from "react";
import { Link } from "react-router-dom";
import type { Note } from "@/api/notes";
import { MarkdownEditor } from "@/components/editor/MarkdownEditor";
import { MarkdownRenderer } from "@/components/editor/MarkdownRenderer";
import { Button, GlassCard } from "@/components/ui";
import { useT } from "@/i18n";
import { cn } from "@/lib/cn";
import { ShareNoteDialog } from "./ShareNoteDialog";

const QUICK_EMOJIS = ["👍", "❤️", "✨", "🎉", "💡"];

export interface NoteCardProps {
  note: Note;
  knownTags?: string[];
  onUpdate: (note: Note, nextContent: string) => Promise<void>;
  onTogglePin: (note: Note) => Promise<void>;
  onToggleArchive: (note: Note) => Promise<void>;
  onDelete: (note: Note) => Promise<void>;
  onRestore?: (note: Note) => Promise<void>;
  onReaction: (note: Note, emoji: string) => Promise<void>;
  onTagClick?: (tag: string) => void;
}

export function NoteCard({
  note,
  knownTags,
  onUpdate,
  onTogglePin,
  onToggleArchive,
  onDelete,
  onRestore,
  onReaction,
  onTagClick,
}: NoteCardProps) {
  const t = useT();
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(note.contentMd);
  const [saving, setSaving] = useState(false);
  const [revealed, setRevealed] = useState(false);
  const [shareOpen, setShareOpen] = useState(false);
  const [emojiOpen, setEmojiOpen] = useState(false);

  const isBlurred = note.blurContent && !revealed;

  const handleSaveEdit = async () => {
    setSaving(true);
    try {
      await onUpdate(note, draft);
      setEditing(false);
    } finally {
      setSaving(false);
    }
  };

  const handleTaskToggle = async (taskIndex: number, nextChecked: boolean) => {
    let seen = 0;
    const updated = note.contentMd.replace(/^(\s*[-*+]\s+\[)([ xX])(\])/gm, (full, pre: string, _c: string, post: string) => {
      if (seen++ === taskIndex) {
        return `${pre}${nextChecked ? "x" : " "}${post}`;
      }
      return full;
    });
    if (updated !== note.contentMd) {
      await onUpdate(note, updated);
    }
  };

  // Group reactions by emoji
  const reactionCounts = (note.reactions ?? []).reduce<Record<string, number>>((acc, item) => {
    acc[item.emoji] = (acc[item.emoji] ?? 0) + 1;
    return acc;
  }, {});

  return (
    <>
      <GlassCard tier="l2" className="relative space-y-3" data-testid={`note-card-${note.id}`}>
        {/* Top Metadata Row */}
        <div className="flex items-center justify-between gap-2 text-[12px] text-[var(--muted-foreground)]">
          <div className="flex items-center gap-2 min-w-0">
            {note.isPinned && (
              <span className="inline-flex items-center gap-1 text-[var(--accent-warm-ink,var(--accent-warm))] font-medium">
                <Bookmark className="size-3.5 fill-current" aria-hidden="true" />
              </span>
            )}
            <Link to={`/notes/${note.id}`} className="hover:underline tabular-nums truncate">
              {new Date(note.createdAt).toLocaleString()}
            </Link>
            <span className="rounded-[var(--radius-xs)] border border-[var(--border)] px-1.5 py-0.5 text-[10px]">
              {t(`notes.visibility.${note.visibility}`)}
            </span>
          </div>

          <span className="text-[11px] tabular-nums">v{note.revision}</span>
        </div>

        {/* Body (Inline Edit vs Privacy Blur Guard vs Rendered Markdown) */}
        {editing ? (
          <div className="space-y-2">
            <MarkdownEditor
              value={draft}
              onChange={setDraft}
              onSave={() => void handleSaveEdit()}
              knownTags={knownTags}
              initialMode="source"
              saving={saving}
            />
            <div className="flex justify-end">
              <Button variant="ghost" size="sm" onClick={() => setEditing(false)}>
                {t("common.cancel")}
              </Button>
            </div>
          </div>
        ) : note.blurContent ? (
          <div
            data-testid="note-blur-guard"
            data-revealed={revealed ? "true" : "false"}
            className="mokki-blur-mask relative overflow-hidden rounded-[var(--radius-sm)]"
          >
            <div className={cn("mokki-blur-mask-content", isBlurred && "blur-[8px] select-none pointer-events-none")}>
              <MarkdownRenderer content={note.contentMd} onTaskToggle={(idx, chk) => void handleTaskToggle(idx, chk)} />
            </div>

            {isBlurred ? (
              <div className="mokki-blur-overlay absolute inset-0 flex items-center justify-center bg-[var(--card)]/40">
                <button
                  type="button"
                  onClick={() => setRevealed(true)}
                  className="mokki-blur-pill inline-flex items-center gap-1.5 rounded-[var(--radius-pill)] border border-[var(--border)] bg-[var(--popover)] px-3.5 py-2 text-[12px] font-medium text-[var(--foreground)] shadow-sm cursor-pointer"
                >
                  <Eye className="size-3.5" aria-hidden="true" />
                  <span>{t("notes.blurPrompt")}</span>
                </button>
              </div>
            ) : (
              <div className="mt-2 flex justify-end">
                <button
                  type="button"
                  onClick={() => setRevealed(false)}
                  className="inline-flex items-center gap-1 text-[11px] text-[var(--muted-foreground)] hover:text-[var(--foreground)] cursor-pointer"
                >
                  <EyeOff className="size-3" aria-hidden="true" />
                  <span>{t("notes.blurHide")}</span>
                </button>
              </div>
            )}
          </div>
        ) : (
          <MarkdownRenderer content={note.contentMd} onTaskToggle={(idx, chk) => void handleTaskToggle(idx, chk)} />
        )}

        {/* Tags */}
        {note.tags.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {note.tags.map((tag) => (
              <button
                key={tag}
                type="button"
                onClick={() => onTagClick?.(tag)}
                className="mokki-tag-chip inline-flex items-center rounded-[var(--radius-xs)] border border-[var(--border)] bg-[var(--muted)]/60 px-2 py-0.5 text-[12px] text-[var(--foreground)] hover:bg-[var(--accent)] cursor-pointer"
              >
                #{tag}
              </button>
            ))}
          </div>
        )}

        {/* Fixed-Height Footer Bar (Prevents hover layout jitter on desktop & accessible on touch) */}
        <div className="flex min-h-8 flex-wrap items-center justify-between gap-2 border-t border-[var(--glass-l2-border,var(--border))] pt-2 text-[12px] text-[var(--muted-foreground)]">
          <div className="flex flex-wrap items-center gap-1.5">
            {Object.entries(reactionCounts).map(([emoji, count]) => (
              <button
                key={emoji}
                type="button"
                onClick={() => void onReaction(note, emoji)}
                className="inline-flex items-center gap-1 rounded-[var(--radius-pill)] border border-[var(--border)] px-2 py-0.5 text-[12px] hover:bg-[var(--accent)] cursor-pointer tabular-nums"
              >
                <span>{emoji}</span>
                <span>{count}</span>
              </button>
            ))}

            <div className="relative">
              <button
                type="button"
                aria-label="Add reaction"
                onClick={() => setEmojiOpen((v) => !v)}
                className="inline-flex size-7 items-center justify-center rounded-[var(--radius-xs)] hover:bg-[var(--accent)] hover:text-[var(--foreground)] cursor-pointer"
              >
                <SmilePlus className="size-3.5" />
              </button>
              {emojiOpen && (
                <div className="glass-popover glass-surface absolute bottom-8 left-0 z-20 flex items-center gap-1 rounded-[var(--radius-pill)] p-1">
                  {QUICK_EMOJIS.map((em) => (
                    <button
                      key={em}
                      type="button"
                      onClick={() => {
                        setEmojiOpen(false);
                        void onReaction(note, em);
                      }}
                      className="inline-flex size-7 items-center justify-center rounded-full hover:bg-[var(--accent)] cursor-pointer"
                    >
                      {em}
                    </button>
                  ))}
                </div>
              )}
            </div>

            <Link
              to={`/notes/${note.id}`}
              className="inline-flex items-center gap-1 rounded-[var(--radius-xs)] px-1.5 py-1 hover:bg-[var(--accent)] hover:text-[var(--foreground)] tabular-nums"
            >
              <MessageSquare className="size-3.5" aria-hidden="true" />
              <span>{note.commentCount}</span>
            </Link>
          </div>

          <div className="flex items-center gap-1">
            {note.status === "deleted" && onRestore ? (
              <Button size="sm" variant="outline" onClick={() => void onRestore(note)}>
                {t("common.restore")}
              </Button>
            ) : (
              <>
                <button
                  type="button"
                  title={note.isPinned ? t("common.unpin") : t("common.pin")}
                  aria-label={note.isPinned ? t("common.unpin") : t("common.pin")}
                  onClick={() => void onTogglePin(note)}
                  className="inline-flex size-7 items-center justify-center rounded-[var(--radius-xs)] hover:bg-[var(--accent)] hover:text-[var(--foreground)] cursor-pointer"
                >
                  <Bookmark className={cn("size-3.5", note.isPinned && "fill-current text-[var(--accent-warm)]")} />
                </button>
                <button
                  type="button"
                  title={t("common.edit")}
                  aria-label={t("common.edit")}
                  onClick={() => {
                    setDraft(note.contentMd);
                    setEditing(true);
                  }}
                  className="inline-flex size-7 items-center justify-center rounded-[var(--radius-xs)] hover:bg-[var(--accent)] hover:text-[var(--foreground)] cursor-pointer"
                >
                  <Edit3 className="size-3.5" />
                </button>
                <button
                  type="button"
                  title={t("common.share")}
                  aria-label={t("common.share")}
                  onClick={() => setShareOpen(true)}
                  className="inline-flex size-7 items-center justify-center rounded-[var(--radius-xs)] hover:bg-[var(--accent)] hover:text-[var(--foreground)] cursor-pointer"
                >
                  <Share2 className="size-3.5" />
                </button>
                <button
                  type="button"
                  title={note.status === "archived" ? t("common.unarchive") : t("common.archive")}
                  aria-label={note.status === "archived" ? t("common.unarchive") : t("common.archive")}
                  onClick={() => void onToggleArchive(note)}
                  className="inline-flex size-7 items-center justify-center rounded-[var(--radius-xs)] hover:bg-[var(--accent)] hover:text-[var(--foreground)] cursor-pointer"
                >
                  {note.status === "archived" ? <ArchiveRestore className="size-3.5" /> : <Archive className="size-3.5" />}
                </button>
                <button
                  type="button"
                  title={t("common.delete")}
                  aria-label={t("common.delete")}
                  onClick={() => void onDelete(note)}
                  className="inline-flex size-7 items-center justify-center rounded-[var(--radius-xs)] text-[var(--destructive)] hover:bg-[var(--destructive)]/10 cursor-pointer"
                >
                  <Trash2 className="size-3.5" />
                </button>
              </>
            )}
          </div>
        </div>
      </GlassCard>

      {shareOpen && <ShareNoteDialog note={note} onClose={() => setShareOpen(false)} />}
    </>
  );
}
