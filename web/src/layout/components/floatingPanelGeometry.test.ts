import { describe, expect, it } from "vitest";
import { clampPanelPosition, movePanelPosition } from "./floatingPanelGeometry";

const bounds = { width: 624, height: 600, viewportWidth: 1024, viewportHeight: 768 };

describe("floating panel geometry", () => {
  it("moves by pointer delta and keeps the complete panel inside the viewport", () => {
    expect(
      movePanelPosition(
        { left: 276, top: 100 },
        { left: 300, top: 120 },
        { left: 500, top: 220 },
        { ...bounds, width: 500, height: 500 }
      )
    ).toEqual({
      left: 476,
      top: 200
    });
    expect(movePanelPosition({ left: 276, top: 100 }, { left: 300, top: 120 }, { left: 2000, top: 2000 }, bounds)).toEqual({
      left: 400,
      top: 168
    });
  });

  it("repositions a resized panel and handles viewports smaller than its minimum size", () => {
    expect(clampPanelPosition({ left: 500, top: 300 }, { ...bounds, width: 800, height: 700 })).toEqual({ left: 224, top: 68 });
    expect(
      clampPanelPosition({ left: 100, top: 100 }, { width: 400, height: 500, viewportWidth: 320, viewportHeight: 280 })
    ).toEqual({
      left: 0,
      top: 0
    });
  });
});
