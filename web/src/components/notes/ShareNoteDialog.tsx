import { Check, Copy, ImageDown, Link2, Trash2, X } from "lucide-react";
import { useEffect, useState } from "react";
import { type Note, type NoteShare, notesApi } from "@/api/notes";
import { Button, GlassCard, toast } from "@/components/ui";
import { useT } from "@/i18n";

export interface ShareNoteDialogProps {
  note: Note;
  onClose: () => void;
}

type ExpiryKey = "never" | "1d" | "7d" | "30d";

function computeExpiryIso(option: ExpiryKey): string | null {
  if (option === "never") return null;
  const d = new Date();
  const days = option === "1d" ? 1 : option === "7d" ? 7 : 30;
  d.setDate(d.getDate() + days);
  return d.toISOString();
}

/**
 * Pure Canvas PNG share card generator — zero external screenshot dependencies,
 * respects CSP and never leaks cross-origin cookies.
 */
function exportNoteAsPng(note: Note): void {
  const width = 800;
  const padding = 48;
  const lineHeight = 28;
  const rawLines = note.contentMd.split("\n").flatMap((l) => {
    const chunks: string[] = [];
    let rest = l;
    while (rest.length > 46) {
      chunks.push(rest.slice(0, 46));
      rest = rest.slice(46);
    }
    chunks.push(rest);
    return chunks;
  });
  const visibleLines = rawLines.slice(0, 28);
  const height = Math.max(360, padding * 2 + 72 + visibleLines.length * lineHeight + 48);

  const canvas = document.createElement("canvas");
  canvas.width = width * 2;
  canvas.height = height * 2;
  const ctx = canvas.getContext("2d");
  if (!ctx) return;

  ctx.scale(2, 2);
  ctx.fillStyle = "#F5F2EE";
  ctx.fillRect(0, 0, width, height);

  ctx.fillStyle = "#FDFCFA";
  ctx.strokeStyle = "#D9D2D7";
  ctx.lineWidth = 1.5;
  ctx.beginPath();
  ctx.roundRect(24, 24, width - 48, height - 48, 16);
  ctx.fill();
  ctx.stroke();

  ctx.fillStyle = "#5F745B";
  ctx.font = "600 18px sans-serif";
  ctx.fillText("MokkiNote · 默栖", padding, padding + 20);

  ctx.fillStyle = "#322B2A";
  ctx.font = "400 16px sans-serif";
  visibleLines.forEach((line, idx) => {
    ctx.fillText(line, padding, padding + 64 + idx * lineHeight);
  });

  ctx.fillStyle = "#6B6361";
  ctx.font = "400 12px monospace";
  ctx.fillText(new Date(note.createdAt).toLocaleString(), padding, height - 42);

  canvas.toBlob((blob) => {
    if (!blob) return;
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `mokkinote-${note.id.slice(0, 8)}.png`;
    a.click();
    URL.revokeObjectURL(url);
  }, "image/png");
}

export function ShareNoteDialog({ note, onClose }: ShareNoteDialogProps) {
  const t = useT();
  const [shares, setShares] = useState<NoteShare[]>([]);
  const [loading, setLoading] = useState(true);
  const [creating, setCreating] = useState(false);
  const [expiry, setExpiry] = useState<ExpiryKey>("7d");
  const [copiedId, setCopiedId] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    void notesApi
      .listShares(note.id)
      .then((res) => {
        if (active) setShares(res.data.items ?? []);
      })
      .catch(() => {
        if (active) setShares([]);
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [note.id]);

  const handleCreate = async () => {
    setCreating(true);
    try {
      const res = await notesApi.createShare(note.id, {
        expiresAt: computeExpiryIso(expiry),
        enabled: true,
      });
      setShares((prev) => [res.data, ...prev]);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setCreating(false);
    }
  };

  const handleRevoke = async (shareId: string) => {
    try {
      await notesApi.deleteShare(note.id, shareId);
      setShares((prev) => prev.filter((s) => s.id !== shareId));
      toast.success(t("notes.share.revoked"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleCopyUrl = async (share: NoteShare) => {
    const url = `${window.location.origin}/shares/${share.shareToken}`;
    try {
      await navigator.clipboard.writeText(url);
      setCopiedId(share.id);
      toast.success(t("common.copied"));
      setTimeout(() => setCopiedId(null), 1800);
    } catch {
      // Ignore clipboard error
    }
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      className="fixed inset-0 z-[var(--z-overlay,50)] flex items-center justify-center bg-black/30 backdrop-blur-[2px] p-4"
    >
      <GlassCard tier="l3" className="w-full max-w-md space-y-4">
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-2">
            <Link2 className="size-4 text-[var(--primary)]" />
            <h2 className="text-[16px] font-semibold">{t("notes.share.title")}</h2>
          </div>
          <button type="button" onClick={onClose} aria-label={t("common.close")} className="p-1 cursor-pointer">
            <X className="size-4" />
          </button>
        </div>

        <div className="flex items-center gap-2">
          <select
            value={expiry}
            onChange={(e) => setExpiry(e.target.value as ExpiryKey)}
            className="h-9 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-2.5 text-[13px]"
          >
            <option value="never">{t("notes.share.expiry.never")}</option>
            <option value="1d">{t("notes.share.expiry.1d")}</option>
            <option value="7d">{t("notes.share.expiry.7d")}</option>
            <option value="30d">{t("notes.share.expiry.30d")}</option>
          </select>
          <Button size="sm" loading={creating} onClick={() => void handleCreate()} className="flex-1">
            {t("notes.share.create")}
          </Button>
        </div>

        <div className="space-y-2 max-h-56 overflow-auto">
          {loading ? (
            <p className="text-[13px] text-[var(--muted-foreground)]">{t("common.loading")}</p>
          ) : shares.length === 0 ? (
            <p className="text-[13px] text-[var(--muted-foreground)]">{t("common.empty")}</p>
          ) : (
            shares.map((share) => {
              const url = `${window.location.origin}/shares/${share.shareToken}`;
              return (
                <div
                  key={share.id}
                  className="flex items-center justify-between gap-2 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-3 py-2 text-[12px]"
                >
                  <div className="min-w-0 flex-1">
                    <p className="truncate font-mono text-[var(--foreground)]">{url}</p>
                    <p className="text-[11px] text-[var(--muted-foreground)]">
                      {share.expiresAt ? new Date(share.expiresAt).toLocaleString() : t("notes.share.expiry.never")}
                    </p>
                  </div>
                  <button
                    type="button"
                    onClick={() => void handleCopyUrl(share)}
                    aria-label={t("common.copy")}
                    className="p-1.5 hover:bg-[var(--accent)] rounded cursor-pointer"
                  >
                    {copiedId === share.id ? <Check className="size-3.5 text-[var(--success)]" /> : <Copy className="size-3.5" />}
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleRevoke(share.id)}
                    aria-label={t("common.delete")}
                    className="p-1.5 text-[var(--destructive)] hover:bg-[var(--destructive)]/10 rounded cursor-pointer"
                  >
                    <Trash2 className="size-3.5" />
                  </button>
                </div>
              );
            })
          )}
        </div>

        <div className="border-t border-[var(--border)] pt-3">
          <Button variant="outline" size="sm" className="w-full" onClick={() => exportNoteAsPng(note)}>
            <ImageDown className="size-4" />
            {t("notes.share.exportPng")}
          </Button>
        </div>
      </GlassCard>
    </div>
  );
}
