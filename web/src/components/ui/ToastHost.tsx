import { X } from "lucide-react";
import { create } from "zustand";
import { cn } from "@/lib/cn";

export type ToastTone = "info" | "success" | "warning" | "danger";

export interface ToastItem {
  id: string;
  message: string;
  tone: ToastTone;
}

interface ToastState {
  items: ToastItem[];
  push: (message: string, tone?: ToastTone, durationMs?: number) => void;
  dismiss: (id: string) => void;
}

export const useToastStore = create<ToastState>((set) => ({
  items: [],
  push: (message, tone = "info", durationMs = 3500) => {
    const id = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
    set((s) => ({ items: [...s.items, { id, message, tone }] }));
    if (durationMs > 0) {
      setTimeout(() => {
        set((s) => ({ items: s.items.filter((item) => item.id !== id) }));
      }, durationMs);
    }
  },
  dismiss: (id) => {
    set((s) => ({ items: s.items.filter((item) => item.id !== id) }));
  },
}));

export const toast = {
  info: (msg: string) => useToastStore.getState().push(msg, "info"),
  success: (msg: string) => useToastStore.getState().push(msg, "success"),
  warning: (msg: string) => useToastStore.getState().push(msg, "warning"),
  error: (msg: string) => useToastStore.getState().push(msg, "danger", 5000),
};

const toneBorder: Record<ToastTone, string> = {
  info: "border-[var(--primary)]/35",
  success: "border-[var(--success)]/45",
  warning: "border-[var(--warning)]/45",
  danger: "border-[var(--destructive)]/50 text-[var(--destructive)]",
};

export function ToastHost() {
  const items = useToastStore((s) => s.items);
  const dismiss = useToastStore((s) => s.dismiss);

  if (items.length === 0) return null;

  return (
    <div
      aria-live="polite"
      className="pointer-events-none fixed top-4 left-1/2 z-[var(--z-toast,60)] flex w-full max-w-md -translate-x-1/2 flex-col gap-2 px-4"
    >
      {items.map((item) => (
        <div
          key={item.id}
          role={item.tone === "danger" ? "alert" : "status"}
          className={cn(
            "glass-popover glass-surface pointer-events-auto flex items-center justify-between gap-3 rounded-[var(--radius-pill)] border px-4 py-2.5 text-[13px] font-medium",
            toneBorder[item.tone],
          )}
        >
          <span className="min-w-0 flex-1 break-words">{item.message}</span>
          <button
            type="button"
            onClick={() => dismiss(item.id)}
            aria-label="Dismiss"
            className="inline-flex size-6 shrink-0 items-center justify-center rounded-full hover:bg-[var(--accent)] cursor-pointer"
          >
            <X className="size-3.5" aria-hidden="true" />
          </button>
        </div>
      ))}
    </div>
  );
}
