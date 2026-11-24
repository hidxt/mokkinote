import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import * as attachmentsModule from "@/api/attachments";
import type { NiannianMomentSummary } from "@/api/niannian";
import { NiannianGallery } from "@/components/niannian/NiannianGallery";

function makeMoments(): NiannianMomentSummary[] {
  return [
    {
      id: "mom-1",
      title: "秋日银杏",
      attachmentId: null,
      momentDate: "2026-11-20",
      status: "diary_ready",
      diaryTitle: "风吹落金黄",
      diaryExcerpt: "阳光穿过枝叶",
      lastMessageExcerpt: "今天风很轻",
      messageCount: 4,
      revision: 1,
      createdAt: "2026-11-20T10:00:00Z",
      updatedAt: "2026-11-20T10:30:00Z",
    },
    {
      id: "mom-2",
      title: "海边晚霞",
      attachmentId: null,
      momentDate: "2026-11-22",
      status: "saved",
      diaryTitle: "橘子海黄昏",
      diaryExcerpt: "潮水退去时的余晖",
      lastMessageExcerpt: "好想再看一次",
      messageCount: 6,
      savedNoteId: "note-42",
      revision: 2,
      createdAt: "2026-11-22T18:00:00Z",
      updatedAt: "2026-11-22T18:45:00Z",
    },
  ];
}

describe("NiannianGallery (empty stage, 3 views, CoverFlow selection & drag-drop card)", () => {
  beforeEach(() => {
    vi.spyOn(attachmentsModule, "fetchAuthenticatedAttachmentBlobUrl").mockResolvedValue("blob:mock-photo");
  });

  it("renders empty stardust stage when there are no moments", () => {
    const onTriggerFilePicker = vi.fn();
    const onStartJustChat = vi.fn();

    render(
      <NiannianGallery
        moments={[]}
        viewMode="corridor"
        filterMode="recent"
        calendarDate="2026-11-24"
        uploading={false}
        onChangeFilterMode={vi.fn()}
        onChangeCalendarDate={vi.fn()}
        onSelectMoment={vi.fn()}
        onUploadPhotoFile={vi.fn()}
        onTriggerFilePicker={onTriggerFilePicker}
        onStartJustChat={onStartJustChat}
      />,
    );

    const stage = screen.getByTestId("niannian-empty-stage");
    expect(stage).toBeInTheDocument();

    const buttons = stage.querySelectorAll("button");
    fireEvent.click(buttons[0]!);
    fireEvent.click(buttons[1]!);
    expect(onTriggerFilePicker).toHaveBeenCalledTimes(1);
    expect(onStartJustChat).toHaveBeenCalledTimes(1);
  });

  it("renders corridor, stack, and grid views and handles card selection and drag-drop photo upload", () => {
    const moments = makeMoments();
    const onSelectMoment = vi.fn();
    const onUploadPhotoFile = vi.fn();

    const { rerender } = render(
      <NiannianGallery
        moments={moments}
        viewMode="corridor"
        filterMode="recent"
        calendarDate="2026-11-24"
        uploading={false}
        onChangeFilterMode={vi.fn()}
        onChangeCalendarDate={vi.fn()}
        onSelectMoment={onSelectMoment}
        onUploadPhotoFile={onUploadPhotoFile}
        onTriggerFilePicker={vi.fn()}
        onStartJustChat={vi.fn()}
      />,
    );

    const corridor = screen.getByTestId("niannian-view-corridor");
    expect(corridor).toBeInTheDocument();

    // Clicking the centered CoverFlow item (data-offset="0") opens detail modal
    const centerCard = corridor.querySelector('[data-offset="0"]')!;
    fireEvent.click(centerCard);
    expect(onSelectMoment).toHaveBeenCalledWith(moments[0], "1 / 2");

    // Drag & drop photo onto drop card
    const dropCard = screen.getByTestId("niannian-drop-card");
    const fakePhoto = new File([new Uint8Array([0xff, 0xd8, 0xff])], "sunset.jpg", { type: "image/jpeg" });
    fireEvent.dragOver(dropCard, { dataTransfer: { files: [fakePhoto], dropEffect: "copy" } });
    expect(dropCard.getAttribute("data-drag-over")).toBe("true");
    fireEvent.drop(dropCard, { dataTransfer: { files: [fakePhoto] } });
    expect(onUploadPhotoFile).toHaveBeenCalledWith(fakePhoto);

    // Switch to Stack view
    rerender(
      <NiannianGallery
        moments={moments}
        viewMode="stack"
        filterMode="recent"
        calendarDate="2026-11-24"
        uploading={false}
        onChangeFilterMode={vi.fn()}
        onChangeCalendarDate={vi.fn()}
        onSelectMoment={onSelectMoment}
        onUploadPhotoFile={onUploadPhotoFile}
        onTriggerFilePicker={vi.fn()}
        onStartJustChat={vi.fn()}
      />,
    );
    expect(screen.getByTestId("niannian-view-stack")).toBeInTheDocument();

    // Switch to Grid view
    rerender(
      <NiannianGallery
        moments={moments}
        viewMode="grid"
        filterMode="recent"
        calendarDate="2026-11-24"
        uploading={false}
        onChangeFilterMode={vi.fn()}
        onChangeCalendarDate={vi.fn()}
        onSelectMoment={onSelectMoment}
        onUploadPhotoFile={onUploadPhotoFile}
        onTriggerFilePicker={vi.fn()}
        onStartJustChat={vi.fn()}
      />,
    );
    expect(screen.getByTestId("niannian-view-grid")).toBeInTheDocument();
  });
});
