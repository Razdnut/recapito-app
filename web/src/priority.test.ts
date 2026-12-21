import { describe, expect, it } from "vitest";
import { PRIORITY_LEVELS, priorityLabel } from "./priority";

// Intent: Piece 1 foundation check verifying the web scaffold builds and shares
// the 5-level mapped priority contract documented in docs/message-model.md.
describe("priority levels", () => {
  it("maps every documented internal priority level to its display label and rank", () => {
    expect(PRIORITY_LEVELS.min.numeric).toBe(1);
    expect(PRIORITY_LEVELS.low.numeric).toBe(2);
    expect(PRIORITY_LEVELS.default.numeric).toBe(3);
    expect(PRIORITY_LEVELS.high.numeric).toBe(4);
    expect(PRIORITY_LEVELS.urgent.numeric).toBe(5);
    expect(priorityLabel("urgent")).toBe("Urgent");
    expect(priorityLabel("default")).toBe("Default");
  });
});
