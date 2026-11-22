import { type ClipboardEvent, type KeyboardEvent, useRef } from "react";
import { cn } from "@/lib/cn";

export interface OtpInputProps {
  value: string;
  onChange: (value: string) => void;
  length?: number;
  disabled?: boolean;
  autoFocus?: boolean;
  label?: string;
  error?: string;
  testId?: string;
}

/**
 * 6-digit segmented OTP input using type="text" + inputMode="numeric"
 * (explicitly avoids type="number" spinner/leading-zero defects).
 */
export function OtpInput({
  value,
  onChange,
  length = 6,
  disabled = false,
  autoFocus = false,
  label,
  error,
  testId = "auth-otp-input-group",
}: OtpInputProps) {
  const inputRefs = useRef<Array<HTMLInputElement | null>>([]);
  const digits = Array.from({ length }, (_, idx) => value[idx] ?? "");

  const updateAt = (index: number, char: string) => {
    const clean = char.replace(/\D/g, "");
    if (!clean) {
      const next = [...digits];
      next[index] = "";
      onChange(next.join("").slice(0, length));
      return;
    }

    const next = [...digits];
    let cursor = index;
    for (const ch of clean) {
      if (cursor >= length) break;
      next[cursor] = ch;
      cursor++;
    }
    onChange(next.join("").slice(0, length));

    const focusTarget = Math.min(cursor, length - 1);
    inputRefs.current[focusTarget]?.focus();
  };

  const handleKeyDown = (index: number, event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Backspace") {
      event.preventDefault();
      const next = [...digits];
      if (next[index]) {
        next[index] = "";
        onChange(next.join(""));
      } else if (index > 0) {
        next[index - 1] = "";
        onChange(next.join(""));
        inputRefs.current[index - 1]?.focus();
      }
      return;
    }
    if (event.key === "ArrowLeft" && index > 0) {
      event.preventDefault();
      inputRefs.current[index - 1]?.focus();
      return;
    }
    if (event.key === "ArrowRight" && index < length - 1) {
      event.preventDefault();
      inputRefs.current[index + 1]?.focus();
    }
  };

  const handlePaste = (index: number, event: ClipboardEvent<HTMLInputElement>) => {
    const pasted = event.clipboardData.getData("text").replace(/\D/g, "");
    if (!pasted) return;
    event.preventDefault();
    if (pasted.length >= length) {
      const full = pasted.slice(0, length);
      onChange(full);
      inputRefs.current[length - 1]?.focus();
      return;
    }
    updateAt(index, pasted);
  };

  return (
    <div className="flex flex-col gap-2">
      {label && <span className="text-[13px] font-medium text-[var(--foreground)]">{label}</span>}
      <div
        role="group"
        aria-label={label ?? "One-time passcode"}
        data-testid={testId}
        className="flex items-center justify-between gap-2"
      >
        {digits.map((digit, idx) => (
          <input
            key={idx}
            ref={(el) => {
              inputRefs.current[idx] = el;
            }}
            type="text"
            inputMode="numeric"
            pattern="[0-9]*"
            maxLength={length}
            autoComplete={idx === 0 ? "one-time-code" : "off"}
            autoFocus={autoFocus && idx === 0}
            disabled={disabled}
            aria-label={`Digit ${idx + 1} of ${length}`}
            value={digit}
            onChange={(e) => updateAt(idx, e.target.value)}
            onKeyDown={(e) => handleKeyDown(idx, e)}
            onPaste={(e) => handlePaste(idx, e)}
            className={cn(
              "h-12 w-10 sm:w-11 rounded-[var(--radius-sm)] border bg-[var(--card)] text-center text-[18px] font-semibold tabular-nums",
              "text-[var(--foreground)] transition-colors duration-[var(--duration-fast)]",
              error
                ? "border-[var(--destructive)]"
                : "border-[var(--border)] hover:border-[var(--input)] focus:border-[var(--primary)]",
              "disabled:opacity-60 disabled:cursor-not-allowed",
            )}
          />
        ))}
      </div>
      {error && (
        <p role="alert" className="text-[12px] text-[var(--destructive)]">
          {error}
        </p>
      )}
    </div>
  );
}
