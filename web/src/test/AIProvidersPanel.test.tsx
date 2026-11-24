import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { type AdminAIProvider, adminAiApi } from "@/api/niannian";
import { AIProvidersPanel } from "@/components/settings/AIProvidersPanel";

const MOCK_PROVIDERS: AdminAIProvider[] = [
  {
    id: "prov-1",
    name: "OpenAI Primary",
    providerType: "openai_compatible",
    baseUrl: "https://api.openai.com/v1",
    apiKeyHint: "sk-...9a2f",
    chatModel: "gpt-4o-mini",
    visionModel: "gpt-4o",
    sttModel: "whisper-1",
    enabled: true,
    isDefault: true,
    createdAt: "2026-11-24T00:00:00Z",
    updatedAt: "2026-11-24T00:00:00Z",
  },
];

describe("AIProvidersPanel (Admin BYOK provider CRUD, redacted hint & connectivity test)", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("renders providers with redacted apiKeyHint, tests connectivity, and creates a new provider", async () => {
    vi.spyOn(adminAiApi, "listProviders").mockResolvedValue({ data: { items: MOCK_PROVIDERS } });
    const testSpy = vi.spyOn(adminAiApi, "testProvider").mockResolvedValue({
      data: { ok: true, latencyMs: 128 },
    });
    const createSpy = vi.spyOn(adminAiApi, "createProvider").mockResolvedValue({
      data: {
        ...MOCK_PROVIDERS[0]!,
        id: "prov-2",
        name: "Anthropic Claude",
        providerType: "anthropic",
        baseUrl: "https://api.anthropic.com",
        apiKeyHint: "sk-ant-...1234",
        isDefault: false,
      },
    });

    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <AIProvidersPanel />
      </QueryClientProvider>,
    );

    const row = await screen.findByTestId("admin-ai-provider-prov-1");
    expect(row.textContent).toContain("OpenAI Primary");
    expect(row.textContent).toContain("sk-...9a2f");

    // Click Test Connection button
    const testBtn = row.querySelector("button")!;
    fireEvent.click(testBtn);
    await waitFor(() => {
      expect(testSpy).toHaveBeenCalledWith("prov-1");
    });

    // Open Add form and create a provider
    fireEvent.click(screen.getByTestId("admin-ai-add-btn"));
    const form = screen.getByTestId("admin-ai-provider-form");
    const inputs = form.querySelectorAll("input");
    fireEvent.change(inputs[0]!, { target: { value: "Anthropic Claude" } });
    fireEvent.change(inputs[1]!, { target: { value: "https://api.anthropic.com" } });
    fireEvent.change(inputs[2]!, { target: { value: "sk-ant-secret-key" } });
    fireEvent.submit(form);

    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          name: "Anthropic Claude",
          baseUrl: "https://api.anthropic.com",
          apiKey: "sk-ant-secret-key",
        }),
      );
    });
  });
});
