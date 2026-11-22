import { useQuery } from "@tanstack/react-query";
import { Download, Paperclip } from "lucide-react";
import { useParams } from "react-router-dom";
import { getAttachmentContentUrl } from "@/api/attachments";
import { notesApi } from "@/api/notes";
import { MarkdownRenderer } from "@/components/editor/MarkdownRenderer";
import { Alert, GlassCard } from "@/components/ui";
import { useT } from "@/i18n";

export function PublicSharePage() {
  const { token } = useParams<{ token: string }>();
  const t = useT();

  const shareQuery = useQuery({
    queryKey: ["public-share", token],
    enabled: Boolean(token),
    queryFn: ({ signal }) => notesApi.getPublicShare(token!, signal).then((r) => r.data),
  });

  return (
    <div className="min-h-dvh w-full px-4 py-8 sm:py-12">
      <div className="mx-auto max-w-3xl space-y-5">
        <header className="flex items-center justify-between">
          <div className="flex items-center gap-2.5">
            <img
              src="/icons/logo-64.png"
              alt="MokkiNote"
              width={32}
              height={32}
              draggable={false}
              className="size-8 shrink-0 object-contain select-none"
            />
            <div className="leading-tight">
              <div className="text-[16px] font-semibold tracking-tight">{t("brand.name")}</div>
              <div className="text-[11px] text-[var(--muted-foreground)]">{t("brand.subtitle")}</div>
            </div>
          </div>
        </header>

        {shareQuery.isLoading ? (
          <GlassCard tier="l2" className="p-8 text-center text-[14px] text-[var(--muted-foreground)]">
            {t("common.loading")}
          </GlassCard>
        ) : shareQuery.isError || !shareQuery.data ? (
          <Alert variant="danger" title={t("notes.share.revoked")}>
            {t("notes.share.revoked")}
          </Alert>
        ) : (
          <GlassCard tier="l2" className="p-6 sm:p-8 space-y-5">
            <div className="space-y-1 border-b border-[var(--border)] pb-3">
              {shareQuery.data.note.title && (
                <h1 className="text-[22px] font-semibold tracking-tight">{shareQuery.data.note.title}</h1>
              )}
              <div className="text-[12px] text-[var(--muted-foreground)]">
                {new Date(shareQuery.data.note.updatedAt).toLocaleString()}
              </div>
            </div>

            <MarkdownRenderer content={shareQuery.data.note.contentMd} />

            {shareQuery.data.attachments && shareQuery.data.attachments.length > 0 && token && (
              <div className="border-t border-[var(--border)] pt-4 space-y-2">
                <div className="flex items-center gap-1.5 text-[13px] font-medium">
                  <Paperclip className="size-4" aria-hidden="true" />
                  {t("nav.attachments")}
                </div>
                <ul className="space-y-1.5">
                  {shareQuery.data.attachments.map((att) => (
                    <li key={att.id}>
                      <a
                        href={getAttachmentContentUrl(att.id, { shareToken: token })}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="inline-flex items-center gap-2 text-[13px] text-[var(--primary)] hover:underline"
                      >
                        <Download className="size-3.5" aria-hidden="true" />
                        {att.filename}
                      </a>
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </GlassCard>
        )}
      </div>
    </div>
  );
}
