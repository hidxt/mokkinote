import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, apiClient } from "@/api/client";
import { BootstrapPage } from "@/pages/BootstrapPage";
import { useAuthStore } from "@/stores/authStore";

describe("BootstrapPage (3-step admin setup & recovery key confirmation)", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    useAuthStore.setState({
      user: null,
      bootstrapStatus: {
        initialized: false,
        recoveryKeyConfirmed: false,
        setupTokenRequired: true,
        version: "0.1.0",
      },
      isInitialized: true,
    });
  });

  it("completes 3-step setup flow and requires recovery key checkbox before final submit", async () => {
    const initSpy = vi.spyOn(apiClient.bootstrap, "init").mockResolvedValueOnce({
      data: {
        user: { id: "admin-1", username: "owner", displayName: "Owner", role: "ADMIN" },
        accessToken: "jwt_bootstrap",
        accessTokenExpiresAt: "2026-11-22T12:15:00.000Z",
        recoveryKey: "MOKKI-RECOV-1111-2222-AABBCCDD",
        recoveryKeyFingerprint: "sha256:abcdef1234567890",
        recoveryKeyAcknowledgementRequired: true,
      },
    });

    const ackSpy = vi.spyOn(apiClient.bootstrap, "acknowledgeRecovery").mockResolvedValueOnce({
      data: { recoveryKeyConfirmed: true },
    });

    render(
      <MemoryRouter initialEntries={["/setup"]}>
        <Routes>
          <Route path="/setup" element={<BootstrapPage />} />
          <Route path="/" element={<div data-testid="workspace-ready">Workspace</div>} />
        </Routes>
      </MemoryRouter>,
    );

    // Step 1: Setup Token & Admin Credentials
    fireEvent.change(screen.getByTestId("setup-token-input"), { target: { value: "mkn_setup_token_123" } });
    fireEvent.change(screen.getByTestId("setup-username-input"), { target: { value: "owner" } });
    fireEvent.change(screen.getByTestId("setup-password-input"), { target: { value: "StrongPassword!2026" } });
    const allInputs = document.querySelectorAll('input[type="password"]');
    fireEvent.change(allInputs[1]!, { target: { value: "StrongPassword!2026" } });
    fireEvent.submit(screen.getByTestId("setup-token-input").closest("form")!);

    // Step 2: Site Title & Timezone -> submit init
    const tzSelect = await screen.findByLabelText(/时区|Timezone/i);
    fireEvent.submit(tzSelect.closest("form")!);

    await waitFor(() => {
      expect(initSpy).toHaveBeenCalledTimes(1);
    });

    // Step 3: Recovery key confirmation gate
    const ackCheckbox = await screen.findByTestId("setup-recovery-ack-checkbox");
    const submitBtn = screen.getByTestId("setup-submit-btn");
    expect(submitBtn).toBeDisabled();

    fireEvent.change(screen.getByTestId("setup-recovery-verify-input"), { target: { value: "AABBCCDD" } });
    expect(submitBtn).toBeDisabled();

    fireEvent.click(ackCheckbox);
    expect(submitBtn).not.toBeDisabled();

    fireEvent.click(submitBtn);

    await waitFor(() => {
      expect(ackSpy).toHaveBeenCalledWith({ recoveryKeyChecksum: "AABBCCDD" });
      expect(screen.getByTestId("workspace-ready")).toBeInTheDocument();
    });
  });

  it("redirects to /auth/signin if backend returns 410 BOOTSTRAP_LOCKED", async () => {
    vi.spyOn(apiClient.bootstrap, "init").mockRejectedValueOnce(
      new ApiError({
        status: 410,
        code: "BOOTSTRAP_LOCKED",
        message: "Already initialized",
      }),
    );

    render(
      <MemoryRouter initialEntries={["/setup"]}>
        <Routes>
          <Route path="/setup" element={<BootstrapPage />} />
          <Route path="/auth/signin" element={<div data-testid="signin-redirected">SignIn</div>} />
        </Routes>
      </MemoryRouter>,
    );

    fireEvent.change(screen.getByTestId("setup-token-input"), { target: { value: "tok" } });
    fireEvent.change(screen.getByTestId("setup-username-input"), { target: { value: "owner" } });
    fireEvent.change(screen.getByTestId("setup-password-input"), { target: { value: "StrongPassword!2026" } });
    const allInputs = document.querySelectorAll('input[type="password"]');
    fireEvent.change(allInputs[1]!, { target: { value: "StrongPassword!2026" } });
    fireEvent.submit(screen.getByTestId("setup-token-input").closest("form")!);

    const tzSelect = await screen.findByLabelText(/时区|Timezone/i);
    fireEvent.submit(tzSelect.closest("form")!);

    await waitFor(() => {
      expect(screen.getByTestId("signin-redirected")).toBeInTheDocument();
    });
  });
});
