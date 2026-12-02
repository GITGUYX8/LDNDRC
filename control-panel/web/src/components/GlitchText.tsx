import { useEffect, useState } from "react";

/**
 * Text that briefly decomposes into noise and resolves again. Two modes:
 *
 * - hover: scrambling loops while the text is hovered (decode, hold, blank)
 * - idle: a short burst every few seconds, for the record's display name
 *
 * The animation is text-only — no glow, no shadow, no font change. The real
 * string stays in the accessibility tree via a visually hidden copy, so the
 * scramble is never announced to screen readers.
 */

const DEFAULT_RUNES = "▚▞▖▗░▒▓#%*+=-:/.\\|";
const HOVER_DECODE = 18;
const HOVER_HOLD = 20;
const HOVER_BLANK = 3;
const HOVER_CYCLE = HOVER_DECODE + HOVER_HOLD + HOVER_BLANK;
const HOVER_TICK = 80;
const BURST_STEPS = 5;
const BURST_TICK = 55;
const IDLE_GAP = 6200;

function runeFrom(set: string): string {
  return set[Math.floor(Math.random() * set.length)];
}

function scramble(text: string, progress: number, runes: string): string {
  if (progress >= 1) return text;
  const chars = Array.from(text);
  const cut = Math.floor(progress * chars.length);
  return chars.map((ch, i) => (i < cut || ch === " " ? ch : runeFrom(runes))).join("");
}

export function GlitchText({
  text,
  idle = false,
  runes = DEFAULT_RUNES,
  className,
}: {
  text: string;
  idle?: boolean;
  runes?: string;
  className?: string;
}) {
  const [hovering, setHovering] = useState(false);
  const [hoverFrame, setHoverFrame] = useState(0);
  const [burst, setBurst] = useState<number | null>(null);

  useEffect(() => {
    if (!hovering) {
      setHoverFrame(0);
      return;
    }
    const id = window.setInterval(
      () => setHoverFrame((f) => (f + 1) % HOVER_CYCLE),
      HOVER_TICK,
    );
    return () => window.clearInterval(id);
  }, [hovering]);

  useEffect(() => {
    if (!idle || hovering) {
      setBurst(null);
      return;
    }
    let stopped = false;
    let timer = 0;

    const burstOnce = () => {
      let step = 0;
      const tick = () => {
        if (stopped) return;
        step += 1;
        if (step <= BURST_STEPS) {
          setBurst(step);
          timer = window.setTimeout(tick, BURST_TICK);
        } else {
          setBurst(null);
          timer = window.setTimeout(burstOnce, IDLE_GAP);
        }
      };
      tick();
    };

    timer = window.setTimeout(burstOnce, 1800);
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [idle, hovering]);

  const progress = hovering
    ? hoverFrame < HOVER_DECODE
      ? hoverFrame / HOVER_DECODE
      : hoverFrame < HOVER_DECODE + HOVER_HOLD
        ? 1
        : 0
    : burst != null
      ? burst / BURST_STEPS
      : null;

  const display = progress == null ? text : scramble(text, progress, runes);

  return (
    <span
      className={className}
      onMouseEnter={() => setHovering(true)}
      onMouseLeave={() => setHovering(false)}
    >
      <span aria-hidden="true">{display}</span>
      <span className="sr-only">{text}</span>
    </span>
  );
}
