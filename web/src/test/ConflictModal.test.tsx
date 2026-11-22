import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConflictModal } from "@/components/sync/ConflictModal";
import { useConflictStore } from "@/stores/conflictStore";

describe("ConflictModal (409 REVISION_CONFLICT diff & 3-way resolution)", () => {
  beforeEach(() => {
    useConflictStore.getState().clearAll();
  });

  it("renders diff viewer and triggers keep_local, accept_server, and save_copy actions", async () => {
    const actions: Array<{ btn: string; expected: "keep_local" | "accept_server" | "save_copy" }> = [
      { btn: "conflict-keep-local-btn", expected: "keep_local" },
      { btn: "conflict-accept-server-btn", expected: "accept_server" },
      { btn: "conflict-save-copy-btn", expected: "save_copy" },
    ];

    for (const { btn, expected } of actions) {
      const onResolve = vi.fn().mockResolvedValue(undefined);
      useConflictStore.getState().enqueueConflict({
        entityType: "note",
        entityId: `note-${expected}`,
        title: "Meeting Notes",
        localContent: "Line 1\nLocal edited line\nLine 3",
        serverContent: "Line 1\nServer edited line\nLine 3",
        expectedRevision: 3,
        serverRevision: 4,
        onResolve,
      });

      const { unmount } = render(<ConflictModal />);

      expect(screen.getByTestId("conflict-modal")).toBeInTheDocument();
      const diffViewer = screen.getByTestId("conflict-diff-viewer");
      expect(diffViewer).toBeInTheDocument();
      expect(diffViewer.textContent).toContain("Local edited line");
      expect(diffViewer.textContent).toContain("Server edited line");

      fireEvent.click(screen.getByTestId(btn));

      await waitFor(() => {
        expect(onResolve).toHaveBeenCalledWith(expected);
        expect(useConflictStore.getState().queue).toHaveLength(0);
      });

      unmount();
    }
  });
});
