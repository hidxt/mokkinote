import { BookmarkCheck, Check, Edit3, ExternalLink, Sparkles } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import type { NiannianMomentDetail } from "@/api/niannian";
import { useT } from "@/i18n";

export interface DiaryOverlayProps {
  moment: NiannianMomentDetail;
  generating: boolean;
  streamingDiaryText: string;
  savingNote: boolean;
  onGenerateDiary: () => Promise<void>;
  onSaveDraftEdits: (title: string, content: string) => Promise<void>;
  onSaveAsPrivateNote: (idempotencyKey: string) => Promise<void>;
}

export function DiaryOverlay({
  moment,
  generating,
  streamingDiaryText,
  savingNote,
  onGenerateDiary,
  onSaveDraftEdits,
  onSaveAsPrivateNote,
}: DiaryOverlayProps) {
  const t = useT();
  const [editing, setEditing] = useState(false);
  const [titleDraft, setTitleDraft] = useState(moment.diaryTitle || moment.title || "");
  const [contentDraft, setContentDraft] = useState(moment.diaryContent || "");
  const [savingDraft, setSavingDraft] = useState(false);

  // Stable idempotency key per moment revision so repeated clicks never create duplicate MokkiNote notes
  const idempotencyKeyRef = useRef<string>(`niannian-save-${moment.id}-${moment.diaryRevision}`);
  useEffect(() => {
    idempotencyKeyRef.current = `niannian-save-${moment.id}-${moment.diaryRevision}`;
  }, [moment.id, moment.diaryRevision]);

  useEffect(() => {
    if (!editing) {
      setTitleDraft(moment.diaryTitle || moment.title || "");
      setContentDraft(moment.diaryContent || "");
    }
  }, [moment.diaryTitle, moment.title, moment.diaryContent, editing]);

  const displayedContent = generating && streamingDiaryText ? streamingDiaryText : moment.diaryContent;
  const hasDiary = Boolean(displayedContent?.trim());

  const handleSaveEdits = async () => {
    setSavingDraft(true);
    try {
      await onSaveDraftEdits(titleDraft.trim() || moment.momentDate, contentDraft);
      setEditing(false);
    } finally {
      setSavingDraft(false);
    }
  };

  return (
    <div className="nn-diary-overlay" data-testid="niannian-diary-overlay">
      <article className="nn-diary-paper">
        {editing ? (
          <div className="space-y-4 text-left">
            <input
              type="text"
              value={titleDraft}
              onChange={(e) => setTitleDraft(e.target.value)}
              className="w-full rounded-xl border border-[#d9a76a]/40 bg-black/55 px-4 py-2.5 text-center font-[var(--nn-font-serif)] text-[22px] text-[#f4efe6]"
            />
            <textarea
              rows={10}
              value={contentDraft}
              onChange={(e) => setContentDraft(e.target.value)}
              className="w-full rounded-xl border border-white/15 bg-black/55 p-4 font-[var(--nn-font-serif)] text-[15px] leading-relaxed text-[#f4efe6]"
            />
            <div className="flex justify-center gap-3">
              <button
                type="button"
                onClick={() => setEditing(false)}
                className="nn-btn-ghost"
              >
                {t("common.cancel")}
              </button>
              <button
                type="button"
                disabled={savingDraft}
                onClick={() => void handleSaveEdits()}
                className="nn-btn-ivory"
              >
                <Check className="size-4" aria-hidden="true" />
                <span>{savingDraft ? t("common.saving") : t("common.save")}</span>
              </button>
            </div>
          </div>
        ) : (
          <>
            <h1 className="nn-diary-title">
              {moment.diaryTitle || moment.title || moment.momentDate}
            </h1>
            <div className="nn-diary-meta">{moment.momentDate}</div>

            {hasDiary ? (
              <div className="nn-diary-content">{displayedContent}</div>
            ) : (
              <p className="text-[14px] text-[#a59c8e] leading-relaxed py-6">
                {generating ? t("niannian.diary.generating") : t("niannian.diary.empty")}
              </p>
            )}

            <div className="nn-diary-actions">
              <button
                type="button"
                disabled={generating}
                onClick={() => void onGenerateDiary()}
                data-testid="niannian-generate-diary-btn"
                className={hasDiary ? "nn-btn-ghost" : "nn-btn-ivory"}
              >
                <Sparkles className="size-4" aria-hidden="true" />
                <span>
                  {generating
                    ? t("niannian.diary.generating")
                    : hasDiary
                      ? t("niannian.diary.regenerate")
                      : t("niannian.diary.generate")}
                </span>
              </button>

              {hasDiary && !generating && (
                <button
                  type="button"
                  onClick={() => setEditing(true)}
                  className="nn-btn-ghost"
                >
                  <Edit3 className="size-4" aria-hidden="true" />
                  <span>{t("niannian.diary.edit")}</span>
                </button>
              )}

              {moment.savedNoteId ? (
                <div className="flex flex-wrap items-center gap-2">
                  <span className="nn-saved-badge" data-testid="niannian-saved-badge">
                    <BookmarkCheck className="size-4" aria-hidden="true" />
                    <span>{t("niannian.diary.savedBadge")}</span>
                  </span>
                  <Link
                    to={`/notes/${encodeURIComponent(moment.savedNoteId)}`}
                    className="nn-back-link text-[12px]"
                  >
                    <span>{t("niannian.diary.openNote")}</span>
                    <ExternalLink className="size-3.5" aria-hidden="true" />
                  </Link>
                </div>
              ) : (
                hasDiary &&
                !generating && (
                  <button
                    type="button"
                    disabled={savingNote}
                    onClick={() => void onSaveAsPrivateNote(idempotencyKeyRef.current)}
                    data-testid="niannian-save-note-btn"
                    className="nn-btn-ivory"
                  >
                    <BookmarkCheck className="size-4" aria-hidden="true" />
                    <span>{savingNote ? t("niannian.diary.savingNote") : t("niannian.diary.saveNote")}</span>
                  </button>
                )
              )}
            </div>
          </>
        )}
      </article>
    </div>
  );
}
