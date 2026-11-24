import { BookOpen, Sparkles } from "lucide-react";
import { useEffect, useRef } from "react";
import type {
  NiannianInputMode,
  NiannianMomentDetail,
  NiannianParticleDensity,
} from "@/api/niannian";
import { useT } from "@/i18n";
import { DiaryOverlay } from "./DiaryOverlay";
import { PhotoParticleCanvas } from "./PhotoParticleCanvas";
import { useAuthenticatedPhotoUrl } from "./useAuthenticatedPhotoUrl";
import { VoiceWaveformComposer } from "./VoiceWaveformComposer";

export interface ParticleChatStageProps {
  moment: NiannianMomentDetail;
  mode: "chat" | "diary";
  density: NiannianParticleDensity;
  aiConfigured: boolean;
  sttConfigured: boolean;
  streamingReply: string;
  sendingMessage: boolean;
  recentMemoryCount: number;
  generatingDiary: boolean;
  streamingDiaryText: string;
  savingNote: boolean;
  onSendMessage: (content: string, inputMode: NiannianInputMode) => Promise<void>;
  onSwitchToDiaryAndGenerate: () => Promise<void>;
  onGenerateDiary: () => Promise<void>;
  onSaveDiaryEdits: (title: string, content: string) => Promise<void>;
  onSaveDiaryAsNote: (idempotencyKey: string) => Promise<void>;
}

export function ParticleChatStage({
  moment,
  mode,
  density,
  aiConfigured,
  sttConfigured,
  streamingReply,
  sendingMessage,
  recentMemoryCount,
  generatingDiary,
  streamingDiaryText,
  savingNote,
  onSendMessage,
  onSwitchToDiaryAndGenerate,
  onGenerateDiary,
  onSaveDiaryEdits,
  onSaveDiaryAsNote,
}: ParticleChatStageProps) {
  const t = useT();
  const { url: photoUrl } = useAuthenticatedPhotoUrl(moment.attachmentId);
  const streamEndRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    streamEndRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [moment.messages.length, streamingReply]);

  return (
    <section className="nn-particle-stage" data-testid="niannian-particle-stage">
      {/* Full-bleed 3D Photo Particle Stardust Canvas */}
      <PhotoParticleCanvas
        photoUrl={photoUrl}
        density={density}
        diaryMode={mode === "diary"}
      />

      {mode === "chat" ? (
        <div className="nn-chat-overlay">
          {!aiConfigured && (
            <div className="pointer-events-auto rounded-full border border-[#d9a76a]/30 bg-black/65 px-3.5 py-1 text-[12px] text-[#e7bc82]">
              {t("niannian.chat.aiNotConfigured")}
            </div>
          )}

          {recentMemoryCount > 0 && (
            <div className="pointer-events-auto inline-flex items-center gap-1.5 rounded-full border border-[#d9a76a]/40 bg-[#d9a76a]/15 px-3.5 py-1 text-[12px] text-[#e7bc82]">
              <Sparkles className="size-3.5" aria-hidden="true" />
              <span>{t("niannian.chat.memoryExtracted", { count: recentMemoryCount })}</span>
            </div>
          )}

          {/* Lightweight translucent chat bubbles — leaves center 3D particles unobstructed */}
          <div className="nn-chat-stream" data-testid="niannian-chat-stream">
            {moment.messages.map((msg) => (
              <div
                key={msg.id}
                className={msg.role === "assistant" ? "nn-bubble-ai" : "nn-bubble-user"}
              >
                {msg.content}
              </div>
            ))}

            {streamingReply && (
              <div className="nn-bubble-ai" data-testid="niannian-streaming-bubble">
                {streamingReply}
              </div>
            )}
            <div ref={streamEndRef} />
          </div>

          {/* Quick "Compose Diary" Pill + Plan-A Voice Waveform / Typing Composer */}
          <div className="pointer-events-auto flex flex-wrap items-center justify-center gap-2">
            <button
              type="button"
              onClick={() => void onSwitchToDiaryAndGenerate()}
              disabled={generatingDiary}
              className="nn-upload-pill text-[12px]"
            >
              <BookOpen className="size-3.5" aria-hidden="true" />
              <span>{t("niannian.diary.generate")}</span>
            </button>
          </div>

          <VoiceWaveformComposer
            sttConfigured={sttConfigured}
            disabled={sendingMessage}
            onSendMessage={onSendMessage}
          />
        </div>
      ) : (
        <DiaryOverlay
          moment={moment}
          generating={generatingDiary}
          streamingDiaryText={streamingDiaryText}
          savingNote={savingNote}
          onGenerateDiary={onGenerateDiary}
          onSaveDraftEdits={onSaveDiaryEdits}
          onSaveAsPrivateNote={onSaveDiaryAsNote}
        />
      )}
    </section>
  );
}
