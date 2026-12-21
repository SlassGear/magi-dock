import { Pixels, PixelSvg } from "./pixel";

// SG-00 Magi Dock marks: cut-corner SlassGear cartridges holding the three
// agents on an amber power bar. Claude's figure (C), Codex's terminal tile
// (X, with a prompt and blinking cursor cut out) and Antigravity's arch (A)
// stay on the exact 16×5 integer grid from Agent Workbench.
export const CLAWD = ["CCCCC", "C.C.C", "CCCCC", "CCCCC", ".C.C."];
export const TILE = ["XXXXX", "XoXXX", "XXoXX", "XoXoX", "XXXXX"];
export const ARCH = [".AA.", "A..A", "AAAA", "A..A", "A..A"];
export const BENCH = [
  "################",
  ".#............#.",
  ".#............#.",
];
export const MARK_W = 22;
export const MARK_H = 18;
export const FULL_MARK_SIZE = 32;

// Where each agent sits inside the 16-wide bench span.
const SEATS = [
  { grid: CLAWD, x: 0 },
  { grid: TILE, x: 6 },
  { grid: ARCH, x: 12 },
];

// Compact 22×18 micro-cartridge for the sidebar header: 45° top-left chamfer,
// top grip groove, top-right amber LED socket, smoked glass window with 45°
// reflection glint, and bottom gold contact fingers.
export const MICRO_CART_SHELL = [
  "....OOOOOOOOOOOOOOOOO.",
  "...OHHHHHHHHHHHHHHHHSO",
  "..OHSSOOOOOOSSSSOOOOSO",
  ".OHSSSSSSSSSSSSSOOOOSO",
  "OHOOOOOOOOOOOOOOOOOOSO",
  "OSGRGGGGGGGGGGGGGGGGSO",
  "OSRGGGGGGGGGGGGGGGGGSO",
  "OSGGGGGGGGGGGGGGGGGGSO",
  "OSGGGGGGGGGGGGGGGGGGSO",
  "OSGGGGGGGGGGGGGGGGGGSO",
  "OSGGGGGGGGGGGGGGGGGGSO",
  "OSGGGGGGGGGGGGGGGGGGSO",
  "OSGGGGGGGGGGGGGGGGGGSO",
  "OSGGGGGGGGGGGGGGGGGGSO",
  "OSOOOOOOOOOOOOOOOOOOSO",
  "OSSSSSSSSSSSSSSSSSSSSO",
  "OOSSOPOPOPOPOPOPOPSSOO",
  ".OOOOOOOOOOOOOOOOOOOO.",
];

export const MICRO_POWER_BAR = ["BBBBBBBBBBBBBBBB", ".B............B."];

// Full 32×32 SlassGear SG-00 cartridge for the pairing screen and loading
// sequence: 45° chamfer, 3 top grip grooves, 3 top-right amber status LEDs,
// smoked glass window, lower-left exposed gear, lower-right "00" engraving,
// and bottom gold edge-connector fingers.
export const FULL_CART_SHELL = [
  "................................",
  "........OOOOOOOOOOOOOOOOOOOOO...",
  ".......OHHHHHHHHHHHHHHHHHHHHSO..",
  "......OHSSOOOOOOOSOOOOOOOOOOSO..",
  ".....OHSSSSSSSSSSSOOOOOOOOOOSO..",
  "....OHSSSSOOOOOOOSOOOOOOOOOOSO..",
  "...OHSSSSSSSSSSSSSOOOOOOOOOOSO..",
  "..OHSSSSSSOOOOOOOSSSSSSSSSSSSO..",
  "..OHSSOOOOOOOOOOOOOOOOOOOOSSSO..",
  "..OSSOGGRGRGGGGGGGGGGGGGGGOSSO..",
  "..OSOGGRGRGGGGGGGGGGGGGGGGGOSO..",
  "..OSOGGRGGGGGGGGGGGGGGGGGGGOSO..",
  "..OSOGGGGGGGGGGGGGGGGGGGGGGOSO..",
  "..OSOGGGGGGGGGGGGGGGGGGGGGGOSO..",
  "..OSOGGGGGGGGGGGGGGGGGGGGGGOSO..",
  "..OSOGGGGGGGGGGGGGGGGGGGGGGOSO..",
  "..OSOGGGGGGGGGGGGGGGGGGGGGGOSO..",
  "..OSOGGGGGGGGGGGGGGGGGGGGGGOSO..",
  "..OSOGGGGGGGGGGGGGGGGGGGGGGOSO..",
  "..OSOGTGTGGGGGGHHHHHHHHHHHHOSO..",
  "..OSOGTGTGGGGGGHOOOOOOOOOOOOSO..",
  "..OSOTTTTTTGGHOSOTTTTOTTTTOSSO..",
  "..OSOTHOTTTTGOSSOTOOTOTOOTOSSO..",
  "..OSOTTOOTTTGOSSOTOOTOTOOTOSSO..",
  "..OSOTHOTTTTGOSSOTOOTOTOOTOSSO..",
  "..OSOTTTTTTGGOSSOTOOTOTOOTOSSO..",
  "..OSOGTGTGGGGOSSOTTTTOTTTTOSSO..",
  "..OSSSSSSSSSSSSSSOOOOOOOOOOSSO..",
  "..OSSSSSOPPOPPOPPOPPOPPOSSSSSO..",
  "...OSSSSOPPOPPOPPOPPOPPOSSSSO...",
  "....OOOOOOOOOOOOOOOOOOOOOOOO....",
  "................................",
];

export const FULL_POWER_BAR = ["BBBBBBBBBBBBBBBBBB", "..B............B.."];

// Stationary dark-steel dock slot for the connecting animation (36×8).
export const DOCK_SLOT = [
  ".OOOOO........................OOOOO.",
  "OHSSSO........................OSSSHO",
  "OSSSSOOOOOOOOOOOOOOOOOOOOOOOOOOSSSSO",
  "OSSHSSSSSSSSSSSSSSSSSSSSSSSSSSSSSSSO",
  "OSSSSSSSSSSSSSSSSSSSSSSSSSSSSSSSSSSO",
  "OSOOOOOOOOOOOOOOOOOOOOOOOOOOOOOOOOSO",
  ".OOOOOOOOOOOOOOOOOOOOOOOOOOOOOOOOOO.",
  "....................................",
];

const AGENT_COLORS = {
  C: "var(--cart-claude)",
  X: "var(--cart-codex)",
  A: "var(--cart-agy)",
};

const SHELL_COLORS = {
  O: "var(--cart-outline)",
  S: "var(--cart-shell)",
  H: "var(--cart-bevel)",
  G: "var(--cart-glass)",
  R: "var(--cart-glint)",
  T: "var(--cart-steel)",
  P: "var(--cart-pin)",
};

const AMBER_COLORS = {
  B: "var(--cart-amber)",
  L: "var(--cart-amber)",
};

const DIM_AMBER_COLORS = {
  B: "var(--cart-amber-dim)",
  L: "var(--cart-amber-dim)",
};

const ERROR_LED_COLORS = {
  L: "var(--destructive)",
};

// Lowercase 7-row pixel font (ascenders in rows 0-1, x-height in rows 2-6).
export const GLYPHS: Record<string, string[]> = {
  " ": ["..", "..", "..", "..", "..", "..", ".."],
  a: ["....", "....", ".##.", "...#", ".###", "#..#", ".###"],
  b: ["#...", "#...", "###.", "#..#", "#..#", "#..#", "###."],
  c: ["....", "....", ".###", "#...", "#...", "#...", ".###"],
  d: ["...#", "...#", ".###", "#..#", "#..#", "#..#", ".###"],
  e: ["....", "....", ".##.", "#..#", "####", "#...", ".###"],
  g: ["....", "....", ".##.", "#..#", ".###", "...#", ".##."],
  h: ["#...", "#...", "###.", "#..#", "#..#", "#..#", "#..#"],
  i: ["#", ".", "#", "#", "#", "#", "#"],
  k: ["#...", "#...", "#..#", "#.#.", "##..", "#.#.", "#..#"],
  m: [".....", ".....", "##.##", "#.#.#", "#.#.#", "#...#", "#...#"],
  n: ["....", "....", "###.", "#..#", "#..#", "#..#", "#..#"],
  o: ["....", "....", ".##.", "#..#", "#..#", "#..#", ".##."],
  r: ["....", "....", "#.##", "##..", "#...", "#...", "#..."],
  w: [".....", ".....", "#...#", "#...#", "#.#.#", "#.#.#", ".#.#."],
};

// The letters of a word laid out with one pixel between them, and where
// each begins.
export function wordmark(word: string): { x: number; glyph: string[] }[] {
  let x = 0;
  return [...word].map((ch) => {
    const glyph = GLYPHS[ch];
    const at = { x, glyph };
    x += glyph[0].length + 1;
    return at;
  });
}

// The three agents placed inside a cartridge's smoked glass window.
function AgentTrio({
  x,
  y,
  motion = "hop",
}: {
  x: number;
  y: number;
  motion?: "hop" | "arrive";
}) {
  return (
    <>
      {SEATS.map((seat, i) => (
        <g key={i} transform={`translate(${x + seat.x} ${y})`}>
          <g className={`px-${motion} px-${motion}-${i + 1}`}>
            <Pixels grid={seat.grid} palette={AGENT_COLORS} />
            {seat.grid === TILE && (
              <Pixels
                grid={["X"]}
                palette={AGENT_COLORS}
                x={3}
                y={3}
                className="px-cursor"
              />
            )}
          </g>
        </g>
      ))}
    </>
  );
}

// Full 32×32 cartridge body shared by LogoMark and LogoConnecting.
function FullCartridge({
  x = 0,
  y = 0,
  motion = "hop",
  animated = false,
  error = false,
}: {
  x?: number;
  y?: number;
  motion?: "hop" | "arrive";
  animated?: boolean;
  error?: boolean;
}) {
  const ledPalette = error ? ERROR_LED_COLORS : AMBER_COLORS;
  const ledPositions = [19, 22, 25];
  return (
    <g transform={x || y ? `translate(${x} ${y})` : undefined}>
      <Pixels grid={FULL_CART_SHELL} palette={SHELL_COLORS} />
      {/* Dim LED sockets & power bar underneath so stepped power-up & error
          states stay legible when lit layers turn off. */}
      {animated &&
        ledPositions.map((lx, i) => (
          <Pixels
            key={`dim-${i}`}
            grid={["LL", "LL"]}
            palette={DIM_AMBER_COLORS}
            x={lx}
            y={4}
          />
        ))}
      {ledPositions.map((lx, i) => (
        <Pixels
          key={`led-${i}`}
          grid={["LL", "LL"]}
          palette={ledPalette}
          x={lx}
          y={4}
          className={
            animated
              ? `px-led px-led-${i + 1}`
              : `px-led-flash px-led-flash-${i + 1}`
          }
        />
      ))}
      {animated && (
        <Pixels grid={FULL_POWER_BAR} palette={DIM_AMBER_COLORS} x={7} y={17} />
      )}
      <Pixels
        grid={FULL_POWER_BAR}
        palette={AMBER_COLORS}
        x={7}
        y={17}
        className={animated ? "px-power-bar" : undefined}
      />
      <AgentTrio x={8} y={11} motion={motion} />
    </g>
  );
}

// Compact micro-cartridge + "magi dock." wordmark + restrained SG-00 badge:
// the sidebar's header. 2 CSS pixels per grid pixel.
export function LogoLockup({ scale = 2 }: { scale?: number }) {
  const letters = wordmark("magi dock");
  const last = letters[letters.length - 1];
  const textX = MARK_W + 3;
  const width = textX + last.x + last.glyph[0].length + 1 + 2;
  const textY = 6;
  return (
    <span className="brand-lockup">
      <PixelSvg
        w={width}
        h={MARK_H}
        scale={scale}
        label="Magi Dock"
        className="logo"
      >
        <Pixels grid={MICRO_CART_SHELL} palette={SHELL_COLORS} />
        <Pixels grid={["LL", "LL"]} palette={DIM_AMBER_COLORS} x={17} y={2} />
        <Pixels
          grid={["LL", "LL"]}
          palette={AMBER_COLORS}
          x={17}
          y={2}
          className="px-led-flash"
        />
        <Pixels grid={MICRO_POWER_BAR} palette={AMBER_COLORS} x={3} y={12} />
        <AgentTrio x={3} y={6} />
        {letters.map((l, i) => (
          <Pixels
            key={i}
            grid={l.glyph}
            palette={{ "#": "currentColor" }}
            x={textX + l.x}
            y={textY}
          />
        ))}
        <Pixels
          grid={["BB", "BB"]}
          palette={AMBER_COLORS}
          x={width - 2}
          y={textY + 5}
        />
      </PixelSvg>
      <span className="brand-code" aria-hidden="true">
        SG-00
      </span>
    </span>
  );
}

// Enlarged 32×32 dynamic full cartridge: the pairing screen.
export function LogoMark({
  scale = 2,
  label = "Magi Dock",
}: {
  scale?: number;
  label?: string;
}) {
  return (
    <PixelSvg
      w={FULL_MARK_SIZE}
      h={FULL_MARK_SIZE}
      scale={scale}
      label={label}
      className="logo"
    >
      <FullCartridge />
    </PixelSvg>
  );
}

// Connecting to Magi Dock (Plan A): cut-corner cartridge slides into a dark-steel
// dock slot, 3 amber LEDs + power bar light up in sequence, then the 3 agents
// take their seats. In error state the cartridge rests half-ejected with slow
// red warning LEDs.
export function LogoConnecting({
  scale = 3,
  error = false,
}: {
  scale?: number;
  error?: boolean;
}) {
  return (
    <PixelSvg
      w={36}
      h={40}
      scale={scale}
      className={"logo logo-connecting px-anim" + (error ? " is-error" : "")}
    >
      <g className="px-cart-body">
        <FullCartridge x={2} y={4} motion="arrive" animated error={error} />
      </g>
      <Pixels grid={DOCK_SLOT} palette={SHELL_COLORS} x={0} y={32} />
      <Pixels
        grid={["BBBBBBBBBBBBBBBB"]}
        palette={AMBER_COLORS}
        x={10}
        y={34}
        className="px-dock-spark"
      />
    </PixelSvg>
  );
}
