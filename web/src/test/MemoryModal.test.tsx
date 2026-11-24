import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { type NiannianMemory, niannianApi } from "@/api/niannian";
import { MemoryModal } from "@/components/niannian/MemoryModal";

const SAMPLE_MEMORIES: NiannianMemory[] = [
  {
    id: "mem-1",
    content: "喜欢在下雨天的傍晚喝手冲耶加雪菲",
    sourceType: "auto_extracted",
    sourceMomentId: "mom-rain-1",
    sourceMomentTitle: "雨后咖啡馆",
    sourceQuote: "每逢下雨傍晚我就想冲一杯耶加雪菲",
    createdAt: "2026-11-20T12:00:00Z",
    updatedAt: "2026-11-20T12:00:00Z",
  },
];

describe("MemoryModal (What Niannian Remembers traceability, forget & manual add)", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("expands traceable source quote, navigates to source day, forgets memory, and adds manual memory", async () => {
    vi.spyOn(niannianApi, "listMemories").mockResolvedValue({ data: { items: SAMPLE_MEMORIES } });
    const createSpy = vi.spyOn(niannianApi, "createMemory").mockResolvedValue({
      data: {
        id: "mem-2",
        content: "周末计划去海边看日落",
        sourceType: "user_manual",
        sourceQuote: "",
        createdAt: "2026-11-24T08:00:00Z",
        updatedAt: "2026-11-24T08:00:00Z",
      },
    });
    const deleteSpy = vi.spyOn(niannianApi, "deleteMemory").mockResolvedValue({ data: undefined });

    const onVisitMoment = vi.fn();
    const onClose = vi.fn();
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    render(
      <QueryClientProvider client={queryClient}>
        <MemoryModal onVisitMoment={onVisitMoment} onClose={onClose} />
      </QueryClientProvider>,
    );

    const item = await screen.findByTestId("niannian-memory-item-mem-1");
    expect(item.getAttribute("data-expanded")).toBe("false");

    // Expand to inspect traceable source card
    fireEvent.click(item.querySelector("button")!);
    expect(item.getAttribute("data-expanded")).toBe("true");
    expect(item.textContent).toContain("每逢下雨傍晚我就想冲一杯耶加雪菲");

    // Navigate to source moment day
    fireEvent.click(screen.getByTestId("niannian-memory-visit-mem-1"));
    expect(onVisitMoment).toHaveBeenCalledWith("mom-rain-1");
    expect(onClose).toHaveBeenCalledTimes(1);

    // Forget memory
    fireEvent.click(screen.getByTestId("niannian-memory-forget-mem-1"));
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith("mem-1");
    });

    // Manually add new memory
    fireEvent.change(screen.getByTestId("niannian-memory-input"), {
      target: { value: "周末计划去海边看日落" },
    });
    fireEvent.click(screen.getByTestId("niannian-memory-submit"));

    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledWith({ content: "周末计划去海边看日落" });
    });
  });
});
