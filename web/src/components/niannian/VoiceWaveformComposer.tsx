import { Keyboard, Mic, Send, Square } from "lucide-react";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { ApiError } from "@/api/client";
import { niannianApi, type NiannianInputMode } from "@/api/niannian";
import { useT } from "@/i18n";

export interface VoiceWaveformComposerProps {
  sttConfigured: boolean;
  disabled?: boolean;
  onSendMessage: (content: string, inputMode: NiannianInputMode) => Promise<void> | void;
}

interface SpeechRecognitionAlternativeLike {
  transcript: string;
}

interface SpeechRecognitionResultLike {
  isFinal: boolean;
  0: SpeechRecognitionAlternativeLike;
}

interface SpeechRecognitionEventLike {
  results: ArrayLike<SpeechRecognitionResultLike>;
}

interface SpeechRecognitionLike {
  lang: string;
  continuous: boolean;
  interimResults: boolean;
  onresult: ((ev: SpeechRecognitionEventLike) => void) | null;
  onerror: ((ev: { error?: string }) => void) | null;
  onend: (() => void) | null;
  start: () => void;
  stop: () => void;
}

type SpeechRecognitionCtor = new () => SpeechRecognitionLike;

function getBrowserSpeechRecognitionCtor(): SpeechRecognitionCtor | null {
  if (typeof window === "undefined") return null;
  const w = window as unknown as {
    SpeechRecognition?: SpeechRecognitionCtor;
    webkitSpeechRecognition?: SpeechRecognitionCtor;
  };
  return w.SpeechRecognition ?? w.webkitSpeechRecognition ?? null;
}

export function VoiceWaveformComposer({
  sttConfigured,
  disabled = false,
  onSendMessage,
}: VoiceWaveformComposerProps) {
  const t = useT();
  const [composerMode, setComposerMode] = useState<"voice" | "typing">("voice");
  const [recording, setRecording] = useState(false);
  const [transcribing, setTranscribing] = useState(false);
  const [textDraft, setTextDraft] = useState("");
  const [liveTranscript, setLiveTranscript] = useState("");
  const [statusNotice, setStatusNotice] = useState<string | null>(null);

  const canvasRef = useRef<HTMLCanvasElement>(null);
  const recorderRef = useRef<MediaRecorder | null>(null);
  const chunksRef = useRef<Blob[]>([]);
  const streamRef = useRef<MediaStream | null>(null);
  const audioCtxRef = useRef<AudioContext | null>(null);
  const rafRef = useRef<number>(0);
  const recognitionRef = useRef<SpeechRecognitionLike | null>(null);

  const stopAudioVisualizer = () => {
    if (rafRef.current) {
      cancelAnimationFrame(rafRef.current);
      rafRef.current = 0;
    }
    streamRef.current?.getTracks().forEach((tr) => tr.stop());
    streamRef.current = null;
    if (audioCtxRef.current) {
      void audioCtxRef.current.close().catch(() => {});
      audioCtxRef.current = null;
    }
  };

  useEffect(() => {
    return () => {
      stopAudioVisualizer();
      try {
        recognitionRef.current?.stop();
      } catch {
        // Ignore stop errors
      }
    };
  }, []);

  const startWaveformVisualizer = (stream: MediaStream) => {
    const AudioCtx = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    const canvas = canvasRef.current;
    if (!AudioCtx || !canvas) return;

    try {
      const ctx = new AudioCtx();
      audioCtxRef.current = ctx;
      const source = ctx.createMediaStreamSource(stream);
      const analyser = ctx.createAnalyser();
      analyser.fftSize = 128;
      source.connect(analyser);

      const data = new Uint8Array(analyser.frequencyBinCount);
      const draw = () => {
        rafRef.current = requestAnimationFrame(draw);
        const c2d = canvas.getContext("2d");
        if (!c2d) return;
        analyser.getByteTimeDomainData(data);

        const { width, height } = canvas;
        c2d.clearRect(0, 0, width, height);
        c2d.beginPath();
        c2d.lineWidth = 2;
        c2d.strokeStyle = "#e7bc82";
        const sliceW = width / Math.max(1, data.length - 1);

        for (let i = 0; i < data.length; i++) {
          const v = (data[i]! - 128) / 128;
          const x = i * sliceW;
          const y = height / 2 + v * (height * 0.42);
          if (i === 0) {
            c2d.moveTo(x, y);
          } else {
            c2d.lineTo(x, y);
          }
        }
        c2d.stroke();
      };
      draw();
    } catch {
      // Fall back silently to CSS .nn-voice-wave bars
    }
  };

  const startBrowserSpeechFallback = (showFallbackNotice: boolean) => {
    const SpeechCtor = getBrowserSpeechRecognitionCtor();
    if (!SpeechCtor) {
      setStatusNotice(t("niannian.chat.voiceUnsupported"));
      setComposerMode("typing");
      setRecording(false);
      return;
    }

    if (showFallbackNotice) {
      setStatusNotice(t("niannian.chat.fallbackWebSpeech"));
    }

    const recognition = new SpeechCtor();
    recognition.lang = document.documentElement.lang || "zh-CN";
    recognition.continuous = true;
    recognition.interimResults = true;
    let finalBuffer = "";

    recognition.onresult = (ev) => {
      let combined = "";
      for (let i = 0; i < ev.results.length; i++) {
        const res = ev.results[i];
        if (res?.[0]?.transcript) {
          combined += res[0].transcript;
        }
      }
      finalBuffer = combined.trim();
      setLiveTranscript(finalBuffer);
    };

    recognition.onerror = () => {
      setRecording(false);
      setStatusNotice(t("niannian.chat.voiceUnsupported"));
      setComposerMode("typing");
    };

    recognition.onend = () => {
      setRecording(false);
      recognitionRef.current = null;
      const text = finalBuffer.trim();
      setLiveTranscript("");
      if (text) {
        void onSendMessage(text, "voice");
      }
    };

    recognitionRef.current = recognition;
    setRecording(true);
    recognition.start();
  };

  const handleToggleVoice = async () => {
    if (disabled || transcribing) return;

    // Stop active recording
    if (recording) {
      if (recognitionRef.current) {
        recognitionRef.current.stop();
        return;
      }
      if (recorderRef.current && recorderRef.current.state !== "inactive") {
        recorderRef.current.stop();
      }
      setRecording(false);
      return;
    }

    setStatusNotice(null);

    // Plan A: If server STT is explicitly unconfigured, seamlessly use Web Speech API
    if (!sttConfigured) {
      startBrowserSpeechFallback(true);
      return;
    }

    // Otherwise record audio with MediaRecorder + Web Audio AnalyserNode and POST /niannian/transcribe
    if (!navigator.mediaDevices?.getUserMedia || typeof MediaRecorder === "undefined") {
      startBrowserSpeechFallback(true);
      return;
    }

    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      streamRef.current = stream;
      startWaveformVisualizer(stream);

      const mimeType = MediaRecorder.isTypeSupported("audio/webm") ? "audio/webm" : "audio/mp4";
      const recorder = new MediaRecorder(stream, { mimeType });
      chunksRef.current = [];

      recorder.ondataavailable = (ev) => {
        if (ev.data.size > 0) chunksRef.current.push(ev.data);
      };

      recorder.onstop = async () => {
        stopAudioVisualizer();
        const blob = new Blob(chunksRef.current, { type: mimeType });
        chunksRef.current = [];
        if (blob.size === 0) return;

        setTranscribing(true);
        try {
          const ext = mimeType.includes("webm") ? "webm" : "m4a";
          const res = await niannianApi.transcribeAudio(blob, `niannian-${Date.now()}.${ext}`);
          const text = res.data.text.trim();
          if (text) {
            await onSendMessage(text, "voice");
          }
        } catch (err) {
          // Plan A seamless fallback when backend reports 503 STT_NOT_CONFIGURED
          if (err instanceof ApiError && (err.status === 503 || err.code === "STT_NOT_CONFIGURED")) {
            startBrowserSpeechFallback(true);
          } else {
            setStatusNotice(err instanceof Error ? err.message : t("niannian.chat.voiceUnsupported"));
            setComposerMode("typing");
          }
        } finally {
          setTranscribing(false);
        }
      };

      recorderRef.current = recorder;
      recorder.start();
      setRecording(true);
    } catch {
      startBrowserSpeechFallback(true);
    }
  };

  const handleTypingSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const content = textDraft.trim();
    if (!content || disabled) return;
    setTextDraft("");
    await onSendMessage(content, "text");
  };

  return (
    <div className="w-full max-w-[680px] flex flex-col items-center gap-2 pointer-events-auto">
      {statusNotice && (
        <div
          role="status"
          data-testid="niannian-voice-notice"
          className="rounded-full border border-[#d9a76a]/30 bg-black/60 px-3.5 py-1 text-[12px] text-[#e7bc82]"
        >
          {statusNotice}
        </div>
      )}

      {liveTranscript && (
        <div className="rounded-xl border border-white/10 bg-black/65 px-3 py-1.5 text-[13px] text-[#f4efe6]/90">
          {liveTranscript}
        </div>
      )}

      {composerMode === "voice" ? (
        <div
          data-testid="niannian-voice-capsule"
          data-recording={recording ? "true" : "false"}
          className="nn-voice-capsule"
        >
          <button
            type="button"
            disabled={disabled || transcribing}
            onClick={() => void handleToggleVoice()}
            data-testid="niannian-voice-toggle-btn"
            aria-label={recording ? t("niannian.chat.stopVoice") : t("niannian.chat.startVoice")}
            className="nn-btn-ivory min-h-[36px] px-4 py-1.5 text-[13px]"
          >
            {recording ? (
              <>
                <Square className="size-3.5" aria-hidden="true" />
                <span>{t("niannian.chat.stopVoice")}</span>
              </>
            ) : (
              <>
                <Mic className="size-3.5" aria-hidden="true" />
                <span>{transcribing ? t("niannian.chat.transcribing") : t("niannian.chat.startVoice")}</span>
              </>
            )}
          </button>

          {recording && (
            <div className="flex items-center gap-2">
              <canvas
                ref={canvasRef}
                width={104}
                height={26}
                aria-hidden="true"
                className="hidden sm:block rounded"
              />
              <div className="nn-voice-wave" aria-hidden="true">
                <span className="nn-voice-wave-bar" style={{ animationDelay: "0ms" }} />
                <span className="nn-voice-wave-bar" style={{ animationDelay: "120ms" }} />
                <span className="nn-voice-wave-bar" style={{ animationDelay: "240ms" }} />
                <span className="nn-voice-wave-bar" style={{ animationDelay: "360ms" }} />
                <span className="nn-voice-wave-bar" style={{ animationDelay: "480ms" }} />
              </div>
            </div>
          )}

          <button
            type="button"
            data-testid="niannian-switch-typing-btn"
            onClick={() => {
              if (recording) void handleToggleVoice();
              setComposerMode("typing");
            }}
            className="nn-back-link h-9 px-3 text-[12px]"
          >
            <Keyboard className="size-3.5" aria-hidden="true" />
            <span>{t("niannian.chat.typingMode")}</span>
          </button>
        </div>
      ) : (
        <form
          onSubmit={handleTypingSubmit}
          data-testid="niannian-typing-form"
          className="nn-voice-capsule w-full"
        >
          <button
            type="button"
            onClick={() => setComposerMode("voice")}
            aria-label={t("niannian.chat.voiceMode")}
            title={t("niannian.chat.voiceMode")}
            className="nn-back-link h-9 px-2.5 shrink-0"
          >
            <Mic className="size-3.5" aria-hidden="true" />
          </button>

          <input
            type="text"
            value={textDraft}
            onChange={(e) => setTextDraft(e.target.value)}
            placeholder={t("niannian.chat.placeholder")}
            disabled={disabled}
            className="nn-memory-input px-2 py-1.5"
          />

          <button
            type="submit"
            disabled={disabled || !textDraft.trim()}
            aria-label={t("niannian.chat.send")}
            className="nn-memory-submit shrink-0 disabled:opacity-40"
          >
            <Send className="size-4" aria-hidden="true" />
          </button>
        </form>
      )}
    </div>
  );
}
