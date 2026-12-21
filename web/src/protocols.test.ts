import { describe, expect, it } from "vitest";
import { endpointFor, exampleFor, PROTOCOLS } from "./protocols";

// Addresses per docs/compatibility-matrix.md: ntfy by topic, Gotify at /message,
// Discord and Slack formats with the secret as the last path segment.
describe("protocol addresses", () => {
  const s = "https://push.example.com";
  it("builds each protocol's address", () => {
    expect(endpointFor("ntfy", s, "c", "alerts")).toBe("https://push.example.com/alerts");
    expect(endpointFor("gotify", s, "c")).toBe("https://push.example.com/message");
    expect(endpointFor("discord", s, "c")).toBe("https://push.example.com/hooks/discord/c");
    expect(endpointFor("slack", s, undefined)).toBe("https://push.example.com/hooks/slack/<credential>");
  });
  it("puts the credential where each protocol expects it", () => {
    expect(exampleFor("ntfy", s, "c", "alerts")).toContain("Authorization: Bearer c");
    expect(exampleFor("gotify", s, "c")).toContain("X-Gotify-Key: c");
    expect(exampleFor("discord", s, "c")).toContain("/hooks/discord/c");
  });
  it("lists fields for every protocol", () => {
    for (const p of PROTOCOLS) expect(p.fields.length).toBeGreaterThan(0);
  });
});
