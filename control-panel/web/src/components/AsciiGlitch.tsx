import { useEffect, useMemo, useState } from "react";

/**
 * A dithered-bust fragment re-encoded as monospace glyphs. The sculpture
 * itself is the hover target; this is the "scan" that resolves out of noise
 * when the specimen is inspected. No glow, no blend — plain ink characters.
 */
export const BUST_ASCII = `               :-
           -**++=*
      .-   +*++****
      %#+-=+**#**+*=
      ..:-=*=:
    -:-. -+.
   -==-.:*-   ::      :
   =..   +:  .        ::.
       :+++++       :--#%-
      +#+++=+=.   =*+::=*==
      .=+=::-=---+++:::-+:#-
       -=. ...:-==- :==:=:*#
       .:=:..::::   -::::.:*+
       ..::.-:..  ::
           .     -+=.       :+:
                -:          .:-=:
                                :
                                 :
                 :           .=. ..
                :-. .::...::::--.:
                 :- .  .....:::.
                  :-.        .:
                     .     :=-:
                            .`;

const RUNES = "▚▞▖▗░▒▓#%*+=-:/.\\|";
const DECODE_FRAMES = 24;
const HOLD_FRAMES = 26;
const BLANK_FRAMES = 4;
const CYCLE = DECODE_FRAMES + HOLD_FRAMES + BLANK_FRAMES;
const TICK_MS = 95;

function rune(): string {
  return RUNES[Math.floor(Math.random() * RUNES.length)];
}

function scramble(text: string, progress: number): string {
  const chars = Array.from(text);
  const cut = Math.floor(progress * chars.length);
  return chars
    .map((ch, i) => (i < cut || ch === " " ? ch : rune()))
    .join("");
}

export function AsciiGlitch({
  art,
  label,
  active,
}: {
  art: string;
  label: string;
  active: boolean;
}) {
  const lines = useMemo(() => art.split("\n"), [art]);
  const total = useMemo(() => lines.reduce((n, line) => n + line.length, 0), [lines]);
  const [frame, setFrame] = useState(0);

  useEffect(() => {
    if (!active) {
      setFrame(0);
      return;
    }
    const id = window.setInterval(() => setFrame((f) => (f + 1) % CYCLE), TICK_MS);
    return () => window.clearInterval(id);
  }, [active]);

  if (!active) return null;

  const progress =
    frame < DECODE_FRAMES
      ? frame / DECODE_FRAMES
      : frame < DECODE_FRAMES + HOLD_FRAMES
        ? 1
        : 0;
  const shown = progress * total;

  let seen = 0;
  const rendered = lines.map((line) =>
    Array.from(line)
      .map((ch) => {
        const index = seen++;
        if (index < shown) return ch;
        return ch === " " ? " " : rune();
      })
      .join(""),
  );

  return (
    <div className="record__ascii" aria-hidden="true">
      <pre className="record__ascii-art">{rendered.join("\n")}</pre>
      <p className="record__ascii-label">
        {scramble(label.toUpperCase(), Math.min(1, progress * 1.7))}
      </p>
    </div>
  );
}
