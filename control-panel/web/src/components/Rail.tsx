import { Link } from "react-router-dom";
import type { View } from "../hooks";

/**
 * Icon rail with SVG glyphs and hover descriptions (CSS tooltip via
 * data-tip). Inline SVG instead of font glyphs: renders identically on
 * every student laptop, and stroke icons match the hairline aesthetic.
 */

function icon(path: React.ReactNode) {
  return (
    <svg
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.6"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {path}
    </svg>
  );
}

const ICONS = {
  code: icon(
    <>
      <path d="M8 6 3.5 12 8 18" />
      <path d="m16 6 4.5 6L16 18" />
      <path d="m13.5 5-3 14" />
    </>,
  ),
  sim: icon(
    <>
      <rect x="5" y="10" width="14" height="9" rx="2" />
      <path d="M12 10V6.5" />
      <circle cx="12" cy="5" r="1.4" />
      <circle cx="9.2" cy="14" r="0.6" fill="currentColor" />
      <circle cx="14.8" cy="14" r="0.6" fill="currentColor" />
    </>,
  ),
  split: icon(
    <>
      <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
      <path d="M12 4.5v15" />
      <path d="M6.5 8.5h3M6.5 11.5h3" />
    </>,
  ),
  desktop: icon(
    <>
      <rect x="3" y="4.5" width="18" height="12.5" rx="2" />
      <path d="M9.5 20.5h5M12 17v3.5" />
    </>,
  ),
  reconnect: icon(
    <>
      <path d="M20 12a8 8 0 1 1-2.34-5.66" />
      <path d="M20 3v4h-4" />
    </>,
  ),
  cheatsheet: icon(
    <>
      <path d="M4 19.5V5.5A2.5 2.5 0 0 1 6.5 3H20v15H6.5A2.5 2.5 0 0 0 4 20.5z" />
      <path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20" />
      <path d="M9 7.5h7" />
    </>,
  ),
};

/** Icon rail duplicating the view switcher for muscle memory. */
export function Rail({
  view,
  dropped,
  onReconnect,
}: {
  view: View;
  dropped: boolean;
  onReconnect: () => void;
}) {
  return (
    <nav className="rail" aria-label="Workspace tools">
      <Link
        to="/app?view=code"
        className={`rail__btn${view === "code" ? " rail__btn--active" : ""}`}
        data-tip="Workspace 1 · code-server IDE"
        aria-label="Code"
        aria-current={view === "code" ? "page" : undefined}
      >
        {ICONS.code}
      </Link>
      <Link
        to="/app?view=sim"
        className={`rail__btn${view === "sim" ? " rail__btn--active" : ""}`}
        data-tip="Workspace 2 · Gazebo simulation"
        aria-label="Sim"
        aria-current={view === "sim" ? "page" : undefined}
      >
        {ICONS.sim}
      </Link>
      <Link
        to="/app?view=split"
        className={`rail__btn${view === "split" ? " rail__btn--active" : ""}`}
        data-tip="Workspace 3 · code and sim side by side"
        aria-label="Split"
        aria-current={view === "split" ? "page" : undefined}
      >
        {ICONS.split}
      </Link>
      <span className="rail__sep" aria-hidden="true" />
      <a
        className="rail__btn"
        href="/desktop"
        target="_blank"
        rel="noreferrer"
        data-tip="Full desktop · RViz, rqt (new tab)"
        aria-label="Desktop, opens in new tab"
      >
        {ICONS.desktop}
      </a>
      <Link
        to="/cheatsheet"
        className="rail__btn"
        data-tip="Cheat sheet · day-one commands"
        aria-label="Cheat sheet"
      >
        {ICONS.cheatsheet}
      </Link>
      <span className="rail__spacer" aria-hidden="true" />
      <button
        type="button"
        className={`rail__btn${dropped ? " rail__btn--alert" : ""}`}
        data-tip={dropped ? "A stream dropped — click to reconnect" : "Reconnect streams"}
        aria-label="Reconnect streams"
        onClick={onReconnect}
      >
        {ICONS.reconnect}
        {dropped && <span className="rail__badge" aria-hidden="true">!</span>}
      </button>
    </nav>
  );
}
