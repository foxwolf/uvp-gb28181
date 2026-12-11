export interface PanelPosition {
  left: number;
  top: number;
}

export interface PanelBounds {
  width: number;
  height: number;
  viewportWidth: number;
  viewportHeight: number;
}

export function clampPanelPosition(position: PanelPosition, bounds: PanelBounds): PanelPosition {
  return {
    left: Math.max(0, Math.min(position.left, Math.max(0, bounds.viewportWidth - bounds.width))),
    top: Math.max(0, Math.min(position.top, Math.max(0, bounds.viewportHeight - bounds.height)))
  };
}

export function movePanelPosition(
  origin: PanelPosition,
  pointerOrigin: PanelPosition,
  pointer: PanelPosition,
  bounds: PanelBounds
): PanelPosition {
  return clampPanelPosition(
    {
      left: origin.left + pointer.left - pointerOrigin.left,
      top: origin.top + pointer.top - pointerOrigin.top
    },
    bounds
  );
}
