import { Calendar, ChevronLeft, ChevronRight, ImagePlus, MessageCircle, Sparkles } from "lucide-react";
import { type CSSProperties, type DragEvent, useEffect, useState } from "react";
import type { NiannianMomentSummary } from "@/api/niannian";
import { useT } from "@/i18n";
import { useAuthenticatedPhotoUrl } from "./useAuthenticatedPhotoUrl";

export type NiannianGalleryView = "corridor" | "stack" | "grid";

export interface NiannianGalleryProps {
  moments: NiannianMomentSummary[];
  viewMode: NiannianGalleryView;
  filterMode: "recent" | "calendar";
  calendarDate: string;
  uploading: boolean;
  onChangeFilterMode: (mode: "recent" | "calendar") => void;
  onChangeCalendarDate: (date: string) => void;
  onSelectMoment: (moment: NiannianMomentSummary, indexLabel: string) => void;
  onUploadPhotoFile: (file: File) => void;
  onTriggerFilePicker: () => void;
  onStartJustChat: () => void;
}

function MomentThumbCard({
  moment,
  className,
  style,
  dataAttributes,
  onClick,
}: {
  moment: NiannianMomentSummary;
  className?: string;
  style?: CSSProperties;
  dataAttributes?: Record<string, string | number>;
  onClick: () => void;
}) {
  const { url } = useAuthenticatedPhotoUrl(moment.attachmentId, { thumbnail: true });

  return (
    <button
      type="button"
      onClick={onClick}
      style={style}
      className={`nn-moment-card text-left ${className ?? ""}`}
      {...dataAttributes}
    >
      {url ? (
        <img src={url} alt={moment.title || moment.momentDate} draggable={false} />
      ) : (
        <div className="flex h-full w-full items-center justify-center bg-[#0c0b0a] p-6">
          <div className="nn-stardust-ring mb-0 scale-75" />
        </div>
      )}
      <div className="nn-moment-card-vignette" />
      <div className="nn-moment-card-caption">
        <span className="truncate text-[14px] font-medium text-[#f4efe6]">
          {moment.diaryTitle || moment.title || moment.momentDate}
        </span>
        <span className="text-[11px] text-[#a59c8e] nn-tabular">{moment.momentDate}</span>
      </div>
    </button>
  );
}

function DropUploadCard({
  className,
  style,
  dataAttributes,
  uploading,
  onDropFile,
  onClick,
}: {
  className?: string;
  style?: CSSProperties;
  dataAttributes?: Record<string, string | number>;
  uploading: boolean;
  onDropFile: (file: File) => void;
  onClick: () => void;
}) {
  const t = useT();
  const [dragOver, setDragOver] = useState(false);

  const handleDragOver = (e: DragEvent<HTMLButtonElement>) => {
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
    if (!dragOver) setDragOver(true);
  };

  const handleDrop = (e: DragEvent<HTMLButtonElement>) => {
    e.preventDefault();
    setDragOver(false);
    const file = Array.from(e.dataTransfer.files).find((f) => f.type.startsWith("image/"));
    if (file) onDropFile(file);
  };

  return (
    <button
      type="button"
      data-testid="niannian-drop-card"
      data-drag-over={dragOver ? "true" : "false"}
      disabled={uploading}
      onClick={onClick}
      onDragOver={handleDragOver}
      onDragLeave={() => setDragOver(false)}
      onDrop={handleDrop}
      style={style}
      className={`nn-drop-card ${className ?? ""}`}
      {...dataAttributes}
    >
      <Sparkles className="size-6 text-[#d9a76a]" aria-hidden="true" />
      <span className="nn-drop-card-title">{t("niannian.drop.title")}</span>
      <span className="nn-drop-card-sub">
        {uploading ? t("common.loading") : t("niannian.drop.sub")}
      </span>
    </button>
  );
}

export function NiannianGallery({
  moments,
  viewMode,
  filterMode,
  calendarDate,
  uploading,
  onChangeFilterMode,
  onChangeCalendarDate,
  onSelectMoment,
  onUploadPhotoFile,
  onTriggerFilePicker,
  onStartJustChat,
}: NiannianGalleryProps) {
  const t = useT();
  // Active index in corridor/stack; index === moments.length targets the trailing DropUploadCard
  const [activeIdx, setActiveIdx] = useState(0);

  useEffect(() => {
    setActiveIdx((prev) => Math.min(prev, Math.max(0, moments.length - 1)));
  }, [moments.length]);

  useEffect(() => {
    if (viewMode !== "corridor" || moments.length === 0) return;
    const handleKey = (e: KeyboardEvent) => {
      if (e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement) return;
      if (e.key === "ArrowLeft") {
        setActiveIdx((i) => Math.max(0, i - 1));
      } else if (e.key === "ArrowRight") {
        setActiveIdx((i) => Math.min(moments.length, i + 1));
      }
    };
    window.addEventListener("keydown", handleKey);
    return () => window.removeEventListener("keydown", handleKey);
  }, [viewMode, moments.length]);

  // Empty Stage (.nn-empty-stage)
  if (moments.length === 0 && filterMode === "recent") {
    return (
      <section className="nn-empty-stage" data-testid="niannian-empty-stage">
        <div className="nn-stardust-ring" aria-hidden="true" />
        <h1 className="nn-empty-heading">{t("niannian.empty.heading")}</h1>
        <p className="nn-empty-sub">{t("niannian.empty.sub")}</p>
        <div className="nn-empty-actions">
          <button
            type="button"
            disabled={uploading}
            onClick={onTriggerFilePicker}
            className="nn-btn-ivory"
          >
            <ImagePlus className="size-4" aria-hidden="true" />
            <span>{t("niannian.empty.upload")}</span>
          </button>
          <button
            type="button"
            disabled={uploading}
            onClick={onStartJustChat}
            className="nn-btn-ghost"
          >
            <MessageCircle className="size-4" aria-hidden="true" />
            <span>{t("niannian.empty.justChat")}</span>
          </button>
        </div>
      </section>
    );
  }

  const activeMoment = moments[activeIdx] ?? null;

  return (
    <section className="nn-gallery-stage" data-testid="niannian-gallery-stage">
      {/* Recent / Calendar Filter Pill Row */}
      <div className="mb-4 flex flex-wrap items-center justify-center gap-2.5">
        <div className="nn-view-switcher" role="group" aria-label="Filter moments">
          <button
            type="button"
            aria-pressed={filterMode === "recent"}
            onClick={() => onChangeFilterMode("recent")}
            className="nn-view-btn"
          >
            {t("niannian.filter.recent")}
          </button>
          <button
            type="button"
            aria-pressed={filterMode === "calendar"}
            onClick={() => onChangeFilterMode("calendar")}
            className="nn-view-btn"
          >
            <Calendar className="size-3.5" aria-hidden="true" />
            {t("niannian.filter.calendar")}
          </button>
        </div>

        {filterMode === "calendar" && (
          <input
            type="date"
            value={calendarDate}
            onChange={(e) => onChangeCalendarDate(e.target.value)}
            aria-label={t("niannian.filter.calendar")}
            className="h-8 rounded-full border border-white/15 bg-black/40 px-3 text-[12px] text-[#f4efe6] nn-tabular"
          />
        )}
      </div>

      {moments.length === 0 ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-4 py-12 text-center">
          <p className="text-[14px] text-[#a59c8e]">{t("common.empty")}</p>
          <DropUploadCard
            className="w-60 aspect-[4/5]"
            uploading={uploading}
            onDropFile={onUploadPhotoFile}
            onClick={onTriggerFilePicker}
          />
        </div>
      ) : viewMode === "corridor" ? (
        /* 1. Corridor: 3D CoverFlow perspective gallery */
        <div className="relative flex flex-col items-center">
          <div className="nn-gallery-corridor" data-testid="niannian-view-corridor">
            {moments.map((moment, idx) => {
              const offset = idx - activeIdx;
              if (Math.abs(offset) > 2) return null;
              return (
                <MomentThumbCard
                  key={moment.id}
                  moment={moment}
                  className="nn-corridor-item"
                  dataAttributes={{ "data-offset": offset }}
                  onClick={() => {
                    if (offset === 0) {
                      onSelectMoment(moment, `${idx + 1} / ${moments.length}`);
                    } else {
                      setActiveIdx(idx);
                    }
                  }}
                />
              );
            })}

            {Math.abs(moments.length - activeIdx) <= 2 && (
              <DropUploadCard
                className="nn-corridor-item"
                dataAttributes={{ "data-offset": moments.length - activeIdx }}
                uploading={uploading}
                onDropFile={onUploadPhotoFile}
                onClick={() => {
                  if (activeIdx === moments.length) {
                    onTriggerFilePicker();
                  } else {
                    setActiveIdx(moments.length);
                  }
                }}
              />
            )}
          </div>

          {/* Bottom Caption, Navigation Arrows & Page Counter */}
          <div className="mt-5 flex flex-wrap items-center justify-center gap-4 text-center">
            <button
              type="button"
              disabled={activeIdx <= 0}
              onClick={() => setActiveIdx((i) => Math.max(0, i - 1))}
              aria-label="Previous moment"
              className="nn-back-link px-2.5 disabled:opacity-30"
            >
              <ChevronLeft className="size-4" aria-hidden="true" />
            </button>

            <div className="min-w-[200px] space-y-0.5">
              <div className="text-[15px] font-medium text-[#f4efe6]">
                {activeMoment ? activeMoment.diaryTitle || activeMoment.title || activeMoment.momentDate : t("niannian.drop.title")}
              </div>
              <div className="text-[12px] text-[#a59c8e] nn-tabular">
                {activeMoment
                  ? `${activeMoment.momentDate} · ${activeIdx + 1} / ${moments.length}`
                  : t("niannian.drop.sub")}
              </div>
            </div>

            <button
              type="button"
              disabled={activeIdx >= moments.length}
              onClick={() => setActiveIdx((i) => Math.min(moments.length, i + 1))}
              aria-label="Next moment"
              className="nn-back-link px-2.5 disabled:opacity-30"
            >
              <ChevronRight className="size-4" aria-hidden="true" />
            </button>

            <button
              type="button"
              onClick={onTriggerFilePicker}
              className="nn-upload-pill text-[12px]"
            >
              <ImagePlus className="size-3.5" aria-hidden="true" />
              <span>{t("niannian.uploadAnother")}</span>
            </button>
          </div>
        </div>
      ) : viewMode === "stack" ? (
        /* 2. Stack: Diagonal Depth Cascade */
        <div className="nn-gallery-stack" data-testid="niannian-view-stack">
          {moments.map((moment, idx) => (
            <MomentThumbCard
              key={moment.id}
              moment={moment}
              className="nn-stack-item"
              style={{ "--nn-stack-idx": idx } as CSSProperties}
              dataAttributes={{ "data-active": idx === activeIdx ? "true" : "false" }}
              onClick={() => {
                setActiveIdx(idx);
                onSelectMoment(moment, `${idx + 1} / ${moments.length}`);
              }}
            />
          ))}
          <DropUploadCard
            className="nn-stack-item"
            style={{ "--nn-stack-idx": moments.length } as CSSProperties}
            uploading={uploading}
            onDropFile={onUploadPhotoFile}
            onClick={onTriggerFilePicker}
          />
        </div>
      ) : (
        /* 3. Grid: Responsive Photo Album */
        <div className="nn-gallery-grid" data-testid="niannian-view-grid">
          <DropUploadCard
            className="nn-grid-item"
            uploading={uploading}
            onDropFile={onUploadPhotoFile}
            onClick={onTriggerFilePicker}
          />
          {moments.map((moment, idx) => (
            <MomentThumbCard
              key={moment.id}
              moment={moment}
              className="nn-grid-item"
              onClick={() => onSelectMoment(moment, `${idx + 1} / ${moments.length}`)}
            />
          ))}
        </div>
      )}
    </section>
  );
}
