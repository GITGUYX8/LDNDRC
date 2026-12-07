import type { CSSProperties } from "react";
import type { JoinNode } from "../api";
import { GlyphCluster, GlyphLaptop, GlyphServer } from "./glyphs";

/**
 * The admit map: the cluster master sits on a dashed trunk and every
 * laptop that has asked to join hangs off it as a node on a straight
 * wire. Pending requests pulse orange and auto-open their approval
 * card; joined laptops settle green with a check badge; denied and
 * expired requests dim out. Positions are deterministic (two columns
 * of rows) so wires never tangle no matter how the fleet grows.
 */

const HUB = { x: 9, y: 50 };
const COLS = [43, 76];

function slotFor(index: number, rows: number) {
  const col = index % COLS.length;
  const row = Math.floor(index / COLS.length);
  const y =
    rows === 1 ? 50 : 16 + (row * 68) / Math.max(rows - 1, 1);
  return { x: COLS[col], y };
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

function AdmitCard({
  node,
  busy,
  denying,
  reason,
  flip,
  style,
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
  flip: boolean;
  style: CSSProperties;
  onApprove: () => void;
  onDenyStart: () => void;
  onDenyCancel: () => void;
  onReason: (v: string) => void;
  onDeny: () => void;
  onClose: () => void;
}) {
  const actionable = node.status === "pending" || node.status === "expired";
  return (
    <article
      className={`admitcard${flip ? " admitcard--flip" : ""}`}
      style={style}
      role="dialog"
      aria-label={`Join request from ${node.hostname}`}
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
        <span className="admitcard__role">{isGuest(node.hostname) ? "guest" : "host"}</span>
        <span className={`admitcard__chip admitcard__chip--${node.status}`}>
          {statusWord(node.status)}
        </span>
        {node.pull_state && (
          <span className={`admitcard__chip admitcard__chip--${node.pull_state === "warm" ? "joined" : "pending"}`}>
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
      {actionable &&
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
      {node.status === "approved" && !actionable && (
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
  onDenyStart: (id: string) => void;
  onDenyCancel: () => void;
  onReason: (v: string) => void;
  onDeny: (id: string) => void;
}) {
  const rows = Math.max(1, Math.ceil(nodes.length / COLS.length));
  const height = Math.max(380, rows * 140 + 80);
  const selected = nodes.find((n) => n.id === selectedId) ?? null;

  // Slots are assigned in join order so a node keeps its place between
  // polls instead of jumping when the API reorders the list.
  const ordered = [...nodes].sort(
    (a, b) =>
      a.requested_at.localeCompare(b.requested_at) || a.id.localeCompare(b.id),
  );
  const slots = ordered.map((n, i) => ({ node: n, slot: slotFor(i, rows), index: i }));

  return (
    <div
      className="admitmap"
      style={{ height }}
      onClick={(e) => {
        if (e.target === e.currentTarget) onSelect("");
      }}
    >
      <svg
        className="admitmap__wires"
        width="100%"
        height="100%"
        aria-hidden="true"
      >
        {/* the trunk the master sits on */}
        <line
          className="admitmap__trunk"
          x1={`${HUB.x}%`}
          y1={`${HUB.y}%`}
          x2="96%"
          y2={`${HUB.y}%`}
          vectorEffect="non-scaling-stroke"
        />
        {slots.map(({ node, slot, index }) => (
          <line
            key={node.id}
            className={`admitmap__wire admitmap__wire--${node.status}${
              selectedId === node.id ? " admitmap__wire--hot" : ""
            }`}
            style={{ "--i": index } as CSSProperties}
            x1={`${HUB.x}%`}
            y1={`${HUB.y}%`}
            x2={`${slot.x}%`}
            y2={`${slot.y}%`}
            vectorEffect="non-scaling-stroke"
          />
        ))}
      </svg>

      {/* the master every laptop wants to reach */}
      <div className="admitmap__hub" style={{ left: `${HUB.x}%`, top: `${HUB.y}%` }}>
        <span className="admitmap__glyph">
          <GlyphCluster size={19} />
        </span>
        <span className="admitmap__name">cluster master</span>
        <span className="admitmap__caption mono">hari · ldndrc</span>
      </div>

      {slots.map(({ node, slot, index }) => {
        const isGuest = node.hostname.toLowerCase().startsWith("guest");
        return (
          <button
            key={node.id}
            type="button"
            className={`admitmap__node admitmap__node--${node.status}${
              selectedId === node.id ? " admitmap__node--open" : ""
            }`}
            style={{ left: `${slot.x}%`, top: `${slot.y}%`, "--i": index } as CSSProperties}
            aria-pressed={selectedId === node.id}
            onClick={() => onSelect(selectedId === node.id ? "" : node.id)}
          >
            <span className="admitmap__glyph">
              {isGuest ? <GlyphLaptop size={19} /> : <GlyphServer size={19} />}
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
              {isGuest ? "guest" : "host"} · {statusWord(node.status)}
            </span>
          </button>
        );
      })}

      {selected && (
        <AdmitCard
          node={selected}
          busy={busyId === selected.id}
          denying={denyFor === selected.id}
          reason={denyReason}
          flip={selected ? slotFor(ordered.indexOf(selected), rows).y > 60 : false}
          style={(() => {
            const s = slotFor(ordered.indexOf(selected), rows);
            return {
              left: `clamp(8px, calc(${s.x}% - 26px), calc(100% - 352px))`,
              top: s.y > 60 ? `calc(${s.y}% - 34px)` : `calc(${s.y}% + 34px)`,
              transform: s.y > 60 ? "translateY(-100%)" : undefined,
            };
          })()}
          onApprove={() => onApprove(selected.id)}
          onDenyStart={() => onDenyStart(selected.id)}
          onDenyCancel={onDenyCancel}
          onReason={onReason}
          onDeny={() => onDeny(selected.id)}
          onClose={() => onSelect("")}
        />
      )}
    </div>
  );
}
