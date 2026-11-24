import { BookOpen, CheckCircle2, Lock, Sparkles, X } from "lucide-react";
import type { NiannianMomentSummary } from "@/api/niannian";
import { useT } from "@/i18n";
import { useAuthenticatedPhotoUrl } from "./useAuthenticatedPhotoUrl";

export interface MomentDetailModalProps {
  moment: NiannianMomentSummary;
  indexLabel: string;
  onEnterDay: (momentId: string) => void;
  onClose: () => void;
}

export function MomentDetailModal({
  moment,
  indexLabel,
  onEnterDay,
  onClose,
}: MomentDetailModalProps) {
  const t = useT();
  const { url: photoUrl } = useAuthenticatedPhotoUrl(moment.attachmentId);

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={moment.title || moment.momentDate}
      data-testid="niannian-detail-modal"
      className="nn-modal-backdrop"
      onClick={onClose}
    >
      <div className="nn-detail-modal" onClick={(e) => e.stopPropagation()}>
        {/* Left Media Panel */}
        <div className="nn-detail-media">
          {photoUrl ? (
            <img src={photoUrl} alt={moment.title || moment.momentDate} />
          ) : (
            <div className="flex h-full min-h-[260px] flex-col items-center justify-center gap-3 p-6">
              <div className="nn-stardust-ring mb-0" />
            </div>
          )}

          <div className="nn-detail-badge flex items-center gap-2">
            <span>{indexLabel}</span>
            <span>·</span>
            {moment.status === "saved" ? (
              <span className="inline-flex items-center gap-1 text-[#a9d9b1]">
                <CheckCircle2 className="size-3" aria-hidden="true" />
                {t("niannian.detail.saved")}
              </span>
            ) : moment.status === "diary_ready" ? (
              <span className="inline-flex items-center gap-1 text-[#e7bc82]">
                <BookOpen className="size-3" aria-hidden="true" />
                {t("niannian.detail.hasDiary")}
              </span>
            ) : (
              <span className="inline-flex items-center gap-1">
                <Lock className="size-3" aria-hidden="true" />
                {t("niannian.detail.private")}
              </span>
            )}
          </div>
        </div>

        {/* Right Text & CTA Panel */}
        <div className="nn-detail-body">
          <div className="space-y-3">
            <div className="flex items-start justify-between gap-3">
              <div className="space-y-1 min-w-0">
                <h2 className="nn-detail-title">{moment.diaryTitle || moment.title || moment.momentDate}</h2>
                <div className="nn-detail-date">{moment.momentDate}</div>
              </div>
              <button
                type="button"
                onClick={onClose}
                aria-label={t("common.close")}
                className="nn-back-link px-2.5 shrink-0"
              >
                <X className="size-4" aria-hidden="true" />
              </button>
            </div>

            {moment.lastMessageExcerpt && (
              <div className="nn-bubble-ai max-w-full text-[13px]">
                {moment.lastMessageExcerpt}
              </div>
            )}

            {moment.diaryExcerpt ? (
              <p className="text-[14px] leading-relaxed text-[#f4efe6]/85 whitespace-pre-wrap">
                {moment.diaryExcerpt}
              </p>
            ) : (
              !moment.lastMessageExcerpt && (
                <p className="text-[13px] text-[#a59c8e]">{t("niannian.detail.noMessages")}</p>
              )
            )}
          </div>

          <div className="flex items-center justify-between gap-3 pt-3 border-t border-white/10">
            <span className="text-[12px] text-[#a59c8e] nn-tabular">
              {moment.messageCount} messages
            </span>
            <button
              type="button"
              data-testid="niannian-view-day-btn"
              onClick={() => onEnterDay(moment.id)}
              className="nn-btn-ivory"
            >
              <Sparkles className="size-4" aria-hidden="true" />
              <span>{t("niannian.detail.viewDay")}</span>
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
