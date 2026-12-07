/**
 * LDNDRC node-graph glyphs — the platform's own identity marks, replacing
 * borrowed scripts. Every glyph is a fragment of a ROS node graph drawn in
 * the hairline stroke style: nodes are dots, edges are 1px lines.
 */

function GlyphBase({ children, size = 20 }: { children: React.ReactNode; size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {children}
    </svg>
  );
}

/** One node: a single filled dot. */
export function GlyphOne({ size }: { size?: number }) {
  return (
    <GlyphBase size={size}>
      <circle cx="12" cy="12" r="3.4" fill="currentColor" stroke="none" />
    </GlyphBase>
  );
}

/** Two nodes joined — the talker/listener pair. */
export function GlyphTwo({ size }: { size?: number }) {
  return (
    <GlyphBase size={size}>
      <circle cx="5.5" cy="12" r="2.6" fill="currentColor" stroke="none" />
      <circle cx="18.5" cy="12" r="2.6" />
      <path d="M8.2 12h7.3" />
    </GlyphBase>
  );
}

/** Three-node triangle — a small system with a hub. */
export function GlyphTriangle({ size }: { size?: number }) {
  return (
    <GlyphBase size={size}>
      <circle cx="12" cy="5.5" r="2.4" fill="currentColor" stroke="none" />
      <circle cx="6" cy="17" r="2.4" />
      <circle cx="18" cy="17" r="2.4" />
      <path d="M10.7 7.6 7.4 15M13.3 7.6l3.3 7.4M8.4 17h7.2" />
    </GlyphBase>
  );
}

/** Four-node ring — the full robot loop (sensors → compute → actuators). */
export function GlyphRing({ size }: { size?: number }) {
  return (
    <GlyphBase size={size}>
      <circle cx="12" cy="4.5" r="2.2" />
      <circle cx="19.5" cy="12" r="2.2" fill="currentColor" stroke="none" />
      <circle cx="12" cy="19.5" r="2.2" />
      <circle cx="4.5" cy="12" r="2.2" />
      <path d="M13.7 6.1l4.1 4.2M17.3 13.7l-3.7 4.2M10.3 17.9l-4-4.2M6.2 10.3l4-4.2" />
    </GlyphBase>
  );
}

/** The cluster master: a filled hub wired to two member nodes. */
export function GlyphCluster({ size }: { size?: number }) {
  return (
    <GlyphBase size={size}>
      <circle cx="12" cy="12" r="3.2" fill="currentColor" stroke="none" />
      <circle cx="19" cy="6" r="2.2" />
      <circle cx="19" cy="18" r="2.2" />
      <circle cx="5" cy="12" r="2.2" />
      <path d="M14.8 10.4l2.7-2.7M14.8 13.6l2.7 2.7M7.2 12h2.4" />
    </GlyphBase>
  );
}

/** A host laptop: the machine that runs the cluster master. */
export function GlyphServer({ size }: { size?: number }) {
  return (
    <GlyphBase size={size}>
      <rect x="4.5" y="5" width="15" height="6" rx="1" />
      <rect x="4.5" y="13" width="15" height="6" rx="1" />
      <path d="M7.5 8h.01M7.5 16h.01" strokeWidth="2.2" />
    </GlyphBase>
  );
}

/** A guest laptop: a machine waiting at the gate. */
export function GlyphLaptop({ size }: { size?: number }) {
  return (
    <GlyphBase size={size}>
      <rect x="5.5" y="6" width="13" height="8.5" rx="1" />
      <path d="M3.5 17.5h17l-1.2-2H4.7z" fill="currentColor" stroke="none" />
    </GlyphBase>
  );
}

/**
 * The record-page constellation: a ROS computation graph that reads like
 * a circuit. `live` makes the hub node pulse (session ready).
 */
export function GraphConstellation({ live }: { live: boolean }) {
  return (
    <svg
      viewBox="0 0 320 300"
      className={`record__graph${live ? " record__graph--live" : ""}`}
      role="img"
      aria-label={live ? "Session live" : "Session offline"}
    >
      {/* edges */}
      <line className="record__edge record__edge--draw" x1="70" y1="70" x2="160" y2="150" />
      <line className="record__edge record__edge--draw" x1="250" y1="60" x2="160" y2="150" />
      <line className="record__edge record__edge--draw" x1="160" y1="150" x2="80" y2="230" />
      <line className="record__edge record__edge--draw" x1="160" y1="150" x2="250" y2="235" />
      <line className="record__edge record__edge--draw" x1="80" y1="230" x2="250" y2="235" />
      {/* outer nodes */}
      <circle className="record__node" cx="70" cy="70" r="10" />
      <circle className="record__node" cx="250" cy="60" r="10" />
      <circle className="record__node" cx="80" cy="230" r="10" />
      <circle className="record__node" cx="250" cy="235" r="10" />
      {/* hub: the user's workspace */}
      <circle className="record__node record__node--hub" cx="160" cy="150" r="16" />
      <circle className="record__hub-dot" cx="160" cy="150" r="5" />
      <text className="record__graph-label" x="160" y="196" textAnchor="middle">
        /home
      </text>
    </svg>
  );
}
