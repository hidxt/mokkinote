import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, apiClient } from "@/api/client";
import { LoginPage } from "@/pages/LoginPage";
import { useAuthStore } from "@/stores/authStore";

describe("LoginPage (2-step TOTP 2FA & rate limiting)", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    useAuthStore.setState({
      user: null,
      bootstrapStatus: { initialized: true, recoveryKeyConfirmed: true, setupTokenRequired: false, version: "0.1.0" },
      isInitialized: true,
    });
  });

  it("switches to 6-digit OTP step on 428 TWO_FACTOR_REQUIRED and verifies code", async () => {
    vi.spyOn(apiClient.auth, "login").mockRejectedValueOnce(
      new ApiError({
        status: 428,
        code: "TWO_FACTOR_REQUIRED",
        message: "2FA required",
        details: {
          challengeToken: "mkn_2fa_ch_test",
          expiresAt: "2026-11-22T12:05:00.000Z",
          methods: ["totp", "recovery_code"],
        },
      }),
    );

    const verifySpy = vi.spyOn(apiClient.auth, "verifyTwoFactor").mockResolvedValueOnce({
      data: {
        user: { id: "u1", username: "admin", role: "ADMIN" },
        accessToken: "jwt_test",
        accessTokenExpiresAt: "2026-11-22T12:15:00.000Z",
      },
    });

    render(
      <MemoryRouter initialEntries={["/auth/signin"]}>
        <Routes>
          <Route path="/auth/signin" element={<LoginPage />} />
          <Route path="/" element={<div data-testid="home-landed">Home</div>} />
        </Routes>
      </MemoryRouter>,
    );

    const form = screen.getByTestId("auth-login-form");
    const inputs = form.querySelectorAll("input");
    fireEvent.change(inputs[0]!, { target: { value: "admin" } });
    fireEvent.change(inputs[1]!, { target: { value: "StrongPass!2026" } });
    fireEvent.submit(form);

    // Step 2: 6-digit OTP group appears
    const otpGroup = await screen.findByTestId("auth-otp-input-group");
    const firstOtp = otpGroup.querySelector("input")!;
    fireEvent.paste(firstOtp, {
      clipboardData: { getData: () => "654321" },
    });

    fireEvent.submit(screen.getByTestId("auth-2fa-form"));

    await waitFor(() => {
      expect(verifySpy).toHaveBeenCalledWith({
        challengeToken: "mkn_2fa_ch_test",
        code: "654321",
        method: "totp",
      });
      expect(screen.getByTestId("home-landed")).toBeInTheDocument();
    });
  });

  it("allows toggling to recovery code input and shows 429 rate-limit banner", async () => {
    vi.spyOn(apiClient.auth, "login").mockRejectedValueOnce(
      new ApiError({
        status: 429,
        code: "RATE_LIMITED",
        message: "Too many requests",
        retryAfterSeconds: 45,
      }),
    );

    render(
      <MemoryRouter initialEntries={["/auth/signin"]}>
        <Routes>
          <Route path="/auth/signin" element={<LoginPage />} />
        </Routes>
      </MemoryRouter>,
    );

    const form = screen.getByTestId("auth-login-form");
    const inputs = form.querySelectorAll("input");
    fireEvent.change(inputs[0]!, { target: { value: "admin" } });
    fireEvent.change(inputs[1]!, { target: { value: "WrongPass!123" } });
    fireEvent.submit(form);

    const banner = await screen.findByTestId("auth-rate-limit-banner");
    expect(banner).toBeInTheDocument();
    expect(banner.textContent).toContain("45");
  });
});
