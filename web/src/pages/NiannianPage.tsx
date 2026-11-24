import "@/styles/niannian.css";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  Brain,
  Grid3x3,
  ImagePlus,
  Layers,
  Rows3,
  Settings,
  SlidersHorizontal,
  Sparkles,
} from "lucide-react";
import { type ChangeEvent, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { attachmentsApi } from "@/api/attachments";
import {
  niannianApi,
  type NiannianInputMode,
  type NiannianMomentSummary,
  type NiannianParticleDensity,
} from "@/api/niannian";
import { MemoryModal } from "@/components/niannian/MemoryModal";
import { MomentDetailModal } from "@/components/niannian/MomentDetailModal";
import { NiannianGallery, type NiannianGalleryView } from "@/components/niannian/NiannianGallery";
import { ParticleChatStage } from "@/components/niannian/ParticleChatStage";
import { toast } from "@/components/ui";
import { useT } from "@/i18n";
import { useAuthStore } from "@/stores/authStore";

function todayDateString(): string {
  const now = new Date();
  const y = now.getFullYear();
  const m = String(now.getMonth() + 1).padStart(2, "0");
  const d = String(now.getDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

export function NiannianPage() {
  const { momentId } = useParams<{ momentId?: string }>();
  const navigate = useNavigate();
  const t = useT();
  const queryClient = useQueryClient();
  const user = useAuthStore((s) => s.user);

  const [galleryView, setGalleryView] = useState<NiannianGalleryView>("corridor");
  const [filterMode, setFilterMode] = useState<"recent" | "calendar">("recent");
  const [calendarDate, setCalendarDate] = useState<string>(todayDateString);
  const [stageMode, setStageMode] = useState<"chat" | "diary">("chat");
  const [detailTarget, setDetailTarget] = useState<{ moment: NiannianMomentSummary; indexLabel: string } | null>(null);
  const [memoryModalOpen, setMemoryModalOpen] = useState(false);
  const [avatarMenuOpen, setAvatarMenuOpen] = useState(false);

  const [uploading, setUploading] = useState(false);
  const [sendingMessage, setSendingMessage] = useState(false);
  const [streamingReply, setStreamingReply] = useState("");
  const [recentMemoryCount, setRecentMemoryCount] = useState(0);
  const [generatingDiary, setGeneratingDiary] = useState(false);
  const [streamingDiaryText, setStreamingDiaryText] = useState("");
  const [savingNote, setSavingNote] = useState(false);

  const fileInputRef = useRef<HTMLInputElement>(null);

  const settingsQuery = useQuery({
    queryKey: ["niannian-settings"],
    queryFn: ({ signal }) => niannianApi.getSettings(signal).then((r) => r.data),
  });

  const momentsQuery = useQuery({
    queryKey: ["niannian-moments", filterMode, filterMode === "calendar" ? calendarDate : ""],
    enabled: !momentId,
    queryFn: ({ signal }) =>
      niannianApi
        .listMoments(
          {
            view: filterMode,
            date: filterMode === "calendar" ? calendarDate : undefined,
            limit: 60,
          },
          signal,
        )
        .then((r) => r.data.items),
  });

  const activeMomentQuery = useQuery({
    queryKey: ["niannian-moment", momentId],
    enabled: Boolean(momentId),
    queryFn: ({ signal }) => niannianApi.getMoment(momentId!, signal).then((r) => r.data),
  });

  const settings = settingsQuery.data;
  const density: NiannianParticleDensity = settings?.particleDensity ?? "medium";
  const aiConfigured = settings?.aiConfigured ?? false;
  const sttConfigured = settings?.sttConfigured ?? false;

  const handleUploadPhotoFile = async (file: File) => {
    if (uploading) return;
    setUploading(true);
    try {
      const uploaded = await attachmentsApi.upload(file);
      const created = await niannianApi.createMoment({
        attachmentId: uploaded.data.id,
        momentDate: todayDateString(),
        triggerPhotoGreeting: true,
      });
      await queryClient.invalidateQueries({ queryKey: ["niannian-moments"] });
      setStageMode("chat");
      navigate(`/niannian/${created.data.id}`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setUploading(false);
      if (fileInputRef.current) fileInputRef.current.value = "";
    }
  };

  const handleFileInputChange = (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (file) {
      void handleUploadPhotoFile(file);
    }
  };

  const handleStartJustChat = async () => {
    if (uploading) return;
    setUploading(true);
    try {
      const created = await niannianApi.createMoment({
        attachmentId: null,
        momentDate: todayDateString(),
        triggerPhotoGreeting: false,
      });
      await queryClient.invalidateQueries({ queryKey: ["niannian-moments"] });
      setStageMode("chat");
      navigate(`/niannian/${created.data.id}`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setUploading(false);
    }
  };

  const handleSendMessage = async (content: string, inputMode: NiannianInputMode) => {
    if (!momentId || sendingMessage) return;
    setSendingMessage(true);
    setStreamingReply("");
    setRecentMemoryCount(0);
    try {
      await niannianApi.chatStream(
        momentId,
        {
          content,
          inputMode,
          clientMessageId: crypto.randomUUID(),
        },
        {
          onDelta: (chunk) => setStreamingReply((prev) => prev + chunk),
          onMemoryExtracted: (mems) => {
            if (mems.length > 0) {
              setRecentMemoryCount((c) => c + mems.length);
              void queryClient.invalidateQueries({ queryKey: ["niannian-memories"] });
            }
          },
        },
      );
      setStreamingReply("");
      await queryClient.invalidateQueries({ queryKey: ["niannian-moment", momentId] });
      await queryClient.invalidateQueries({ queryKey: ["niannian-moments"] });
    } catch (err) {
      setStreamingReply("");
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setSendingMessage(false);
    }
  };

  const handleGenerateDiary = async () => {
    if (!momentId || generatingDiary) return;
    setGeneratingDiary(true);
    setStreamingDiaryText("");
    try {
      await niannianApi.generateDiaryStream(
        momentId,
        { stream: true },
        {
          onDelta: (chunk) => setStreamingDiaryText((prev) => prev + chunk),
        },
      );
      setStreamingDiaryText("");
      await queryClient.invalidateQueries({ queryKey: ["niannian-moment", momentId] });
      await queryClient.invalidateQueries({ queryKey: ["niannian-moments"] });
    } catch (err) {
      setStreamingDiaryText("");
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setGeneratingDiary(false);
    }
  };

  const handleSwitchToDiaryAndGenerate = async () => {
    setStageMode("diary");
    const active = activeMomentQuery.data;
    if (active && !active.diaryContent?.trim()) {
      await handleGenerateDiary();
    }
  };

  const handleSaveDiaryEdits = async (diaryTitle: string, diaryContent: string) => {
    const active = activeMomentQuery.data;
    if (!momentId || !active) return;
    try {
      await niannianApi.updateMoment(momentId, {
        expectedRevision: active.revision,
        diaryTitle,
        diaryContent,
      });
      await queryClient.invalidateQueries({ queryKey: ["niannian-moment", momentId] });
      await queryClient.invalidateQueries({ queryKey: ["niannian-moments"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleSaveDiaryAsNote = async (idempotencyKey: string) => {
    if (!momentId || savingNote) return;
    setSavingNote(true);
    try {
      await niannianApi.saveDiaryAsNote(momentId, idempotencyKey);
      toast.success(t("niannian.diary.savedBadge"));
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["niannian-moment", momentId] }),
        queryClient.invalidateQueries({ queryKey: ["niannian-moments"] }),
        queryClient.invalidateQueries({ queryKey: ["notes"] }),
      ]);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setSavingNote(false);
    }
  };

  const handleChangeDensity = async (nextDensity: NiannianParticleDensity) => {
    try {
      await niannianApi.updateSettings({ particleDensity: nextDensity });
      await queryClient.invalidateQueries({ queryKey: ["niannian-settings"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  return (
    <div className="niannian-theater" data-testid="niannian-theater">
      {/* Hidden Photo Upload Input */}
      <input
        ref={fileInputRef}
        type="file"
        accept="image/*"
        className="hidden"
        onChange={handleFileInputChange}
      />

      {/* Theater Top Navigation Bar */}
      <header className="nn-topbar">
        <div className="nn-topbar-left">
          {momentId ? (
            <button
              type="button"
              onClick={() => navigate("/niannian")}
              className="nn-back-link"
            >
              <ArrowLeft className="size-3.5" aria-hidden="true" />
              <span>{t("niannian.backToGallery")}</span>
            </button>
          ) : (
            <Link to="/" className="nn-back-link">
              <ArrowLeft className="size-3.5" aria-hidden="true" />
              <span>{t("niannian.backToMokki")}</span>
            </Link>
          )}
          <span className="nn-brand-title">
            {settings?.companionName ? `${t("niannian.title")} · ${settings.companionName}` : t("niannian.title")}
          </span>
        </div>

        {/* Center Capsule: Chat / Diary Switcher (visible inside a Moment) */}
        <div className="flex justify-center">
          {momentId ? (
            <div className="nn-mode-tabs" role="group" aria-label="Moment mode">
              <button
                type="button"
                aria-pressed={stageMode === "chat"}
                onClick={() => setStageMode("chat")}
                className="nn-mode-tab"
              >
                {t("niannian.mode.chat")}
              </button>
              <button
                type="button"
                aria-pressed={stageMode === "diary"}
                onClick={() => setStageMode("diary")}
                className="nn-mode-tab"
              >
                {t("niannian.mode.diary")}
              </button>
            </div>
          ) : (
            <div />
          )}
        </div>

        {/* Right Controls: 3-View Switcher + Upload + Avatar Menu */}
        <div className="nn-topbar-right relative">
          {!momentId && (
            <div className="nn-view-switcher" role="group" aria-label="Gallery view">
              <button
                type="button"
                aria-pressed={galleryView === "corridor"}
                onClick={() => setGalleryView("corridor")}
                className="nn-view-btn"
              >
                <Rows3 className="size-3.5" aria-hidden="true" />
                <span>{t("niannian.view.corridor")}</span>
              </button>
              <button
                type="button"
                aria-pressed={galleryView === "stack"}
                onClick={() => setGalleryView("stack")}
                className="nn-view-btn"
              >
                <Layers className="size-3.5" aria-hidden="true" />
                <span>{t("niannian.view.stack")}</span>
              </button>
              <button
                type="button"
                aria-pressed={galleryView === "grid"}
                onClick={() => setGalleryView("grid")}
                className="nn-view-btn"
              >
                <Grid3x3 className="size-3.5" aria-hidden="true" />
                <span>{t("niannian.view.grid")}</span>
              </button>
            </div>
          )}

          <button
            type="button"
            disabled={uploading}
            onClick={() => fileInputRef.current?.click()}
            className="nn-upload-pill"
          >
            <ImagePlus className="size-3.5" aria-hidden="true" />
            <span className="hidden sm:inline">{t("niannian.upload")}</span>
          </button>

          <button
            type="button"
            data-testid="niannian-avatar-btn"
            onClick={() => setAvatarMenuOpen((v) => !v)}
            className="nn-avatar-btn"
            aria-expanded={avatarMenuOpen}
          >
            <span className="inline-flex size-6 items-center justify-center rounded-full bg-[#d9a76a]/25 text-[11px] font-semibold text-[#e7bc82]">
              <Sparkles className="size-3.5" aria-hidden="true" />
            </span>
            <span className="hidden md:inline max-w-[90px] truncate">
              {user?.displayName || user?.username || "Me"}
            </span>
          </button>

          {avatarMenuOpen && (
            <div className="nn-avatar-menu absolute right-0 top-11 z-40 w-60 space-y-1 text-[13px]">
              <button
                type="button"
                data-testid="niannian-open-memory-btn"
                onClick={() => {
                  setAvatarMenuOpen(false);
                  setMemoryModalOpen(true);
                }}
                className="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-left hover:bg-white/10 cursor-pointer"
              >
                <Brain className="size-4 text-[#d9a76a]" aria-hidden="true" />
                <span>{t("niannian.memory.menu")}</span>
              </button>

              <div className="border-t border-white/10 px-3 py-2 space-y-1.5">
                <div className="flex items-center gap-1.5 text-[11px] text-[#a59c8e]">
                  <SlidersHorizontal className="size-3" aria-hidden="true" />
                  <span>{t("niannian.particle.density")}</span>
                </div>
                <div className="grid grid-cols-3 gap-1">
                  {(["low", "medium", "high"] as const).map((level) => (
                    <button
                      key={level}
                      type="button"
                      onClick={() => void handleChangeDensity(level)}
                      className={`rounded-md px-1.5 py-1 text-[11px] cursor-pointer ${
                        density === level
                          ? "bg-[#d9a76a]/25 text-[#e7bc82] border border-[#d9a76a]/40"
                          : "bg-white/5 text-[#a59c8e] hover:bg-white/10"
                      }`}
                    >
                      {level}
                    </button>
                  ))}
                </div>
              </div>

              {user?.role === "ADMIN" && (
                <Link
                  to="/settings"
                  onClick={() => setAvatarMenuOpen(false)}
                  className="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-left text-[#a59c8e] hover:bg-white/10 hover:text-[#f4efe6]"
                >
                  <Settings className="size-4" aria-hidden="true" />
                  <span>{t("niannian.menu.aiSettings")}</span>
                </Link>
              )}
            </div>
          )}
        </div>
      </header>

      {/* Main Content: Either Fullscreen 3D Particle Theater OR 3-View Memory Gallery */}
      {momentId ? (
        activeMomentQuery.isLoading ? (
          <div className="flex flex-1 items-center justify-center text-[14px] text-[#a59c8e]">
            {t("common.loading")}
          </div>
        ) : activeMomentQuery.data ? (
          <ParticleChatStage
            moment={activeMomentQuery.data}
            mode={stageMode}
            density={density}
            aiConfigured={aiConfigured}
            sttConfigured={sttConfigured}
            streamingReply={streamingReply}
            sendingMessage={sendingMessage}
            recentMemoryCount={recentMemoryCount}
            generatingDiary={generatingDiary}
            streamingDiaryText={streamingDiaryText}
            savingNote={savingNote}
            onSendMessage={handleSendMessage}
            onSwitchToDiaryAndGenerate={handleSwitchToDiaryAndGenerate}
            onGenerateDiary={handleGenerateDiary}
            onSaveDiaryEdits={handleSaveDiaryEdits}
            onSaveDiaryAsNote={handleSaveDiaryAsNote}
          />
        ) : (
          <div className="flex flex-1 flex-col items-center justify-center gap-3 text-[14px] text-[#a59c8e]">
            <span>{t("common.empty")}</span>
            <button type="button" onClick={() => navigate("/niannian")} className="nn-btn-ghost">
              {t("niannian.backToGallery")}
            </button>
          </div>
        )
      ) : (
        <NiannianGallery
          moments={momentsQuery.data ?? []}
          viewMode={galleryView}
          filterMode={filterMode}
          calendarDate={calendarDate}
          uploading={uploading}
          onChangeFilterMode={setFilterMode}
          onChangeCalendarDate={setCalendarDate}
          onSelectMoment={(moment, indexLabel) => setDetailTarget({ moment, indexLabel })}
          onUploadPhotoFile={(file) => void handleUploadPhotoFile(file)}
          onTriggerFilePicker={() => fileInputRef.current?.click()}
          onStartJustChat={() => void handleStartJustChat()}
        />
      )}

      {/* Centered Frosted Detail Card Modal */}
      {detailTarget && (
        <MomentDetailModal
          moment={detailTarget.moment}
          indexLabel={detailTarget.indexLabel}
          onEnterDay={(id) => {
            setDetailTarget(null);
            setStageMode("chat");
            navigate(`/niannian/${id}`);
          }}
          onClose={() => setDetailTarget(null)}
        />
      )}

      {/* "What Niannian Remembers" Traceable Long-Term Memory Modal */}
      {memoryModalOpen && (
        <MemoryModal
          onVisitMoment={(targetId) => {
            setStageMode("chat");
            navigate(`/niannian/${targetId}`);
          }}
          onClose={() => setMemoryModalOpen(false)}
        />
      )}
    </div>
  );
}
