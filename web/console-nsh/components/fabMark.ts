// The Fab's registration marks (components/ui.tsx, `Fab`): two arcs just outside the round button,
// at its top left and bottom right, concentric with it, so the gap between a mark and the button is
// the same along the whole mark. Each is ONE open stroke on a canvas of its own, which no join can
// part (FT157).

/**
 * The marks' measures, in points: the button's diameter, the marks' outer edge `gap` outside the
 * button, their stroke width, and the `sweep` of each arc in degrees. At 72 degrees a mark is about
 * 38pt long and ends 9 degrees short of the button's top and side, so the two read as two corners
 * of a frame, not as a broken ring.
 */
export const FAB_MARK = { button: 52, gap: 5, stroke: 1, sweep: 72 } as const;

/** The radius of a mark's centre line, from the button's centre: 26 + 4.5 = 30.5pt. */
export const FAB_MARK_RADIUS = FAB_MARK.button / 2 + FAB_MARK.gap - FAB_MARK.stroke / 2;
/**
 * The side of each mark's square canvas (31pt): from `FAB_MARK.gap` outside the button's box to the
 * button's centre, which is the canvas's inner corner.
 */
export const FAB_MARK_SIZE = FAB_MARK.button / 2 + FAB_MARK.gap;

export type FabMarkCorner = "start" | "end";

/** An arc in its canvas's points: its centre, and the angles it runs between clockwise, in radians. */
export type MarkArc = { x: number; y: number; radius: number; from: number; to: number };

/**
 * The arc of the top-left (`start`) or bottom-right (`end`) mark in its own canvas: centred on the
 * button, its middle on the button's diagonal. The end mark is the start mark turned half round the
 * button.
 */
export function fabMarkArc(corner: FabMarkCorner): MarkArc {
  const centre = corner === "start" ? FAB_MARK_SIZE : 0;
  const middle = corner === "start" ? 225 : 45;
  const radians = (degrees: number) => (degrees * Math.PI) / 180;
  return { x: centre, y: centre, radius: FAB_MARK_RADIUS, from: radians(middle - FAB_MARK.sweep / 2), to: radians(middle + FAB_MARK.sweep / 2) };
}

/** The drawing calls a mark makes (`CanvasRenderingContext2D`'s, as a test can record them). */
export type MarkContext = {
  beginPath(): void;
  arc(x: number, y: number, radius: number, startAngle: number, endAngle: number): void;
  stroke(): void;
  lineWidth: unknown;
  lineCap: unknown;
  strokeStyle: unknown;
};

/** Draws one mark as a single stroke of `color`, with nothing filled. */
export function drawFabMark(cx: MarkContext, corner: FabMarkCorner, color: string) {
  const arc = fabMarkArc(corner);
  cx.beginPath();
  cx.arc(arc.x, arc.y, arc.radius, arc.from, arc.to);
  cx.lineWidth = FAB_MARK.stroke;
  cx.lineCap = "butt";
  cx.strokeStyle = color;
  cx.stroke();
}
