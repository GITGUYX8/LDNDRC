import { Link, NavLink } from "react-router-dom";
import { useAuth } from "../auth";
import { useElapsed } from "../hooks";
import type { Session } from "../api";
import type { View } from "../hooks";
import mark from "../assets/mark.png";

const VIEWS: { view: View; num: string; label: string; title: string }[] = [
  { view: "code", num: "1", label: "Code", title: "Workspace 1: code-server" },
  { view: "sim", num: "2", label: "Sim", title: "Workspace 2: Gazebo sim" },
  { view: "split", num: "3", label: "Split", title: "Workspace 3: code and sim side by side" },
];

export function TopBar({
  session,
  view,
  onStop,
}: {
  session: Session | null;
  view: View;
  onStop: () => void;
}) {
  const { username, logout } = useAuth();
  const elapsed = useElapsed(session?.createdAt);
  const ready = session?.status === "ready";
  return (
    <header className="topbar">
      <div className="topbar__left">
        <span className="brand" aria-label="LDNDRC home">
          <Link to="/launch"><img className="brand__mark" src={mark} alt="" aria-hidden="true" /> LDNDRC</Link>
        </span>
        <nav className="topbar__nav" aria-label="Primary navigation">
          <NavLink to="/launch">Workspace</NavLink>
          <NavLink to="/cheatsheet">Cheat&nbsp;sheet</NavLink>
          <NavLink to="/admin">Admin</NavLink>
        </nav>
        <nav className="views" aria-label="Workspace view">
          {VIEWS.map(({ view: v, num, label, title }) => (
            <NavLink
              key={v}
              className={({ isActive }) =>
                `views__btn${isActive && v === view ? " views__btn--active" : ""}`
              }
              to={`/app?view=${v}`}
              title={title}
            >
              <span className="views__num" aria-hidden="true">{num}</span>
              <span>{label}</span>
            </NavLink>
          ))}
        </nav>
      </div>
      <div className="topbar__right">
        <span className={`status ${ready ? "status--ok" : "status--busy"}`}>
          <span
            className="status__dot"
            aria-hidden="true"
          />
          {session ? (ready ? "Ready" : session.status) : "No session"}
          {session && (
            <span className="status__timer mono">{elapsed}</span>
          )}
        </span>
        <a
          className="btn btn--ghost desktop-link"
          href="/desktop"
          target="_blank"
          rel="noreferrer"
          title="Open full desktop stream in a new tab"
        >
          <span aria-hidden="true">▦</span>
          <span className="desktop-link__label">Desktop</span>
        </a>
        {session && session.status !== "stopping" && (
          <button type="button" className="btn btn--danger-ghost" onClick={onStop}>
            ⏻ Stop
          </button>
        )}
        <span className="user" title={username}>
          <span className="user__name">{username}</span>
          <Link className="btn btn--ghost user__admin" to="/admin" title="Instructor console">
            Admin
          </Link>
          <button
            type="button"
            className="btn btn--ghost"
            onClick={logout}
            aria-label="Sign out"
          >
            Sign out
          </button>
        </span>
      </div>
    </header>
  );
}
