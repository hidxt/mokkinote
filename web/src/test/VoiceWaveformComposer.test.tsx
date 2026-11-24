import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { VoiceWaveformComposer } from "@/components/niannian/VoiceWaveformComposer";

describe("VoiceWaveformComposer (Plan A Whisper + Web Speech fallback + typing switch)", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    delete (window as unknown as Record<string, unknown>).SpeechRecognition;
    delete (window as unknown as Record<string, unknown>).webkitSpeechRecognition;
  });

  it("switches to typing mode and sends a text message", async () => {
    const onSend = vi.fn().mockResolvedValue(undefined);
    render(<VoiceWaveformComposer sttConfigured={false} onSendMessage={onSend} />);

    fireEvent.click(screen.getByTestId("niannian-switch-typing-btn"));
    const form = screen.getByTestId("niannian-typing-form");
    const input = form.querySelector("input")!;
    fireEvent.change(input, { target: { value: "今晚月色真美" } });
    fireEvent.submit(form);

    await waitFor(() => {
      expect(onSend).toHaveBeenCalledWith("今晚月色真美", "text");
    });
  });

  it("falls back seamlessly to browser SpeechRecognition when sttConfigured=false", async () => {
    let instance: {
      onresult: ((ev: unknown) => void) | null;
      onend: (() => void) | null;
      start: () => void;
      stop: () => void;
    } | null = null;

    class MockSpeechRecognition {
      lang = "";
      continuous = false;
      interimResults = false;
      onresult: ((ev: unknown) => void) | null = null;
      onerror: ((ev: unknown) => void) | null = null;
      onend: (() => void) | null = null;
      constructor() {
        instance = this;
      }
      start() {
        this.onresult?.({
          results: [{ isFinal: true, 0: { transcript: "语音记录今天的晚风" } }],
        });
      }
      stop() {
        this.onend?.();
      }
    }

    (window as unknown as Record<string, unknown>).SpeechRecognition = MockSpeechRecognition;
    const onSend = vi.fn().mockResolvedValue(undefined);

    render(<VoiceWaveformComposer sttConfigured={false} onSendMessage={onSend} />);

    fireEvent.click(screen.getByTestId("niannian-voice-toggle-btn"));
    expect(screen.getByTestId("niannian-voice-capsule").getAttribute("data-recording")).toBe("true");
    expect(screen.getByTestId("niannian-voice-notice")).toBeInTheDocument();

    // Stop recognition -> delivers transcript with inputMode="voice"
    fireEvent.click(screen.getByTestId("niannian-voice-toggle-btn"));
    expect(instance).not.toBeNull();
    await waitFor(() => {
      expect(onSend).toHaveBeenCalledWith("语音记录今天的晚风", "voice");
    });
  });

  it("gracefully switches to typing with clear notice when browser lacks SpeechRecognition", async () => {
    render(<VoiceWaveformComposer sttConfigured={false} onSendMessage={vi.fn()} />);

    fireEvent.click(screen.getByTestId("niannian-voice-toggle-btn"));

    expect(await screen.findByTestId("niannian-typing-form")).toBeInTheDocument();
    expect(screen.getByTestId("niannian-voice-notice")).toBeInTheDocument();
  });
});
