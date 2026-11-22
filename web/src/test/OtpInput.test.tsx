import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it } from "vitest";
import { OtpInput } from "@/components/ui/OtpInput";

function ControlledOtp({ initial = "" }: { initial?: string }) {
  const [code, setCode] = useState(initial);
  return (
    <div>
      <OtpInput value={code} onChange={setCode} />
      <output data-testid="otp-value">{code}</output>
    </div>
  );
}

describe("OtpInput", () => {
  it("renders 6 segmented text/numeric inputs and never uses type=number", () => {
    render(<ControlledOtp />);
    const group = screen.getByTestId("auth-otp-input-group");
    const inputs = group.querySelectorAll("input");
    expect(inputs).toHaveLength(6);
    for (const input of inputs) {
      expect(input.getAttribute("type")).toBe("text");
      expect(input.getAttribute("inputmode")).toBe("numeric");
      expect(input.getAttribute("pattern")).toBe("[0-9]*");
    }
  });

  it("supports pasting a 6-digit code with leading zero preserved", () => {
    render(<ControlledOtp />);
    const firstInput = screen.getByLabelText("Digit 1 of 6");
    fireEvent.paste(firstInput, {
      clipboardData: {
        getData: () => "012345",
      },
    });
    expect(screen.getByTestId("otp-value")).toHaveTextContent("012345");
  });

  it("filters non-digits and handles backspace navigation", () => {
    render(<ControlledOtp initial="12" />);
    const thirdInput = screen.getByLabelText("Digit 3 of 6");
    fireEvent.change(thirdInput, { target: { value: "a" } });
    expect(screen.getByTestId("otp-value")).toHaveTextContent("12");

    fireEvent.keyDown(thirdInput, { key: "Backspace" });
    expect(screen.getByTestId("otp-value")).toHaveTextContent("1");
  });
});
