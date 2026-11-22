import { Eye, EyeOff } from "lucide-react";
import { forwardRef, type InputHTMLAttributes, useId, useState } from "react";
import { cn } from "@/lib/cn";

export interface InputProps extends InputHTMLAttributes<HTMLInputElement> {
  label?: string;
  hint?: string;
  error?: string;
  showPasswordToggle?: boolean;
  showPasswordLabel?: string;
  hidePasswordLabel?: string;
}

export const Input = forwardRef<HTMLInputElement, InputProps>(function Input(
  {
    id,
    label,
    hint,
    error,
    type = "text",
    showPasswordToggle = false,
    showPasswordLabel = "Show password",
    hidePasswordLabel = "Hide password",
    className,
    ...rest
  },
  ref,
) {
  const autoId = useId();
  const inputId = id ?? autoId;
  const [revealed, setRevealed] = useState(false);
  const isPassword = type === "password" && showPasswordToggle;
  const effectiveType = isPassword && revealed ? "text" : type;

  return (
    <div className="flex w-full flex-col gap-1.5">
      {label && (
        <label htmlFor={inputId} className="text-[13px] font-medium text-[var(--foreground)]">
          {label}
        </label>
      )}
      <div className="relative flex items-center">
        <input
          ref={ref}
          id={inputId}
          type={effectiveType}
          aria-invalid={error ? true : undefined}
          className={cn(
            "h-10 w-full rounded-[var(--radius-sm)] border bg-[var(--card)] px-3 text-[14px] text-[var(--foreground)]",
            "placeholder:text-[var(--muted-foreground)]/70 transition-colors duration-[var(--duration-fast)]",
            error
              ? "border-[var(--destructive)]"
              : "border-[var(--border)] hover:border-[var(--input)] focus:border-[var(--primary)]",
            "disabled:opacity-60 disabled:cursor-not-allowed",
            isPassword && "pr-11",
            className,
          )}
          {...rest}
        />
        {isPassword && (
          <button
            type="button"
            onClick={() => setRevealed((v) => !v)}
            aria-label={revealed ? hidePasswordLabel : showPasswordLabel}
            className="absolute right-1 inline-flex size-9 items-center justify-center rounded-[var(--radius-xs)] text-[var(--muted-foreground)] hover:text-[var(--foreground)] cursor-pointer"
          >
            {revealed ? <EyeOff className="size-4" aria-hidden="true" /> : <Eye className="size-4" aria-hidden="true" />}
          </button>
        )}
      </div>
      {error && (
        <p role="alert" className="text-[12px] text-[var(--destructive)]">
          {error}
        </p>
      )}
      {!error && hint && <p className="text-[12px] text-[var(--muted-foreground)]">{hint}</p>}
    </div>
  );
});
