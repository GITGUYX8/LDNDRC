import { useCallback, useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useNavigate } from "react-router-dom";
import {
  createSession,
  deleteSession,
  getOverview,
  getSession,
  listSessions,
  type Overview,
  type Session,
} from "../api";
import { GlyphOne, GlyphRing, GlyphTwo } from "../components/glyphs";
import { AsciiGlitch, BUST_ASCII } from "../components/AsciiGlitch";
import statueUrl from "../assets/statue.jpg";
import { Stepper, stepsFor } from "../components/Stepper";
import { useElapsed } from "../hooks";
import { ToastStack, useToasts } from "../components/Toast";
import { currentTheme, useWebGL } from "../webgl";

type Phase = "loading" | "none" | "creating" | "live" | "error";

function isActive(s: Session): boolean {
  return s.status !== "stopped" && s.status !== "error";
}

function relTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const diff = Date.now() - d.getTime();
  const mins = Math.round(diff / 60000);
  if (mins < 60) return `${Math.max(1, mins)}m`;
  const hours = Math.round(mins / 60);
  if (hours < 48) return `${hours}h`;
  return `${Math.round(hours / 24)}d`;
}

function duration(s: Session): string {
  const ms = new Date(s.updatedAt).getTime() - new Date(s.createdAt).getTime();
  if (!Number.isFinite(ms) || ms < 0) return "—";
  const mins = Math.max(1, Math.round(ms / 60000));
  if (mins < 90) return `${mins}m`;
  const h = Math.floor(mins / 60);
  return `${h}h${mins % 60 ? ` ${mins % 60}m` : ""}`;
}

function fmtDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleDateString(undefined, { day: "numeric", month: "short" });
}

/**
 * The student record page — "who am I on this platform". Session history,
 * pod shape, GPU/WebGL reality, theme, host/guest role, and (for Hosts)
 * how many workspaces this laptop serves for others. Layout language:
 * specimen card with dotted leaders and a node-graph constellation.
 */
export function StudentRecord({ onLaunch }: { onLaunch: () => void }) {
  const [overview, setOverview] = useState<Overview | null>(null);
  const [failed, setFailed] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const [inspecting, setInspecting] = useState(false);
  const gpu = useWebGL();

  useEffect(() => {
    let cancelled = false;
    getOverview()
      .then((o) => {
        if (!cancelled) setOverview(o);
      })
      .catch(() => {
        if (!cancelled) setFailed(true);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const sessions = overview?.sessions ?? [];
  const active = sessions.find(isActive) ?? null;
  const archived = sessions.filter((s) => !isActive(s));
  const first = sessions.length
    ? sessions.reduce((a, b) => (a.createdAt < b.createdAt ? a : b)).createdAt
    : null;
  const role = overview?.device?.role ?? "guest";
  const pods = overview?.device?.podsOnNode;
  const spec = overview?.spec;
  const joinedSince = first ? fmtDate(first) : null;

  const rows: { label: string; value: React.ReactNode; live?: boolean }[] = [
    {
      label: "session",
      value: active ? (
        <>
          <span className="mono">{active.id}</span>{" "}
          <span className={`chip chip--${active.status}`}>{active.status}</span>
        </>
      ) : (
        <span className="muted">none — launch to create</span>
      ),
    },
    {
      label: "pod",
      value: spec ? (
        <>
          {spec.memory} / {spec.cpu} · <span className="mono">{spec.image.split("/").pop()?.split(":")[0]}</span>
        </>
      ) : (
        <span className="muted">—</span>
      ),
    },
    {
      label: "gpu",
      value: spec?.gpu ? (
        <>
          enabled <span className="muted">· {spec.gpu} slice</span>
        </>
      ) : (
        "software rendering"
      ),
    },
    {
      label: "webgl",
      value: gpu.api !== "none" ? (
        <>
          <span className="mono">{gpu.renderer || gpu.api}</span>
        </>
      ) : (
        "unavailable"
      ),
    },
    { label: "theme", value: currentTheme() },
    {
      label: "role",
      value: (
        <>
          {role}
          {pods && pods.others > 0 && (
            <span className="muted"> · serving {pods.others} other{pods.others === 1 ? "" : "s"}</span>
          )}
        </>
      ),
    },
  ];

  return (
    <div className="record">
      <div className="record__hero">
        <div className="record__intro">
          <p className="record__kicker mono">
            <GlyphOne size={14} /> student record
          </p>
          <header className="record__head">
            <h1 className="record__name">{overview?.username ?? "…"}</h1>
            <div className="record__watermark mono" aria-hidden="true">
              {(active?.id ?? overview?.username ?? "").slice(0, 12)}
            </div>
            <p className="record__meta muted">
              {sessions.length} session{sessions.length === 1 ? "" : "s"}
              {joinedSince && <> · since {joinedSince}</>}
            </p>
          </header>

          <dl className="record__rows">
            {rows.map((r, i) => (
              <div className="record__row" key={r.label} style={{ animationDelay: `${i * 50}ms` }}>
                <dt className="record__label mono">{r.label}</dt>
                <dd className="record__value">{r.value}</dd>
              </div>
            ))}
          </dl>

          <div className="row record__cta">
            <button type="button" className="btn btn--primary btn--lg" onClick={onLaunch}>
              {active ? "Open workspace" : "Launch workspace"}
            </button>
            <Link to="/cheatsheet" className="btn btn--ghost">
              Survival kit
            </Link>
            {active && <span className="record__cta-note mono muted">{active.id}</span>}
          </div>

          {role === "host" && (
            <p className="record__serving">
              <GlyphRing size={14} />
              <span>
                <span className="record__big" data-count={pods?.total ?? 0}>
                  {pods?.total ?? 0}
                </span>{" "}
                workspace{pods?.total === 1 ? "" : "s"} on this laptop
                {pods && pods.others > 0 && <> — {pods.others} for other students</>}
              </span>
              {pods && pods.members.length > 0 && (
                <span className="record__members mono muted">{pods.members.join(" · ")}</span>
              )}
            </p>
          )}
        </div>

        <figure
          className="record__statue"
          aria-hidden="true"
          onMouseEnter={() => setInspecting(true)}
          onMouseLeave={() => setInspecting(false)}
        >
          <img className="record__statue-img" src={statueUrl} alt="" />
          <AsciiGlitch
            art={BUST_ASCII}
            label={`${overview?.username ?? "guest"} · ${active?.id ?? "no session"} · ${role}`}
            active={inspecting}
          />
          <figcaption className="record__statue-cap mono">specimen · {role}</figcaption>
        </figure>
      </div>

      <section className="record__archive" aria-label="Previous sessions">
        <div className="record__archive-head">
          <h2 className="record__section mono">
            <GlyphTwo size={16} /> archive
          </h2>
          {archived.length > 3 && (
            <button
              type="button"
              className="btn btn--ghost record__expand"
              onClick={() => setExpanded((v) => !v)}
              aria-expanded={expanded}
            >
              {expanded ? "collapse" : `show all ${archived.length}`}
            </button>
          )}
        </div>
        {failed && <p className="muted small">History unavailable right now.</p>}
        {!failed && archived.length === 0 && (
          <p className="muted small">No previous sessions yet — your first launch lands here.</p>
        )}
        <ul className={`record__ledger${expanded ? " record__ledger--expanded" : ""}`}>
          {archived.map((s, i) => (
            <li
              key={s.id}
              className="record__ledger-row"
              style={{ animationDelay: `${i * 50}ms` }}
            >
              <span className="mono record__ledger-id">{s.id}</span>
              <span className={`chip chip--${s.status}`}>{s.status}</span>
              <span className="muted record__ledger-when">
                {fmtDate(s.createdAt)} · {duration(s)}
              </span>
              <button
                type="button"
                className="btn btn--ghost record__relaunch"
                onClick={onLaunch}
                title="Start a new workspace (old record stays here)"
              >
                relaunch →
              </button>
            </li>
          ))}
        </ul>
      </section>
    </div>
  );
}

export function LaunchPage() {
  const navigate = useNavigate();
  const [phase, setPhase] = useState<Phase>("loading");
  const [session, setSession] = useState<Session | null>(null);
  const [detail, setDetail] = useState("");
  const [confirmStop, setConfirmStop] = useState(false);
  const pollRef = useRef<number>(0);
  const { toasts, push, dismiss } = useToasts();
  const elapsed = useElapsed(session?.createdAt);

  const refresh = useCallback(async () => {
    try {
      const { sessions } = await listSessions();
      const active = sessions.find(isActive) ?? null;
      if (!active) {
        setSession(null);
        setPhase("none");
        return null;
      }
      // The launch stepper polls the detail endpoint, which self-heals
      // provisioning -> ready (R4 backend prerequisite).
      const { session: full } = await getSession(active.id);
      setSession(full);
      setPhase("live");
      return full;
    } catch (err) {
      setDetail(err instanceof Error ? err.message : "Could not load sessions.");
      setPhase("error");
      return null;
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  // Poll while provisioning/stopping so the stepper terminates.
  useEffect(() => {
    if (
      !session ||
      (session.status !== "provisioning" && session.status !== "stopping")
    ) {
      return;
    }
    pollRef.current = window.setInterval(async () => {
      try {
        const { session: full } = await getSession(session.id);
        setSession(full);
      } catch (err) {
        push(err instanceof Error ? err.message : "Poll failed.");
      }
    }, 2000);
    return () => window.clearInterval(pollRef.current);
  }, [session?.id, session?.status, push]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (session?.status === "ready") {
      navigate("/app?view=split", { replace: true });
    }
  }, [session?.status, navigate]);

  async function onLaunch() {
    setPhase("creating");
    setDetail("");
    try {
      const { session: s } = await createSession();
      setSession(s);
      setPhase("live");
      await refresh();
    } catch (err) {
      setDetail(err instanceof Error ? err.message : "Launch failed.");
      setPhase("error");
    }
  }

  async function onStop() {
    if (!session) return;
    try {
      await deleteSession(session.id);
      setConfirmStop(false);
      push("Workspace stopping.");
      await refresh();
    } catch (err) {
      push(err instanceof Error ? err.message : "Stop failed.");
    }
  }

  if (phase === "loading" || phase === "creating") {
    return (
      <main className="launch">
        <div className="panel">
          <h1>{phase === "creating" ? "Creating your session…" : "Loading…"}</h1>
          <Stepper steps={stepsFor("creating")} />
        </div>
      </main>
    );
  }

  if (phase === "error" && !session) {
    return (
      <main className="launch">
        <div className="panel panel--error">
          <h1>Something went wrong</h1>
          <p className="muted">The workspace could not be loaded.</p>
          {detail && (
            <details className="details">
              <summary>Details</summary>
              <pre>{detail}</pre>
            </details>
          )}
          <div className="row">
            <button type="button" className="btn btn--primary" onClick={() => void refresh()}>
              Retry
            </button>
          </div>
        </div>
        <ToastStack toasts={toasts} onDismiss={dismiss} />
      </main>
    );
  }

  if (!session || session.status === "stopped") {
    return (
      <main className="launch launch--record">
        <StudentRecord onLaunch={() => void onLaunch()} />
        <ToastStack toasts={toasts} onDismiss={dismiss} />
      </main>
    );
  }

  if (session.status === "provisioning" || session.status === "stopping") {
    return (
      <main className="launch">
        <div className="panel">
          <h1>
            {session.status === "provisioning"
              ? "Starting your workspace…"
              : "Stopping your workspace…"}
          </h1>
          <p className="muted mono" aria-label="Elapsed time">
            Elapsed {elapsed}
          </p>
          <Stepper steps={stepsFor(session.status)} />
          <div className="row">
            <button
              type="button"
              className="btn btn--ghost"
              onClick={() => void onStop()}
            >
              Cancel
            </button>
          </div>
        </div>
        <ToastStack toasts={toasts} onDismiss={dismiss} />
      </main>
    );
  }

  if (session.status === "error") {
    return (
      <main className="launch">
        <div className="panel panel--error">
          <h1>Workspace failed to start</h1>
          <p className="muted">Retry, or ask your instructor if it persists.</p>
          {session.error && (
            <details className="details">
              <summary>Details</summary>
              <pre>{session.error}</pre>
            </details>
          )}
          <div className="row">
            <button type="button" className="btn btn--primary" onClick={() => void onLaunch()}>
              Retry
            </button>
          </div>
        </div>
        <ToastStack toasts={toasts} onDismiss={dismiss} />
      </main>
    );
  }

  // READY
  return (
    <main className="launch">
      <div className="panel">
        <p className="muted small">
          <Link to="/admin">Instructor console →</Link>
        </p>
        <p className="status status--ok">
          <span className="status__dot" aria-hidden="true" /> Ready
          <span className="status__timer mono">{elapsed}</span>
        </p>
        <h1>Workspace ready</h1>
        <div className="cards">
          <div className="card">
            <h2>Code</h2>
            <p className="muted">VS Code in the browser with a built-in terminal.</p>
            <Link className="btn btn--primary" to="/app?view=code">
              Open code
            </Link>
          </div>
          <div className="card">
            <h2>Sim</h2>
            <p className="muted">3D Gazebo view of your robot.</p>
            <Link className="btn btn--primary" to="/app?view=sim">
              Open sim
            </Link>
          </div>
          <div className="card">
            <h2>Desktop</h2>
            <p className="muted">Full Linux desktop for GUI tools like RViz.</p>
            <a className="btn" href="/desktop" target="_blank" rel="noreferrer">
              Open desktop ⧉
            </a>
          </div>
        </div>
        <div className="row">
          <Link className="btn btn--primary btn--lg" to="/app">
            Open workspace
          </Link>
          {!confirmStop ? (
            <button
              type="button"
              className="btn btn--danger-ghost"
              onClick={() => setConfirmStop(true)}
            >
              Stop
            </button>
          ) : (
            <span className="confirm">
              Stop this workspace?
              <button type="button" className="btn btn--danger" onClick={() => void onStop()}>
                Yes, stop
              </button>
              <button
                type="button"
                className="btn btn--ghost"
                onClick={() => setConfirmStop(false)}
              >
                Keep
              </button>
            </span>
          )}
        </div>
      </div>
      <ToastStack toasts={toasts} onDismiss={dismiss} />
    </main>
  );
}
