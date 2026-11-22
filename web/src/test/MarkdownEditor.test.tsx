import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { buildMarkdownTable, MarkdownEditor } from "@/components/editor/MarkdownEditor";

describe("MarkdownEditor (CodeMirror 6 split view, mode toggle, table builder, IME safety)", () => {
  it("renders CM6 editor surface, live preview pane, mode toggle, and mobile toolbar", () => {
    const onChange = vi.fn();
    render(<MarkdownEditor value="# Hello Mokki" onChange={onChange} initialMode="split" />);

    expect(screen.getByTestId("editor-cm-surface")).toBeInTheDocument();
    expect(screen.getByTestId("editor-preview-pane")).toBeInTheDocument();
    expect(screen.getByTestId("editor-mode-toggle")).toBeInTheDocument();
    expect(screen.getByTestId("editor-mobile-toolbar")).toBeInTheDocument();
    expect(screen.getByTestId("editor-preview-pane").textContent).toContain("Hello Mokki");
  });

  it("switches between source, split, and preview modes via editor-mode-toggle", () => {
    render(<MarkdownEditor value="**Bold**" onChange={vi.fn()} initialMode="split" />);

    const toggleGroup = screen.getByTestId("editor-mode-toggle");
    const buttons = toggleGroup.querySelectorAll("button");
    expect(buttons.length).toBe(3);

    // Source only
    fireEvent.click(buttons[0]!);
    expect(buttons[0]).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByTestId("editor-cm-surface").className).not.toContain("sm:hidden");
    expect(screen.getByTestId("editor-preview-pane").className).toContain("sm:hidden");

    // Preview only
    fireEvent.click(buttons[2]!);
    expect(buttons[2]).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByTestId("editor-cm-surface").className).toContain("sm:hidden");
    expect(screen.getByTestId("editor-preview-pane").className).not.toContain("sm:hidden");

    // Split again
    fireEvent.click(buttons[1]!);
    expect(buttons[1]).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByTestId("editor-cm-surface").className).not.toContain("sm:hidden");
    expect(screen.getByTestId("editor-preview-pane").className).not.toContain("sm:hidden");
  });

  it("generates valid GFM markdown table with buildMarkdownTable", () => {
    const table = buildMarkdownTable(2, 3);
    const lines = table.trim().split("\n");
    expect(lines).toHaveLength(4);
    expect(lines[0]).toBe("| Col 1 | Col 2 | Col 3 |");
    expect(lines[1]).toBe("| --- | --- | --- |");
  });

  it("handles IME compositionstart/compositionend without throwing", () => {
    render(<MarkdownEditor value="中文输入" onChange={vi.fn()} initialMode="source" />);
    const cmSurface = screen.getByTestId("editor-cm-surface");
    const contentEl = cmSurface.querySelector(".cm-content") ?? cmSurface;

    expect(() => {
      fireEvent.compositionStart(contentEl);
      fireEvent.compositionEnd(contentEl);
    }).not.toThrow();
  });
});
