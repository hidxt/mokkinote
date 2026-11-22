import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { extractHeadings, MarkdownRenderer } from "@/components/editor/MarkdownRenderer";
import { useThemeStore } from "@/stores/themeStore";

describe("MarkdownRenderer (XSS sanitization, GFM, TOC, Midnight dark code block)", () => {
  beforeEach(() => {
    useThemeStore.setState({
      appearance: "light",
      resolvedAppearance: "light",
      material: "glass",
      palette: "mokki",
    });
  });

  it("strips dangerous XSS vectors including script, img onerror, javascript: and data:text/html links", () => {
    const xssPayload = [
      "Hello **Safe**",
      "<script>window.__pwned = true;</script>",
      '<img src="x" onerror="alert(1)" />',
      "[Click JS](javascript:alert(1))",
      "[Click Data](data:text/html,<script>alert(1)</script>)",
      '<div style="position:fixed;inset:0">Overlay</div>',
    ].join("\n\n");

    const { container } = render(<MarkdownRenderer content={xssPayload} />);

    expect(container.querySelector("script")).toBeNull();
    expect(container.innerHTML).not.toContain("onerror");
    expect(container.innerHTML).not.toContain("javascript:");
    expect(container.innerHTML).not.toContain("data:text/html");
    expect(container.querySelector("[style]")).toBeNull();
    expect(container.textContent).toContain("Safe");
  });

  it("renders GFM tables and interactive task checkboxes", () => {
    const md = [
      "| Name | Role |",
      "| --- | --- |",
      "| Mokki | Note |",
      "",
      "- [ ] First task",
      "- [x] Done task",
    ].join("\n");

    const onTaskToggle = vi.fn();
    const { container } = render(<MarkdownRenderer content={md} onTaskToggle={onTaskToggle} />);

    expect(container.querySelector("table")).not.toBeNull();
    expect(container.textContent).toContain("Mokki");

    const checkboxes = container.querySelectorAll('input[type="checkbox"]');
    expect(checkboxes.length).toBe(2);
    expect((checkboxes[0] as HTMLInputElement).checked).toBe(false);
    expect((checkboxes[1] as HTMLInputElement).checked).toBe(true);

    fireEvent.click(checkboxes[0]!);
    expect(onTaskToggle).toHaveBeenCalledTimes(1);
    expect(onTaskToggle).toHaveBeenCalledWith(0, true);
  });

  it("applies dark code block styling under midnight palette even when resolvedAppearance is light", () => {
    useThemeStore.setState({
      appearance: "light",
      resolvedAppearance: "light",
      palette: "midnight",
    });

    const md = "```ts\nconst answer = 42;\n```";
    const { container } = render(<MarkdownRenderer content={md} />);
    const codeBlock = container.querySelector(".mokki-code-block");
    expect(codeBlock).not.toBeNull();
    expect(codeBlock?.getAttribute("data-code-theme")).toBe("dark");
    expect(screen.getByText(/answer/)).toBeInTheDocument();
  });

  it("extracts headings while ignoring fenced code blocks", () => {
    const md = [
      "# Title One",
      "```bash",
      "# Not a heading",
      "```",
      "## Section Two",
    ].join("\n");

    const headings = extractHeadings(md);
    expect(headings).toHaveLength(2);
    expect(headings[0]).toEqual({ level: 1, text: "Title One", id: "title-one" });
    expect(headings[1]).toEqual({ level: 2, text: "Section Two", id: "section-two" });
  });
});
