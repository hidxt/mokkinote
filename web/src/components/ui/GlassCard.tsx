import type { HTMLAttributes, ReactNode } from "react";
import { cn } from "@/lib/cn";

export type GlassTier = "l1" | "l2" | "l3";

export interface GlassCardProps extends HTMLAttributes<HTMLDivElement> {
  tier?: GlassTier;
  padded?: boolean;
  children: ReactNode;
}

const tierClasses: Record<GlassTier, string> = {
  l1: "glass-sidebar rounded-[var(--radius-lg)]",
  l2: "glass-card rounded-[var(--radius-md)]",
  l3: "glass-popover rounded-[var(--radius-xl)]",
};

export function GlassCard({ tier = "l2", padded = true, className, children, ...rest }: GlassCardProps) {
  return (
    <div
      className={cn(
        "glass-surface text-[var(--card-foreground)] transition-colors duration-[var(--duration-fast)]",
        tierClasses[tier],
        padded && "p-5 sm:p-6",
        className,
      )}
      {...rest}
    >
      {children}
    </div>
  );
}
