import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, ChevronDown, ChevronRight, Plus, Trash2, X } from "lucide-react";
import { type FormEvent, useState } from "react";
import { type NiannianMemory, niannianApi } from "@/api/niannian";
import { toast } from "@/components/ui";
import { useT } from "@/i18n";

export interface MemoryModalProps {
  onVisitMoment: (momentId: string) => void;
  onClose: () => void;
}

export function MemoryModal({ onVisitMoment, onClose }: MemoryModalProps) {
  const t = useT();
  const queryClient = useQueryClient();
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [newMemoryText, setNewMemoryText] = useState("");
  const [submitting, setSubmitting] = useState(false);

  const memoriesQuery = useQuery({
    queryKey: ["niannian-memories"],
    queryFn: ({ signal }) => niannianApi.listMemories(signal).then((r) => r.data.items),
  });

  const memories = memoriesQuery.data ?? [];

  const handleAddMemory = async (e: FormEvent) => {
    e.preventDefault();
    const content = newMemoryText.trim();
    if (!content || submitting) return;
    setSubmitting(true);
    try {
      await niannianApi.createMemory({ content });
      setNewMemoryText("");
      await queryClient.invalidateQueries({ queryKey: ["niannian-memories"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setSubmitting(false);
    }
  };

  const handleForget = async (memory: NiannianMemory) => {
    try {
      await niannianApi.deleteMemory(memory.id);
      if (expandedId === memory.id) setExpandedId(null);
      await queryClient.invalidateQueries({ queryKey: ["niannian-memories"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={t("niannian.memory.title")}
      data-testid="niannian-memory-modal"
      className="nn-modal-backdrop"
      onClick={onClose}
    >
      <div className="nn-memory-modal" onClick={(e) => e.stopPropagation()}>
        <div className="nn-memory-header">
          <div>
            <div className="nn-memory-eyebrow">
              {t("niannian.memory.eyebrow")} · {t("niannian.memory.count", { count: memories.length })}
            </div>
            <h2 className="nn-memory-title">{t("niannian.memory.title")}</h2>
          </div>

          <button
            type="button"
            onClick={onClose}
            aria-label={t("common.close")}
            className="nn-back-link px-2.5"
          >
            <X className="size-4" aria-hidden="true" />
          </button>
        </div>

        <div className="nn-memory-list">
          {memoriesQuery.isLoading ? (
            <div className="py-8 text-center text-[13px] text-[#a59c8e]">{t("common.loading")}</div>
          ) : memories.length === 0 ? (
            <div className="py-8 text-center text-[13px] text-[#a59c8e]">{t("niannian.memory.empty")}</div>
          ) : (
            memories.map((item) => {
              const expanded = expandedId === item.id;
              return (
                <div
                  key={item.id}
                  data-testid={`niannian-memory-item-${item.id}`}
                  data-expanded={expanded ? "true" : "false"}
                  className="nn-memory-item"
                >
                  <button
                    type="button"
                    onClick={() => setExpandedId(expanded ? null : item.id)}
                    aria-expanded={expanded}
                    className="flex w-full items-start justify-between gap-3 text-left cursor-pointer"
                  >
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="text-[14px] leading-relaxed text-[#f4efe6]">{item.content}</div>
                      <div className="text-[11px] text-[#766e63] nn-tabular">
                        {new Date(item.createdAt).toLocaleDateString()}
                        {" · "}
                        {item.sourceType === "user_manual"
                          ? t("niannian.memory.manualTag")
                          : item.sourceMomentTitle
                            ? t("niannian.memory.fromMoment", { title: item.sourceMomentTitle })
                            : t("niannian.title")}
                      </div>
                    </div>
                    <span className="mt-0.5 text-[#a59c8e]">
                      {expanded ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
                    </span>
                  </button>

                  {expanded && (
                    <div className="nn-memory-source">
                      {item.sourceQuote && (
                        <blockquote className="m-0 border-l-2 border-[#d9a76a]/50 pl-2.5 text-[12px] italic text-[#a59c8e]">
                          “{item.sourceQuote}”
                        </blockquote>
                      )}

                      <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
                        {item.sourceMomentId ? (
                          <button
                            type="button"
                            data-testid={`niannian-memory-visit-${item.id}`}
                            onClick={() => {
                              onVisitMoment(item.sourceMomentId!);
                              onClose();
                            }}
                            className="inline-flex items-center gap-1 text-[12px] text-[#e7bc82] hover:underline cursor-pointer"
                          >
                            <span>
                              {item.sourceMomentTitle
                                ? `${t("niannian.memory.fromMoment", { title: item.sourceMomentTitle })} · `
                                : ""}
                              {t("niannian.memory.visitDay")}
                            </span>
                            <ArrowRight className="size-3" aria-hidden="true" />
                          </button>
                        ) : (
                          <span className="text-[11px] text-[#766e63]">{t("niannian.memory.manualTag")}</span>
                        )}

                        <button
                          type="button"
                          data-testid={`niannian-memory-forget-${item.id}`}
                          onClick={() => void handleForget(item)}
                          className="nn-memory-forget-btn"
                        >
                          <Trash2 className="size-3.5" aria-hidden="true" />
                          <span>{t("niannian.memory.forget")}</span>
                        </button>
                      </div>
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>

        <form onSubmit={handleAddMemory} className="nn-memory-footer space-y-2">
          <div className="nn-memory-input-row">
            <input
              type="text"
              value={newMemoryText}
              onChange={(e) => setNewMemoryText(e.target.value)}
              placeholder={t("niannian.memory.inputPlaceholder")}
              data-testid="niannian-memory-input"
              className="nn-memory-input"
            />
            <button
              type="submit"
              disabled={submitting || !newMemoryText.trim()}
              data-testid="niannian-memory-submit"
              aria-label={t("common.confirm")}
              className="nn-memory-submit disabled:opacity-40"
            >
              <Plus className="size-4" aria-hidden="true" />
            </button>
          </div>
          <p className="m-0 text-center text-[11px] text-[#766e63]">{t("niannian.memory.footerHint")}</p>
        </form>
      </div>
    </div>
  );
}
