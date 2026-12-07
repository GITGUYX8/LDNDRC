import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type PointerEvent as ReactPointerEvent,
} from "react";
import type { JoinNode } from "../api";
import { GlyphCluster, GlyphLaptop, GlyphServer } from "./glyphs";

/**
 * The admit board: a Watch-Dogs-style canvas. The cluster master is the
 * centrepiece — a segmented ring showing the fleet mix — with machines
 * scattered radially around it on road-style routes. Every category has
 * its own dedicated colour: hosts bone, guests orange, joined/approved
 * green, rejected ash rust. Pending machines pulse, offer approve/deny
 * on hover, and open a dossier card; cluster members show their dossier
 * on hover.
 */

const BOARD = { w: 1720, h: 900 };
const HUB = { x: 860, y: 450 };
const RING_R = 62; // where routes leave the master ring
const CHIP_R = 24;

/** Category colours (Ryoku signal palette extension). */
const SIG = {
  host: "var(--sig-host)",
  guest: "var(--sig-guest)",
  ok: "var(--ok)",
  reject: "var(--sig-reject)",
  pending: "var(--accent)",
};

function statusColor(status: JoinNode["status"]): string {
  switch (status) {
    case "joined":
    case "approved":
      return SIG.ok;
    case "denied":
      return SIG.reject;
    case "pending":
    case "expired":
      return SIG.pending;
  }
}

function statusWord(status: JoinNode["status"]): string {
  switch (status) {
    case "pending":
      return "awaiting approval";
    case "approved":
      return "approved";
    case "joined":
      return "joined";
    case "denied":
      return "denied";
    case "expired":
      return "expired";
  }
}

function isGuest(hostname: string): boolean {
  return hostname.toLowerCase().startsWith("guest");
}

function actionable(status: JoinNode["status"]): boolean {
  return status === "pending" || status === "expired";
}

function showsInfo(status: JoinNode["status"]): boolean {
  return status === "joined" || status === "approved";
}

/**
 * Radial slots: (angle°, radius) around the master, squashed vertically
 * to fit the wide viewport. Ordered so small fleets ring the hub evenly
 * (like the skills wheel) instead of filling one quadrant.
 */
const SLOTS: Array<{ a: number; r: number }> = [
  { a: 90, r: 280 },
  { a: 260, r: 620 },
  { a: 198, r: 450 },
  { a: 234, r: 280 },
  { a: 60, r: 620 },
  { a: 270, r: 450 },
  { a: 306, r: 280 },
  { a: 150, r: 620 },
  { a: 54, r: 450 },
  { a: 18, r: 280 },
  { a: 350, r: 620 },
  { a: 126, r: 450 },
  { a: 162, r: 280 },
  { a: 342, r: 450 },
];

function slotFor(i: number) {
  const s = SLOTS[i] ?? {
    a: 40 + i * 47,
    r: 280 + 170 * ((i * 7) % 3),
  };
  const rad = (s.a * Math.PI) / 180;
  return {
    x: HUB.x + Math.cos(rad) * s.r,
    y: HUB.y + Math.sin(rad) * s.r * 0.62,
  };
}

/**
 * Road-style route: hub ring → elbow junction → chip edge, with the
 * elbow pushed off-axis so routes read like map roads, not rays.
 */
function wireRoute(
  from: { x: number; y: number },
  to: { x: number; y: number },
  index: number,
): { d: string; junction: { x: number; y: number } } {
  const dx = to.x - from.x;
  const dy = to.y - from.y;
  const len = Math.hypot(dx, dy) || 1;
  const ux = dx / len;
  const uy = dy / len;
  const sx = from.x + ux * (RING_R + 6);
  const sy = from.y + uy * (RING_R + 6);
  const side = index % 2 === 0 ? 1 : -1;
  const jx = sx + ux * len * 0.52 - uy * 34 * side;
  const jy = sy + uy * len * 0.52 + ux * 34 * side;
  const tl = Math.hypot(to.x - jx, to.y - jy) || 1;
  const ex = to.x - ((to.x - jx) / tl) * (CHIP_R + 3);
  const ey = to.y - ((to.y - jy) / tl) * (CHIP_R + 3);
  return {
    d: `M ${sx.toFixed(1)} ${sy.toFixed(1)} L ${jx.toFixed(1)} ${jy.toFixed(1)} L ${ex.toFixed(1)} ${ey.toFixed(1)}`,
    junction: { x: jx, y: jy },
  };
}

function clampPan(
  p: { x: number; y: number },
  vw: number,
  vh: number,
): { x: number; y: number } {
  const cx = vw / 2 - BOARD.w / 2;
  const cy = vh / 2 - BOARD.h / 2;
  const spanX = Math.max((BOARD.w - vw) / 2, 0) + 80;
  const spanY = Math.max((BOARD.h - vh) / 2, 0) + 80;
  return {
    x: Math.min(Math.max(p.x, cx - spanX), cx + spanX),
    y: Math.min(Math.max(p.y, cy - spanY), cy + spanY),
  };
}

/** The master's segmented ring: one arc per fleet category. */
function MasterRing({ nodes }: { nodes: JoinNode[] }) {
  const R = 50;
  const C = 2 * Math.PI * R;
  const buckets: Array<{ color: string; n: number }> = [
    { color: SIG.ok, n: nodes.filter((n) => n.status === "joined").length },
    { color: "var(--ink)", n: nodes.filter((n) => n.status === "approved").length },
    { color: SIG.pending, n: nodes.filter((n) => actionable(n.status)).length },
    { color: SIG.reject, n: nodes.filter((n) => n.status === "denied").length },
  ].filter((b) => b.n > 0);
  const total = buckets.reduce((sum, b) => sum + b.n, 0) || 1;
  const gap = buckets.length > 1 ? 5 : 0;
  let offset = 0;
  return (
    <svg className="admitmap__ring-svg" viewBox="0 0 128 128" aria-hidden="true">
      <circle
        cx="64"
        cy="64"
        r={R}
        fill="none"
        stroke="color-mix(in srgb, var(--ink) 10%, transparent)"
        strokeWidth="10"
      />
      {buckets.map((b, i) => {
        const frac = b.n / total;
        const dash = Math.max(frac * C - gap, 2);
        const el = (
          <circle
            key={i}
            cx="64"
            cy="64"
            r={R}
            fill="none"
            stroke={b.color}
            strokeWidth="10"
            strokeDasharray={`${dash.toFixed(1)} ${(C - dash).toFixed(1)}`}
            strokeDashoffset={(-offset).toFixed(1)}
            transform="rotate(-90 64 64)"
          />
        );
        offset += frac * C;
        return el;
      })}
    </svg>
  );
}

function NodeCard({
  node,
  busy,
  denying,
  reason,
  onApprove,
  onDenyStart,
  onDenyCancel,
  onReason,
  onDeny,
  onClose,
}: {
  node: JoinNode;
  busy: boolean;
  denying: boolean;
  reason: string;
  onApprove: () => void;
  onDenyStart: () => void;
  onDenyCancel: () => void;
  onReason: (v: string) => void;
  onDeny: () => void;
  onClose: () => void;
}) {
  const canAct = actionable(node.status);
  const guest = isGuest(node.hostname);
  const sig = statusColor(node.status);
  return (
    <article
      className="admitcard"
      role="dialog"
      aria-label={`Join request from ${node.hostname}`}
      onPointerDown={(e) => e.stopPropagation()}
    >
      <header className="admitcard__head" style={{ "--sig": sig } as CSSProperties}>
        {guest ? <GlyphLaptop size={15} /> : <GlyphServer size={15} />}
        <span className="admitcard__status mono">{statusWord(node.status)}</span>
        <span className="admitcard__roletag mono">{guest ? "guest" : "host"}</span>
        {node.pull_state && (
          <span className="admitcard__roletag mono">
            {node.pull_state === "warm"
              ? "image ready"
              : node.pull_state === "failed"
                ? "image failed"
                : "image pulling"}
          </span>
        )}
      </header>
      <button
        type="button"
        className="admitcard__close"
        aria-label="Close details"
        onClick={onClose}
      >
        ×
      </button>
      <h3 className="admitcard__title">{node.hostname}</h3>
      <dl className="admitcard__rows">
        <div className="admitcard__row">
          <dt>Specs</dt>
          <dd>
            {node.os}/{node.arch} · {node.cpu} CPU · {node.ram_gb}GB
            {node.gpu ? ` · ${node.gpu}` : ""}
          </dd>
        </div>
        <div className="admitcard__row">
          <dt>Node name</dt>
          <dd className="mono">{node.node_name}</dd>
        </div>
        <div className="admitcard__row">
          <dt>Requested</dt>
          <dd className="mono">
            {new Date(node.requested_at).toLocaleString()}
          </dd>
        </div>
        {node.reason && (
          <div className="admitcard__row">
            <dt>Reason</dt>
            <dd>{node.reason}</dd>
          </div>
        )}
      </dl>
      {canAct &&
        (denying ? (
          <div className="stack admitcard__actions">
            <input
              className="input"
              type="text"
              placeholder="Reason (optional)"
              value={reason}
              onChange={(e) => onReason(e.target.value)}
              aria-label="Deny reason"
            />
            <span className="row">
              <button
                type="button"
                className="btn btn--danger"
                disabled={busy}
                onClick={onDeny}
              >
                Deny
              </button>
              <button
                type="button"
                className="btn btn--ghost"
                onClick={onDenyCancel}
              >
                Cancel
              </button>
            </span>
          </div>
        ) : (
          <div className="row admitcard__actions">
            <button
              type="button"
              className="btn btn--primary"
              disabled={busy}
              onClick={onApprove}
            >
              Approve
            </button>
            {node.status === "pending" && (
              <button
                type="button"
                className="btn btn--danger-ghost"
                disabled={busy}
                onClick={onDenyStart}
              >
                Deny…
              </button>
            )}
          </div>
        ))}
      {node.status === "approved" && !canAct && (
        <p className="muted small admitcard__note">
          Approved — waiting for the laptop to poll for its join token.
        </p>
      )}
      {node.status === "joined" && (
        <p className="muted small admitcard__note">
          {node.pull_state === "warm"
            ? "On the cluster with the session image ready."
            : "On the cluster. Session image warms on first use."}
        </p>
      )}
      {node.status === "denied" && (
        <p className="muted small admitcard__note">Denied — it cannot join.</p>
      )}
    </article>
  );
}

export function AdmitMap({
  nodes,
  busyId,
  denyFor,
  denyReason,
  selectedId,
  onSelect,
  onApprove,
  onQuickApprove,
  onQuickDeny,
  onDenyStart,
  onDenyCancel,
  onReason,
  onDeny,
}: {
  nodes: JoinNode[];
  busyId: string;
  denyFor: string;
  denyReason: string;
  selectedId: string;
  onSelect: (id: string) => void;
  onApprove: (id: string) => void;
  onQuickApprove: (id: string) => void;
  onQuickDeny: (id: string) => void;
  onDenyStart: (id: string) => void;
  onDenyCancel: () => void;
  onReason: (v: string) => void;
  onDeny: (id: string) => void;
}) {
  const viewportRef = useRef<HTMLDivElement>(null);
  const [vp, setVp] = useState({ w: 960, h: 560 });
  const [pan, setPan] = useState({ x: 0, y: 0 });
  const [dragging, setDragging] = useState(false);
  const drag = useRef<{ px: number; py: number; ox: number; oy: number } | null>(
    null,
  );
  const centerPan = (w: number, h: number) =>
    clampPan({ x: w / 2 - HUB.x, y: h / 2 - HUB.y }, w, h);

  // Pannable canvas: measure the viewport, then hang the board with the
  // master centred, skills-wheel style.
  useLayoutEffect(() => {
    const measure = () => {
      const el = viewportRef.current;
      if (!el) return;
      const w = el.clientWidth;
      const h = el.clientHeight;
      setVp({ w, h });
      setPan(centerPan(w, h));
    };
    measure();
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Wheel pans the board like a canvas; must be non-passive to stop the
  // page scrolling underneath.
  useEffect(() => {
    const el = viewportRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      setPan((p) =>
        clampPan({ x: p.x - e.deltaX, y: p.y - e.deltaY }, vp.w, vp.h),
      );
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [vp.w, vp.h]);

  function onBoardPointerDown(e: ReactPointerEvent<HTMLDivElement>) {
    if (drag.current) return;
    drag.current = { px: e.clientX, py: e.clientY, ox: pan.x, oy: pan.y };
    e.currentTarget.setPointerCapture(e.pointerId);
    setDragging(true);
  }
  function onBoardPointerMove(e: ReactPointerEvent<HTMLDivElement>) {
    const d = drag.current;
    if (!d) return;
    setPan(
      clampPan(
        { x: d.ox + (e.clientX - d.px), y: d.oy + (e.clientY - d.py) },
        vp.w,
        vp.h,
      ),
    );
  }
  function endDrag() {
    drag.current = null;
    setDragging(false);
  }

  // Slots are assigned in join order (sorted by request time) so a node
  // keeps its place between polls instead of jumping when the API
  // reorders the list.
  const ordered = [...nodes].sort(
    (a, b) =>
      a.requested_at.localeCompare(b.requested_at) || a.id.localeCompare(b.id),
  );
  const placed = ordered.map((n, i) => ({ node: n, slot: slotFor(i), index: i }));
  const selected = nodes.find((n) => n.id === selectedId) ?? null;

  return (
    <div
      ref={viewportRef}
      className={`admitmap${dragging ? " admitmap--dragging" : ""}`}
      onPointerDown={onBoardPointerDown}
      onPointerMove={onBoardPointerMove}
      onPointerUp={endDrag}
      onPointerCancel={endDrag}
    >
      <div
        className="admitboard"
        style={{ transform: `translate(${pan.x}px, ${pan.y}px)` }}
      >
        <svg
          className="admitmap__wires"
          width={BOARD.w}
          height={BOARD.h}
          viewBox={`0 0 ${BOARD.w} ${BOARD.h}`}
          aria-hidden="true"
        >
          {placed.map(({ node, slot }, i) => {
            const route = wireRoute(HUB, slot, i);
            return (
              <g key={node.id}>
                <path
                  className={`admitmap__wire admitmap__wire--${node.status}${
                    selectedId === node.id ? " admitmap__wire--hot" : ""
                  }`}
                  style={{ "--i": i } as CSSProperties}
                  d={route.d}
                />
                <circle
                  className={`admitmap__junction admitmap__wire--${node.status}`}
                  cx={route.junction.x}
                  cy={route.junction.y}
                  r="2.5"
                />
              </g>
            );
          })}
        </svg>

        {/* the master every laptop wants to reach */}
        <div className="admitmap__hub" style={{ left: HUB.x, top: HUB.y }}>
          <span className="admitmap__ring">
            <MasterRing nodes={nodes} />
            <span className="admitmap__ring-label">
              <span className="admitmap__name">cluster master</span>
              <span className="admitmap__caption mono">
                {nodes.length} on the net
              </span>
            </span>
          </span>
        </div>

        {placed.map(({ node, slot, index }) => {
          const guest = isGuest(node.hostname);
          const open = selectedId === node.id;
          // Dossier sits beside the chip on the side pointing away from
          // the master, clamped to the visible board, and pushed clear of
          // the master ring when the chip orbits close to it.
          const sideRight =
            slot.x > HUB.x + 8
              ? true
              : slot.x < HUB.x - 8
                ? false
                : slot.y > HUB.y;
          const visLeft = -pan.x + 12;
          const visRight = -pan.x + vp.w - 12;
          const visTop = -pan.y + 12;
          const visBottom = -pan.y + vp.h - 12;
          // left:50% puts the card's near edge on the chip centre; the
          // translate then offsets it by the 70px gap plus its own width.
          let cardCenterX = slot.x + (sideRight ? 235 : -235);
          const wantY = Math.min(
            Math.max(slot.y, visTop + 148),
            visBottom - 148,
          );
          const cardShiftY = Math.round(wantY - slot.y);
          cardCenterX = Math.min(
            Math.max(cardCenterX, visLeft + 175),
            visRight - 175,
          );
          // the ring stays readable: shove the card out of its orbit
          const overlapsRing =
            Math.abs(wantY - HUB.y) < 212 &&
            cardCenterX > HUB.x - 240 &&
            cardCenterX < HUB.x + 240;
          if (overlapsRing) {
            cardCenterX =
              cardCenterX >= HUB.x ? HUB.x + 240 : HUB.x - 240;
            cardCenterX = Math.min(
              Math.max(cardCenterX, visLeft + 175),
              visRight - 175,
            );
          }
          const cardShiftX = Math.round(
            cardCenterX - slot.x - (sideRight ? 235 : -235),
          );
          return (
            <div
              key={node.id}
              className={`admitmap__slot${
                showsInfo(node.status) ? " admitmap__slot--info" : ""
              }${open ? " admitmap__slot--open" : ""}${
                sideRight ? " admitmap__slot--right" : " admitmap__slot--left"
              }`}
              style={
                {
                  left: slot.x,
                  top: slot.y,
                  "--i": index,
                  "--card-shift": `${cardShiftY}px`,
                  "--card-shift-x": `${cardShiftX}px`,
                } as CSSProperties
              }
              onPointerDown={(e) => e.stopPropagation()}
            >
              {actionable(node.status) && (
                <span className="admitmap__quick">
                  <button
                    type="button"
                    className="admitmap__quickbtn admitmap__quickbtn--ok"
                    title={`Approve ${node.hostname}`}
                    aria-label={`Approve ${node.hostname}`}
                    disabled={busyId === node.id}
                    onPointerDown={(e) => e.stopPropagation()}
                    onClick={(e) => {
                      e.stopPropagation();
                      onQuickApprove(node.id);
                    }}
                  >
                    ✓
                  </button>
                  <button
                    type="button"
                    className="admitmap__quickbtn admitmap__quickbtn--bad"
                    title={`Deny ${node.hostname}`}
                    aria-label={`Deny ${node.hostname}`}
                    disabled={busyId === node.id}
                    onPointerDown={(e) => e.stopPropagation()}
                    onClick={(e) => {
                      e.stopPropagation();
                      onQuickDeny(node.id);
                    }}
                  >
                    ✕
                  </button>
                </span>
              )}
              <button
                type="button"
                className={`admitmap__node admitmap__node--${
                  guest ? "guest" : "host"
                } admitmap__node--${node.status}${
                  open ? " admitmap__node--open" : ""
                }`}
                style={{ "--i": index } as CSSProperties}
                aria-pressed={open}
                onClick={() => onSelect(open ? "" : node.id)}
              >
                <span className="admitmap__glyph">
                  {guest ? <GlyphLaptop size={19} /> : <GlyphServer size={19} />}
                  {node.status === "joined" && (
                    <span className="admitmap__badge" aria-hidden="true">
                      ✓
                    </span>
                  )}
                  {node.pull_state === "warm" && (
                    <span className="admitmap__badge" aria-hidden="true">
                      ◈
                    </span>
                  )}
                </span>
                <span className="admitmap__name">{node.hostname}</span>
                <span className="admitmap__caption mono">
                  {guest ? "guest" : "host"} · {statusWord(node.status)}
                </span>
              </button>
              <NodeCard
                node={node}
                busy={busyId === node.id}
                denying={denyFor === node.id}
                reason={denyReason}
                onApprove={() => onApprove(node.id)}
                onDenyStart={() => onDenyStart(node.id)}
                onDenyCancel={onDenyCancel}
                onReason={onReason}
                onDeny={() => onDeny(node.id)}
                onClose={() => onSelect("")}
              />
            </div>
          );
        })}
      </div>

      <button
        type="button"
        className="admitmap__recenter mono"
        onClick={() => setPan(centerPan(vp.w, vp.h))}
      >
        ⌖ recenter
      </button>
      {selected && (
        <span className="sr-only" aria-live="polite">
          Selected {selected.hostname} — {statusWord(selected.status)}
        </span>
      )}
    </div>
  );
}
