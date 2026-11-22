import { ChevronLeft, ChevronRight } from "lucide-react";
import { useMemo } from "react";
import type { CalendarDayCount } from "@/api/notes";
import { cn } from "@/lib/cn";

export interface ActivityHeatmapProps {
  year: number;
  month: number; // 1..12
  days: CalendarDayCount[];
  selectedDate?: string;
  timezone?: string;
  onSelectDate: (date: string | undefined) => void;
  onMonthChange: (year: number, month: number) => void;
}

function getLevel(count: number, maxCount: number): 0 | 1 | 2 | 3 | 4 {
  if (count <= 0 || maxCount <= 0) return 0;
  const ratio = count / maxCount;
  if (ratio >= 0.75) return 4;
  if (ratio >= 0.5) return 3;
  if (ratio >= 0.25) return 2;
  return 1;
}

export function ActivityHeatmap({
  year,
  month,
  days,
  selectedDate,
  timezone,
  onSelectDate,
  onMonthChange,
}: ActivityHeatmapProps) {
  const countMap = useMemo(() => new Map(days.map((d) => [d.date, d.count])), [days]);
  const maxCount = useMemo(() => Math.max(0, ...days.map((d) => d.count)), [days]);

  const calendarCells = useMemo(() => {
    const firstDayOfWeek = new Date(Date.UTC(year, month - 1, 1)).getUTCDay();
    const daysInMonth = new Date(Date.UTC(year, month, 0)).getUTCDate();
    const cells: Array<{ date?: string; dayNum?: number; count: number }> = [];

    for (let i = 0; i < firstDayOfWeek; i++) {
      cells.push({ count: 0 });
    }
    for (let day = 1; day <= daysInMonth; day++) {
      const dateStr = `${year}-${String(month).padStart(2, "0")}-${String(day).padStart(2, "0")}`;
      cells.push({ date: dateStr, dayNum: day, count: countMap.get(dateStr) ?? 0 });
    }
    return cells;
  }, [year, month, countMap]);

  const handlePrev = () => {
    if (month === 1) onMonthChange(year - 1, 12);
    else onMonthChange(year, month - 1);
  };

  const handleNext = () => {
    if (month === 12) onMonthChange(year + 1, 1);
    else onMonthChange(year, month + 1);
  };

  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between text-[13px]">
        <span className="font-medium tabular-nums">
          {year}-{String(month).padStart(2, "0")}
        </span>
        <div className="flex items-center gap-1">
          <button
            type="button"
            aria-label="Previous month"
            onClick={handlePrev}
            className="inline-flex size-7 items-center justify-center rounded-[var(--radius-xs)] text-[var(--muted-foreground)] hover:bg-[var(--accent)] cursor-pointer"
          >
            <ChevronLeft className="size-4" />
          </button>
          <button
            type="button"
            aria-label="Next month"
            onClick={handleNext}
            className="inline-flex size-7 items-center justify-center rounded-[var(--radius-xs)] text-[var(--muted-foreground)] hover:bg-[var(--accent)] cursor-pointer"
          >
            <ChevronRight className="size-4" />
          </button>
        </div>
      </div>

      <div className="mokki-heatmap-grid grid grid-cols-7 gap-1">
        {calendarCells.map((cell, idx) =>
          cell.date ? (
            <button
              key={cell.date}
              type="button"
              data-level={getLevel(cell.count, maxCount)}
              data-selected={selectedDate === cell.date ? "true" : "false"}
              aria-pressed={selectedDate === cell.date}
              title={`${cell.date}: ${cell.count}`}
              onClick={() => onSelectDate(selectedDate === cell.date ? undefined : cell.date)}
              className={cn(
                "mokki-heatmap-cell flex aspect-square items-center justify-center rounded-[4px] text-[11px] tabular-nums cursor-pointer",
              )}
            >
              {cell.dayNum}
            </button>
          ) : (
            <span key={`pad-${idx}`} className="aspect-square" />
          ),
        )}
      </div>

      {timezone && <p className="text-[11px] text-[var(--muted-foreground)] truncate">{timezone}</p>}
    </div>
  );
}
