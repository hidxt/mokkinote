import { AlertCircle, AlertTriangle, CheckCircle2, Info } from "lucide-react";
import type { HTMLAttributes, ReactNode } from "react";
import { cn } from "@/lib/cn";

export type AlertVariant = "info" | "warning" | "danger" | "success";

export interface AlertProps extends HTMLAttributes<HTMLDivElement> {
  variant?: AlertVariant;
  title?: string;
  children: ReactNode;
}

const variantStyles: Record<AlertVariant, { box: string; icon: typeof Info }> = {
  info: {
    box: "border-[var(--primary)]/30 bg-[var(--accent)]/60 text-[var(--foreground)]",
    icon: Info,
  },
  warning: {
    box: "border-[var(--warning)]/40 bg-[var(--warning)]/12 text-[var(--foreground)]",
    icon: AlertTriangle,
  },
  danger: {
    box: "border-[var(--destructive)]/40 bg-[var(--destructive)]/10 text-[var(--destructive)]",
    icon: AlertCircle,
  },
  success: {
    box: "border-[var(--success)]/40 bg-[var(--success)]/10 text-[var(--success)]",
    icon: CheckCircle2,
  },
};

export function Alert({ variant = "info", title, children, className, ...rest }: AlertProps) {
  const { box, icon: Icon } = variantStyles[variant];
  const role = variant === "danger" || variant === "warning" ? "alert" : "status";

  return (
    <div
      role={role}
      className={cn("flex items-start gap-2.5 rounded-[var(--radius-sm)] border px-3.5 py-3 text-[13px]", box, className)}
      {...rest}
    >
      <Icon className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <div className="min-w-0 flex-1 space-y-1">
        {title && <p className="font-semibold leading-snug">{title}</p>}
        <div className="leading-relaxed">{children}</div>
      </div>
    </div>
  );
}
