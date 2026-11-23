import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { migrationsApi } from "@/api/migrations";
import { MigrationWizardPage } from "@/pages/MigrationWizardPage";
import { useAuthStore } from "@/stores/authStore";

function makeWalSqliteFile(): File {
  const bytes = new Uint8Array(64);
  const magic = "SQLite format 3\0";
  for (let i = 0; i < magic.length; i++) {
    bytes[i] = magic.charCodeAt(i);
  }
  bytes[16] = 0x10; // 4096 page size
  bytes[17] = 0x00;
  bytes[18] = 2; // WAL write version
  bytes[19] = 2; // WAL read version
  return new File([bytes], "memos_wal.db", { type: "application/octet-stream" });
}

describe("MigrationWizardPage (WAL blocking warning + 5-step flow)", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    sessionStorage.clear();
    useAuthStore.setState({
      user: { id: "admin-1", username: "admin", role: "ADMIN" },
      isInitialized: true,
    });
    vi.spyOn(migrationsApi, "listJobs").mockResolvedValue({ data: { items: [] } });
  });

  it("blocks with WAL warning modal when WAL .db is chosen without -wal, then completes all 5 steps", async () => {
    vi.spyOn(migrationsApi, "createJob").mockResolvedValue({
      data: {
        jobId: "job-m3-001",
        sourceType: "upload",
        status: "created",
        createdAt: "2026-11-23T00:00:00Z",
        updatedAt: "2026-11-23T00:00:00Z",
      },
    });
    vi.spyOn(migrationsApi, "uploadFileChunked").mockResolvedValue();
    vi.spyOn(migrationsApi, "preflight").mockResolvedValue({
      data: {
        jobId: "job-m3-001",
        detectedProduct: "mymemos",
        detectedSchemaVersion: "0.28.1",
        integrityCheck: "ok",
        walModeDetected: true,
        walFileProvided: false,
        walMissingWarning: true,
        counts: {
          notes: 12,
          comments: 3,
          links: 2,
          attachments: 4,
          reactions: 5,
          shares: 1,
          tags: 6,
          tagStyles: 1,
          savedFilters: 1,
        },
        legacyUsers: [{ legacyUserId: "1", username: "old_owner", memoCount: 12 }],
        warnings: [{ code: "WAL_MISSING", detail: "No -wal file provided" }],
      },
    });
    vi.spyOn(migrationsApi, "execute").mockResolvedValue({
      data: {
        jobId: "job-m3-001",
        sourceType: "upload",
        status: "running",
        progressPercent: 50,
        stage: "importing_notes",
        createdAt: "2026-11-23T00:00:00Z",
        updatedAt: "2026-11-23T00:00:01Z",
      },
    });
    vi.spyOn(migrationsApi, "openJobEventStream").mockImplementation(async (_jobId, handlers) => {
      handlers.onProgress({
        jobId: "job-m3-001",
        status: "completed",
        progressPercent: 100,
        stage: "completed",
      });
    });
    vi.spyOn(migrationsApi, "getReportJson").mockResolvedValue({
      data: {
        reportVersion: "1.0",
        jobId: "job-m3-001",
        status: "completed",
        startedAt: "2026-11-23T00:00:00Z",
        completedAt: "2026-11-23T00:00:02Z",
        source: {
          detectedProduct: "mymemos",
          detectedSchemaVersion: "0.28.1",
          walModeDetected: true,
          walFileProvided: false,
          walMissingWarningAcknowledged: true,
          sourceFilesVerifiedReadOnly: true,
        },
        summary: {
          notes: { sourceCount: 12, imported: 12, skippedIdempotent: 0, quarantinedOrphan: 0, skippedByPolicy: 0 },
          comments: { sourceCount: 3, imported: 3, skippedIdempotent: 0, quarantinedOrphan: 0, skippedByPolicy: 0 },
          links: { sourceCount: 2, imported: 2, skippedIdempotent: 0, quarantinedOrphan: 0, skippedByPolicy: 0 },
          attachments: { sourceCount: 4, imported: 4, skippedIdempotent: 0, quarantinedOrphan: 0, skippedByPolicy: 0 },
          reactions: { sourceCount: 5, imported: 5, skippedIdempotent: 0, quarantinedOrphan: 0, skippedByPolicy: 0 },
          shares: { sourceCount: 1, imported: 1, skippedIdempotent: 0, quarantinedOrphan: 0, skippedByPolicy: 0, importedDisabled: 1 },
          tags: { sourceCount: 6, imported: 6, skippedIdempotent: 0, quarantinedOrphan: 0, skippedByPolicy: 0 },
          tagStyles: { sourceCount: 1, imported: 1, skippedIdempotent: 0, quarantinedOrphan: 0, skippedByPolicy: 0 },
          savedFilters: { sourceCount: 1, imported: 1, skippedIdempotent: 0, quarantinedOrphan: 0, skippedByPolicy: 0 },
        },
        integrityVerification: {
          targetIntegrityCheck: "ok",
          targetForeignKeyCheckViolations: 0,
          contentHashSampleCount: 12,
          contentHashMatchedCount: 12,
          attachmentBytesVerifiedCount: 4,
          attachmentBytesMismatchCount: 0,
        },
        warnings: [],
      },
    });

    render(
      <MemoryRouter>
        <MigrationWizardPage />
      </MemoryRouter>,
    );

    // Step 1: Upload container present
    expect(screen.getByTestId("migration-step-upload")).toBeInTheDocument();

    // Select a WAL-mode .db without -wal
    const dbInput = screen.getByTestId("migration-db-input") as HTMLInputElement;
    fireEvent.change(dbInput, { target: { files: [makeWalSqliteFile()] } });

    // Non-dismissible WAL warning modal appears immediately
    const walModal = await screen.findByTestId("migration-wal-warning-modal");
    expect(walModal).toBeInTheDocument();

    const checkbox = walModal.querySelector('input[type="checkbox"]') as HTMLInputElement;
    fireEvent.click(checkbox);
    const ackButtons = walModal.querySelectorAll("button");
    fireEvent.click(ackButtons[ackButtons.length - 1]!);

    await waitFor(() => {
      expect(screen.queryByTestId("migration-wal-warning-modal")).toBeNull();
    });

    // Proceed to Step 2 Dry-Run preflight
    const step1Buttons = screen.getByTestId("migration-step-upload").querySelectorAll("button");
    fireEvent.click(step1Buttons[step1Buttons.length - 1]!);

    const dryRun = await screen.findByTestId("migration-dryrun-summary");
    expect(dryRun).toBeInTheDocument();
    expect(dryRun.textContent).toContain("0.28.1");
    expect(dryRun.textContent).toContain("old_owner");

    // Step 2 -> Step 3 -> Step 4 (SSE immediately completes)
    const dryRunButtons = dryRun.querySelectorAll("button");
    fireEvent.click(dryRunButtons[dryRunButtons.length - 1]!);

    const downloadBtn = await screen.findByTestId("migration-report-download");
    expect(downloadBtn).toBeInTheDocument();

    // Step 4 -> Step 5 Smoke Check
    const step5Btn = screen.getByRole("button", { name: /5/ });
    fireEvent.click(step5Btn);

    await waitFor(() => {
      expect(screen.getByRole("link", { name: /笔记|Notes/ })).toBeInTheDocument();
      expect(screen.getByRole("link", { name: /附件|Attachments/ })).toBeInTheDocument();
    });
  });
});
