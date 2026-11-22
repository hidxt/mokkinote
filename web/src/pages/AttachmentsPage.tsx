import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  FileText,
  Film,
  Image as ImageIcon,
  Lock,
  Mic,
  Music,
  Square,
  Trash2,
  Upload,
  X,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  type Attachment,
  attachmentsApi,
  fetchAuthenticatedAttachmentBlobUrl,
  getAttachmentContentUrl,
} from "@/api/attachments";
import { StorageEncryptionPanel } from "@/components/attachments/StorageEncryptionPanel";
import { Alert, Button, GlassCard, toast } from "@/components/ui";
import { useT } from "@/i18n";
import { cn } from "@/lib/cn";
import { revokeObjectUrl } from "@/lib/sessionSignal";
import { useAuthStore } from "@/stores/authStore";

type TabFilter = "all" | "media" | "document" | "audio";

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

/**
 * Authenticated thumbnail loader using fetch(Bearer) -> Blob ObjectURL.
 * Revokes ObjectURL immediately on unmount (or logout via sessionSignal).
 */
function AuthenticatedImageThumb({ attachment, onOpen }: { attachment: Attachment; onOpen: () => void }) {
  const [src, setSrc] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    if (attachment.blobStatus === "missing_blob") return;
    const ctrl = new AbortController();
    let createdUrl: string | null = null;
    fetchAuthenticatedAttachmentBlobUrl(attachment.id, { thumbnail: true, signal: ctrl.signal })
      .then((url) => {
        createdUrl = url;
        setSrc(url);
      })
      .catch(() => {
        if (!ctrl.signal.aborted) setFailed(true);
      });

    return () => {
      ctrl.abort();
      if (createdUrl) revokeObjectUrl(createdUrl);
    };
  }, [attachment.id, attachment.blobStatus]);

  if (failed || !src) {
    return (
      <div className="flex h-36 w-full items-center justify-center rounded-[var(--radius-sm)] bg-[var(--muted)]/60 text-[var(--muted-foreground)]">
        <ImageIcon className="size-7" aria-hidden="true" />
      </div>
    );
  }

  return (
    <button
      type="button"
      onClick={onOpen}
      className="block h-36 w-full overflow-hidden rounded-[var(--radius-sm)] bg-[var(--muted)]/40 cursor-pointer"
    >
      <img src={src} alt={attachment.filename} className="h-full w-full object-cover transition-transform hover:scale-105" />
    </button>
  );
}

/**
 * Streaming Audio/Video player powered by short-lived 15m media-ticket (HTTP 206 Range).
 * On 401/expired ticket error, silently requests a new media-ticket and resumes currentTime.
 */
function MediaTicketPlayer({ attachment }: { attachment: Attachment }) {
  const [mediaUrl, setMediaUrl] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const mediaRef = useRef<HTMLAudioElement | HTMLVideoElement | null>(null);
  const retryCountRef = useRef(0);

  const loadTicket = async (resumeTime?: number, shouldPlay?: boolean) => {
    setLoading(true);
    try {
      const res = await attachmentsApi.createMediaTicket(attachment.id);
      const nextUrl = getAttachmentContentUrl(attachment.id, { mediaTicket: res.data.mediaTicket });
      setMediaUrl(nextUrl);
      if (resumeTime !== undefined) {
        requestAnimationFrame(() => {
          const el = mediaRef.current;
          if (!el) return;
          el.currentTime = resumeTime;
          if (shouldPlay) {
            void el.play().catch(() => {
              // Autoplay blocked
            });
          }
        });
      }
    } catch {
      // Handled silently; user can click play/load again
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (attachment.blobStatus === "missing_blob") return;
    retryCountRef.current = 0;
    void loadTicket();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [attachment.id, attachment.blobStatus]);

  const handleMediaError = () => {
    if (retryCountRef.current >= 1) return;
    retryCountRef.current += 1;
    const el = mediaRef.current;
    const savedTime = el ? el.currentTime : 0;
    const wasPlaying = el ? !el.paused : false;
    void loadTicket(savedTime, wasPlaying);
  };

  if (loading && !mediaUrl) {
    return <div className="h-10 rounded-[var(--radius-sm)] bg-[var(--muted)]/50 animate-pulse" />;
  }

  if (!mediaUrl) return null;

  if (attachment.category === "video") {
    return (
      <video
        ref={(el) => {
          mediaRef.current = el;
        }}
        src={mediaUrl}
        controls
        preload="metadata"
        onError={handleMediaError}
        className="h-36 w-full rounded-[var(--radius-sm)] bg-black object-contain"
      />
    );
  }

  return (
    <audio
      ref={(el) => {
        mediaRef.current = el;
      }}
      src={mediaUrl}
      controls
      preload="metadata"
      onError={handleMediaError}
      className="w-full h-10"
    />
  );
}

function LightboxModal({ attachment, onClose }: { attachment: Attachment; onClose: () => void }) {
  const t = useT();
  const [src, setSrc] = useState<string | null>(null);

  useEffect(() => {
    const ctrl = new AbortController();
    let createdUrl: string | null = null;
    fetchAuthenticatedAttachmentBlobUrl(attachment.id, { signal: ctrl.signal })
      .then((url) => {
        createdUrl = url;
        setSrc(url);
      })
      .catch(() => {
        // Closed or aborted
      });

    return () => {
      ctrl.abort();
      if (createdUrl) revokeObjectUrl(createdUrl);
    };
  }, [attachment.id]);

  return (
    <div
      role="dialog"
      aria-modal="true"
      className="fixed inset-0 z-[var(--z-modal,60)] flex items-center justify-center bg-black/75 p-4 backdrop-blur-sm"
      onClick={onClose}
    >
      <div className="relative max-h-[90vh] max-w-[90vw]" onClick={(e) => e.stopPropagation()}>
        <button
          type="button"
          onClick={onClose}
          aria-label={t("common.close")}
          className="absolute -right-2 -top-10 inline-flex size-8 items-center justify-center rounded-full bg-black/60 text-white hover:bg-black cursor-pointer"
        >
          <X className="size-4" aria-hidden="true" />
        </button>
        {src ? (
          <img src={src} alt={attachment.filename} className="max-h-[85vh] max-w-[88vw] rounded-[var(--radius-md)] object-contain" />
        ) : (
          <div className="rounded-[var(--radius-md)] bg-[var(--card)] px-6 py-4 text-[14px]">{t("common.loading")}</div>
        )}
      </div>
    </div>
  );
}

export function AttachmentsPage() {
  const t = useT();
  const queryClient = useQueryClient();
  const user = useAuthStore((s) => s.user);
  const [tab, setTab] = useState<TabFilter>("all");
  const [uploading, setUploading] = useState(false);
  const [recording, setRecording] = useState(false);
  const [lightboxItem, setLightboxItem] = useState<Attachment | null>(null);

  const fileInputRef = useRef<HTMLInputElement>(null);
  const recorderRef = useRef<MediaRecorder | null>(null);
  const chunksRef = useRef<Blob[]>([]);

  const attachmentsQuery = useQuery({
    queryKey: ["attachments"],
    queryFn: ({ signal }) => attachmentsApi.list({ limit: 100 }, signal).then((r) => r.data.items),
  });

  const allItems = attachmentsQuery.data ?? [];

  const filteredItems = useMemo(() => {
    if (tab === "all") return allItems;
    if (tab === "media") return allItems.filter((a) => a.category === "image" || a.category === "video");
    if (tab === "audio") return allItems.filter((a) => a.category === "audio");
    return allItems.filter((a) => a.category === "document" || a.category === "other");
  }, [allItems, tab]);

  const unusedIds = useMemo(
    () => allItems.filter((a) => !a.noteIds || a.noteIds.length === 0).map((a) => a.id),
    [allItems],
  );

  const handleUploadFiles = async (files: FileList | null) => {
    if (!files || files.length === 0) return;
    setUploading(true);
    try {
      for (const file of Array.from(files)) {
        await attachmentsApi.upload(file);
      }
      await queryClient.invalidateQueries({ queryKey: ["attachments"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setUploading(false);
      if (fileInputRef.current) fileInputRef.current.value = "";
    }
  };

  const handleToggleRecording = async () => {
    if (recording && recorderRef.current) {
      recorderRef.current.stop();
      setRecording(false);
      return;
    }

    if (!navigator.mediaDevices?.getUserMedia || typeof MediaRecorder === "undefined") {
      toast.warning("Audio recording is not supported in this browser.");
      return;
    }

    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      const mimeType = MediaRecorder.isTypeSupported("audio/webm") ? "audio/webm" : "audio/mp4";
      const recorder = new MediaRecorder(stream, { mimeType });
      chunksRef.current = [];

      recorder.ondataavailable = (ev) => {
        if (ev.data.size > 0) chunksRef.current.push(ev.data);
      };

      recorder.onstop = async () => {
        stream.getTracks().forEach((track) => track.stop());
        const blob = new Blob(chunksRef.current, { type: mimeType });
        const ext = mimeType.includes("webm") ? "webm" : "m4a";
        const file = new File([blob], `voice-${Date.now()}.${ext}`, { type: mimeType });
        setUploading(true);
        try {
          await attachmentsApi.upload(file);
          await queryClient.invalidateQueries({ queryKey: ["attachments"] });
        } catch (err) {
          toast.error(err instanceof Error ? err.message : t("auth.error.network"));
        } finally {
          setUploading(false);
        }
      };

      recorderRef.current = recorder;
      recorder.start();
      setRecording(true);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Microphone permission denied");
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await attachmentsApi.remove(id);
      await queryClient.invalidateQueries({ queryKey: ["attachments"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleCleanUnused = async () => {
    if (unusedIds.length === 0) return;
    try {
      await attachmentsApi.deleteUnused(unusedIds);
      await queryClient.invalidateQueries({ queryKey: ["attachments"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const tabs: Array<{ id: TabFilter; label: string }> = [
    { id: "all", label: t("attachments.tabs.all") },
    { id: "media", label: t("attachments.tabs.media") },
    { id: "document", label: t("attachments.tabs.document") },
    { id: "audio", label: t("attachments.tabs.audio") },
  ];

  return (
    <div className="space-y-5">
      <GlassCard tier="l2" className="p-4 sm:p-5 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h1 className="text-[20px] font-semibold tracking-tight">{t("nav.attachments")}</h1>

          <div className="flex flex-wrap items-center gap-2">
            <input
              ref={fileInputRef}
              type="file"
              multiple
              className="hidden"
              onChange={(e) => void handleUploadFiles(e.target.files)}
            />
            <Button size="sm" loading={uploading} onClick={() => fileInputRef.current?.click()}>
              <Upload className="size-4" aria-hidden="true" />
              {t("attachments.upload")}
            </Button>

            <Button
              size="sm"
              variant={recording ? "destructive" : "secondary"}
              onClick={() => void handleToggleRecording()}
            >
              {recording ? <Square className="size-4" aria-hidden="true" /> : <Mic className="size-4" aria-hidden="true" />}
              {recording ? t("attachments.stopRecord") : t("attachments.record")}
            </Button>

            {unusedIds.length > 0 && (
              <Button size="sm" variant="ghost" onClick={() => void handleCleanUnused()}>
                <Trash2 className="size-4" aria-hidden="true" />
                {t("attachments.cleanUnused", { count: unusedIds.length })}
              </Button>
            )}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-1.5" role="tablist">
          {tabs.map((item) => (
            <button
              key={item.id}
              type="button"
              role="tab"
              aria-selected={tab === item.id}
              onClick={() => setTab(item.id)}
              className={cn(
                "rounded-[var(--radius-sm)] px-3 py-1.5 text-[13px] font-medium transition-colors cursor-pointer",
                tab === item.id
                  ? "bg-[var(--primary)] text-[var(--primary-foreground)]"
                  : "text-[var(--muted-foreground)] hover:bg-[var(--accent)] hover:text-[var(--foreground)]",
              )}
            >
              {item.label}
            </button>
          ))}
        </div>
      </GlassCard>

      {user?.role === "ADMIN" && <StorageEncryptionPanel />}

      {attachmentsQuery.isLoading ? (
        <GlassCard tier="l2" className="p-8 text-center text-[14px] text-[var(--muted-foreground)]">
          {t("common.loading")}
        </GlassCard>
      ) : attachmentsQuery.isError ? (
        <Alert variant="danger" title={t("auth.error.network")}>
          {t("auth.error.network")}
        </Alert>
      ) : filteredItems.length === 0 ? (
        <GlassCard tier="l2" className="p-10 text-center text-[14px] text-[var(--muted-foreground)]">
          {t("common.empty")}
        </GlassCard>
      ) : (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {filteredItems.map((att) => (
            <GlassCard
              key={att.id}
              tier="l2"
              data-testid={`attachment-card-${att.id}`}
              className="flex flex-col justify-between gap-3 p-3.5"
            >
              <div className="space-y-2.5">
                {att.blobStatus === "missing_blob" ? (
                  <div className="flex h-36 flex-col items-center justify-center gap-2 rounded-[var(--radius-sm)] border border-dashed border-[var(--warning)] bg-[var(--warning)]/10 p-3 text-center text-[12px] text-[var(--warning)]">
                    <AlertTriangle className="size-6" aria-hidden="true" />
                    <span>{t("attachments.missingBlob")}</span>
                  </div>
                ) : att.category === "image" ? (
                  <AuthenticatedImageThumb attachment={att} onOpen={() => setLightboxItem(att)} />
                ) : att.category === "video" || att.category === "audio" ? (
                  <div className="flex min-h-[96px] flex-col items-center justify-center gap-2 rounded-[var(--radius-sm)] bg-[var(--muted)]/40 p-2">
                    {att.category === "audio" ? (
                      <Music className="size-6 text-[var(--muted-foreground)]" aria-hidden="true" />
                    ) : (
                      <Film className="size-6 text-[var(--muted-foreground)]" aria-hidden="true" />
                    )}
                    <MediaTicketPlayer attachment={att} />
                  </div>
                ) : (
                  <div className="flex h-36 flex-col items-center justify-center gap-1.5 rounded-[var(--radius-sm)] bg-[var(--muted)]/40 text-[var(--muted-foreground)]">
                    <FileText className="size-8" aria-hidden="true" />
                    <span className="text-[11px] uppercase">{att.mimeType}</span>
                  </div>
                )}

                <div className="space-y-1">
                  <div className="truncate text-[13px] font-medium" title={att.filename}>
                    {att.filename}
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-[var(--muted-foreground)]">
                    <span>{formatBytes(att.sizeBytes)}</span>
                    <span>·</span>
                    <span>{new Date(att.createdAt).toLocaleDateString()}</span>
                    {att.encryptionState !== "plain" && (
                      <span
                        data-testid="attachment-enc-badge"
                        className="inline-flex items-center gap-1 rounded-full bg-[var(--primary)]/12 px-2 py-0.5 text-[10px] font-medium text-[var(--primary)]"
                      >
                        <Lock className="size-2.5" aria-hidden="true" />
                        {att.encryptionState === "encrypted"
                          ? t("attachments.encrypted")
                          : t("attachments.migrating")}
                      </span>
                    )}
                  </div>
                </div>
              </div>

              <div className="flex items-center justify-end border-t border-[var(--border)]/60 pt-2">
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={t("common.delete")}
                  onClick={() => void handleDelete(att.id)}
                  className="size-8 text-[var(--muted-foreground)] hover:text-[var(--destructive)]"
                >
                  <Trash2 className="size-4" aria-hidden="true" />
                </Button>
              </div>
            </GlassCard>
          ))}
        </div>
      )}

      {lightboxItem && <LightboxModal attachment={lightboxItem} onClose={() => setLightboxItem(null)} />}
    </div>
  );
}
