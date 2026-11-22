import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import type { Note } from "@/api/notes";
import { NoteCard } from "@/components/notes/NoteCard";

function makeNote(overrides: Partial<Note> = {}): Note {
  return {
    id: "note-secret-1",
    ownerId: "user-1",
    contentMd: "Top secret diary #secret/diary",
    status: "active",
    visibility: "private",
    isPinned: false,
    tags: ["secret/diary"],
    blurContent: true,
    attachmentIds: [],
    commentCount: 0,
    revision: 1,
    createdAt: "2026-11-22T10:00:00Z",
    updatedAt: "2026-11-22T10:00:00Z",
    ...overrides,
  };
}

describe("NoteCard privacy blur guard (note-blur-guard)", () => {
  it("blurs content by default when blurContent=true and toggles reveal on click", () => {
    const noop = vi.fn().mockResolvedValue(undefined);
    render(
      <MemoryRouter>
        <NoteCard
          note={makeNote()}
          onUpdate={noop}
          onTogglePin={noop}
          onToggleArchive={noop}
          onDelete={noop}
          onReaction={noop}
        />
      </MemoryRouter>,
    );

    const guard = screen.getByTestId("note-blur-guard");
    expect(guard).toBeInTheDocument();
    expect(guard.getAttribute("data-revealed")).toBe("false");

    // Click overlay button to reveal
    const revealBtn = guard.querySelector("button");
    expect(revealBtn).not.toBeNull();
    fireEvent.click(revealBtn!);

    expect(guard.getAttribute("data-revealed")).toBe("true");
  });

  it("renders normally without blur guard when blurContent=false", () => {
    const noop = vi.fn().mockResolvedValue(undefined);
    render(
      <MemoryRouter>
        <NoteCard
          note={makeNote({ blurContent: false, contentMd: "Normal public note" })}
          onUpdate={noop}
          onTogglePin={noop}
          onToggleArchive={noop}
          onDelete={noop}
          onReaction={noop}
        />
      </MemoryRouter>,
    );

    expect(screen.queryByTestId("note-blur-guard")).toBeNull();
    expect(screen.getByText("Normal public note")).toBeInTheDocument();
  });
});
