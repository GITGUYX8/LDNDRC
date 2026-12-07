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
 * The admit board: a pannable canvas (Excalidraw-style) with the cluster
 * master at its anchor and every laptop that asked to join scattered
 * around it on curved wires. Pending requests glow orange, open their
 * approval card on click, and offer approve/deny icons on hover; machines
 * that are already part of the cluster show their information on hover.
 */

const BOARD = { w: 1720, h: 780 };
const HUB = { x: 190, y: 400 };
const CHIP_R = 24;

/**
 * Hand-tuned scatter: loose rows of varied spacing around the hub with
 * enough clearance that chips and labels never crowd, mirroring the
 * organic spacing of a whiteboard sketch rather than a grid. The band is
 * sized so the initial viewport shows nearly all of it vertically; the
 * rest of the canvas is a drag away.
 */
const SLOTS: Array<{ x: number; y: number }> = [
  // Ordered so small fleets scatter across the whole canvas; the rest of
  // the slots only fill in as the fleet grows.
  { x: 430, y: 350 },
  { x: 740, y: 620 },
  { x: 960, y: 210 },
  { x: 450, y: 600 },
  { x: 1240, y: 170 },
  { x: 700, y: 420 },
  { x: 1470, y: 260 },
  { x: 1020, y: 590 },
  { x: 700, y: 170 },
  { x: 1310, y: 400 },
  { x: 420, y: 240 },
  { x: 1520, y: 530 },
  { x: 480, y: 480 },
  { x: 1150, y: 480 },
];

/** Golden-angle spiral for fleets that outgrow the hand-tuned slots. */
function proceduralSlot(i: number) {
  const angle = i * 2.39996;
  const r = 620 + ((i * 53) % 160);
  const x = HUB.x + Math.cos(angle) * r;
  const y = HUB.y + Math.sin(angle) * r * 0.62;
  return {
    x: Math.min(Math.max(x, 130), BOARD.w - 150),
    y: Math.min(Math.max(y, 90), BOARD.h - 110),
  };
}

function slotFor(i: number) {
  return SLOTS[i] ?? proceduralSlot(i);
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
 * Curved wire hub→node. The bend bends away from any node sitting too
 * close to the straight line, so wires never cut through a chip.
 */
function wirePath(
  from: { x: number; y: number },
  to: { x: number; y: number },
  index: number,
  others: Array<{ x: number; y: number }>,
): string {
  const dx = to.x - from.x;
  const dy = to.y - from.y;
  const len = Math.hypot(dx, dy) || 1;
  const nx = -dy / len;
  const ny = dx / len;
  const mx = (from.x + to.x) / 2;
  const my = (from.y + to.y) / 2;

  let blocker: { x: number; y: number } | null = null;
  let blockerDist = Infinity;
  for (const o of others) {
    const t = ((o.x - from.x) * dx + (o.y - from.y) * dy) / (len * len);
    if (t <= 0.08 || t >= 0.92) continue;
    const px = from.x + dx * t;
    const py = from.y + dy * t;
    const d = Math.hypot(o.x - px, o.y - py);
    if (d < 110 && d < blockerDist) {
      blocker = o;
      blockerDist = d;
    }
  }
  const magnitude = blocker
    ? Math.min(150, Math.max(70, 160 - blockerDist))
    : 74;
  const side = blocker
    ? -Math.sign((blocker.x - mx) * nx + (blocker.y - my) * ny) || 1
    : index % 2 === 0
      ? 1
      : -1;
  const cx = mx + nx * magnitude * side;
  const cy = my + ny * magnitude * side;

  // Trim both ends so wires stop at the chip rims, not their centres.
  const hl = Math.hypot(cx - from.x, cy - from.y) || 1;
  const sx = from.x + ((cx - from.x) / hl) * (CHIP_R + 5);
  const sy = from.y + ((cy - from.y) / hl) * (CHIP_R + 5);
  const tl = Math.hypot(to.x - cx, to.y - cy) || 1;
  const ex = to.x - ((to.x - cx) / tl) * (CHIP_R + 3);
  const ey = to.y - ((to.y - cy) / tl) * (CHIP_R + 3);
  return `M ${sx.toFixed(1)} ${sy.toFixed(1)} Q ${cx.toFixed(1)} ${cy.toFixed(1)} ${ex.toFixed(1)} ${ey.toFixed(1)}`;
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
  return (
    <article
      className="admitcard"
      role="dialog"
      aria-label={`Join request from ${node.hostname}`}
      onPointerDown={(e) => e.stopPropagation()}
    >
      <button
        type="button"
        className="admitcard__close"
        aria-label="Close details"
        onClick={onClose}
      >
        ×
      </button>
      <p className="admitcard__kicker mono">
        <span className="admitcard__role">
          {isGuest(node.hostname) ? "guest" : "host"}
        </span>
        <span className={`admitcard__chip admitcard__chip--${node.status}`}>
          {statusWord(node.status)}
        </span>
        {node.pull_state && (
          <span
            className={`admitcard__chip admitcard__chip--${
              node.pull_state === "warm" ? "joined" : "pending"
            }`}
          >
            {node.pull_state === "warm"
              ? "image ready"
              : node.pull_state === "failed"
                ? "image failed"
                : "image pulling"}
          </span>
        )}
      </p>
      <h3 className="admitcard__title">{node.hostname}</h3>
      <dl className="facts admitcard__facts">
        <div>
          <dt>Specs</dt>
          <dd>
            {node.os}/{node.arch} · {node.cpu} CPU · {node.ram_gb}GB
            {node.gpu ? ` · ${node.gpu}` : ""}
          </dd>
        </div>
        <div>
          <dt>Node name</dt>
          <dd className="mono">{node.node_name}</dd>
        </div>
        <div>
          <dt>Requested</dt>
          <dd className="mono">
            {new Date(node.requested_at).toLocaleString()}
          </dd>
        </div>
        {node.reason && (
          <div>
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
  const [vp, setVp] = useState({ w: 960, h: 480 });
  const [pan, setPan] = useState({ x: 0, y: 0 });
  const [dragging, setDragging] = useState(false);
  const drag = useRef<{ px: number; py: number; ox: number; oy: number } | null>(
    null,
  );

  // Pannable canvas: measure the viewport, then hang the board so the
  // master sits about a sixth from the left, vertically centred.
  useLayoutEffect(() => {
    const measure = () => {
      const el = viewportRef.current;
      if (!el) return;
      const w = el.clientWidth;
      const h = el.clientHeight;
      setVp({ w, h });
      setPan(clampPan({ x: w * 0.16 - HUB.x, y: h / 2 - HUB.y }, w, h));
    };
    measure();
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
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
  const placed = ordered.map((n, i) => ({ node: n, slot: slotFor(i) }));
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
          {placed.map(({ node, slot }, i) => (
            <path
              key={node.id}
              className={`admitmap__wire admitmap__wire--${node.status}${
                selectedId === node.id ? " admitmap__wire--hot" : ""
              }`}
              style={{ "--i": i } as CSSProperties}
              d={wirePath(
                HUB,
                slot,
                i,
                placed
                  .filter((p) => p.node.id !== node.id)
                  .map((p) => p.slot),
              )}
            />
          ))}
        </svg>

        {/* the master every laptop wants to reach */}
        <div
          className="admitmap__hub"
          style={{ left: HUB.x, top: HUB.y }}
        >
          <span className="admitmap__glyph admitmap__glyph--hub">
            <GlyphCluster size={21} />
          </span>
          <span className="admitmap__name">cluster master</span>
          <span className="admitmap__caption mono">hari · ldndrc</span>
        </div>

        {placed.map(({ node, slot }, i) => {
          const guest = isGuest(node.hostname);
          const open = selectedId === node.id;
          return (
            <div
              key={node.id}
              className={`admitmap__slot${
                showsInfo(node.status) ? " admitmap__slot--info" : ""
              }${open ? " admitmap__slot--open" : ""}${
                slot.y > BOARD.h * 0.58 ? " admitmap__slot--low" : ""
              }`}
              style={{ left: slot.x, top: slot.y, "--i": i } as CSSProperties}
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
                className={`admitmap__node admitmap__node--${node.status}${
                  open ? " admitmap__node--open" : ""
                }`}
                style={{ "--i": i } as CSSProperties}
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
        onClick={() =>
          setPan(clampPan({ x: vp.w * 0.16 - HUB.x, y: vp.h / 2 - HUB.y }, vp.w, vp.h))
        }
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
