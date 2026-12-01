import { useCallback, useEffect, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { deleteSession, getSession, listSessions, type Session } from "../api";
import { gatewayBaseDomain, toolUrl } from "../gateway";
import { parseView, type View } from "../hooks";
import { TopBar } from "../components/TopBar";
import { Rail } from "../components/Rail";
import { ToastStack, useToasts } from "../components/Toast";
import { GazeboScene } from "../components/GazeboScene";

const RATIO_KEY = "ldndrc.splitRatio";

function loadRatio(): number {
  const raw = localStorage.getItem(RATIO_KEY);
  const v = raw ? Number(raw) : 0.5;
  return Number.isFinite(v) && v > 0.2 && v < 0.8 ? v : 0.5;
}

/**
 * Workspace shell (UI-1 core + UI-2 reconnect/split persistence).
 * Code and Sim iframes stay mounted across view switches (CSS visibility,
 * not unmount) so code-server and the sim socket never reconnect on view
 * change. Sim is an iframe to the gazebo gateway host in UI-1; the mounted
 * gzweb component lands with the real workspace image (R6).
 */
export function WorkspacePage() {
  const [params, setParams] = useSearchParams();
  const view: View = parseView(params.toString());
  const [session, setSession] = useState<Session | null>(null);
  const [ratio, setRatio] = useState(loadRatio);
  const [dragging, setDragging] = useState(false);
  const [reloadKey, setReloadKey] = useState(0);
  const [dropped, setDropped] = useState(false);
  const [confirmStop, setConfirmStop] = useState(false);
  const stageRef = useRef<HTMLDivElement>(null);
  const failsRef = useRef(0);
  const navigate = useNavigate();
  const { toasts, push, dismiss } = useToasts();

  const setView = (v: View) => setParams(v === "code" ? {} : { view: v });

  useEffect(() => {
    (async () => {
      try {
        const { sessions } = await listSessions();
        const active =
          sessions.find((s) => s.status !== "stopped" && s.status !== "error") ??
          null;
        if (!active) {
          navigate("/launch", { replace: true });
          return;
        }
        if (active.status !== "ready") {
          // Provisioning sessions belong on the launch stepper.
          navigate("/launch", { replace: true });
          return;
        }
        const { session: full } = await getSession(active.id);
        setSession(full);
      } catch {
        navigate("/launch", { replace: true });
      }
    })();
  }, [navigate]);

  // Ambient status: re-probe every 15s so a stopped/errored session does not
  // strand the user in an empty shell.
  useEffect(() => {
    if (!session) return;
    const t = window.setInterval(async () => {
      try {
        const { session: full } = await getSession(session.id);
        setSession(full);
        if (full.status !== "ready") navigate("/launch", { replace: true });
      } catch {
        /* keep shell on transient poll errors */
      }
    }, 15000);
    return () => window.clearInterval(t);
  }, [session?.id, navigate]); // eslint-disable-line react-hooks/exhaustive-deps

  const onStop = useCallback(() => setConfirmStop(true), []);

  async function confirmStopNow() {
    if (!session) return;
    try {
      await deleteSession(session.id);
      navigate("/launch", { replace: true });
    } catch (err) {
      push(err instanceof Error ? err.message : "Stop failed.");
    }
  }

  function reconnect() {
    failsRef.current = 0;
    setDropped(false);
    setReloadKey((k) => k + 1);
    push("Reconnecting streams…");
  }

  function noteDrop(tool: string) {
    failsRef.current += 1;
    if (failsRef.current >= 1) {
      setDropped(true);
      push(`${tool} stream dropped. Reconnect from the rail.`);
    }
  }

  function onDividerDown(e: React.PointerEvent<HTMLDivElement>) {
    e.preventDefault();
    const el = e.currentTarget;
    // Pointer capture retargets every later move/up to the divider so
    // hovering the code iframe mid-drag cannot swallow the gesture. Some
    // pointer IDs (synthetic events, certain pens) cannot be captured —
    // fall back to window listeners in that case.
    let captured = false;
    try {
      el.setPointerCapture(e.pointerId);
      captured = true;
    } catch {
      /* fall back below */
    }
    setDragging(true);
    const move = (ev: PointerEvent) => {
      const stage = stageRef.current;
      if (!stage) return;
      const rect = stage.getBoundingClientRect();
      const v = (ev.clientX - rect.left) / rect.width;
      setRatio(Math.min(0.8, Math.max(0.2, v)));
    };
    const up = (ev: PointerEvent) => {
      if (captured) {
        try {
          el.releasePointerCapture(ev.pointerId);
        } catch {
          /* already released */
        }
      }
      el.removeEventListener("pointermove", move);
      el.removeEventListener("pointerup", up);
      el.removeEventListener("pointercancel", up);
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      window.removeEventListener("pointercancel", up);
      setDragging(false);
    };
    el.addEventListener("pointermove", move);
    el.addEventListener("pointerup", up);
    el.addEventListener("pointercancel", up);
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", up);
  }

  useEffect(() => {
    if (!dragging) localStorage.setItem(RATIO_KEY, String(ratio));
  }, [dragging, ratio]);

  const codeSrc = toolUrl("code");
  const unknownSuffix = !gatewayBaseDomain();

  return (
    <div className="shell">
      <TopBar session={session} view={view} onStop={onStop} />
      <div className="shell__body">
        <Rail view={view} dropped={dropped} onReconnect={reconnect} />
        <div className={`stage${dragging ? " stage--dragging" : ""}`} ref={stageRef}>
          {unknownSuffix && (
            <p className="banner banner--warn" role="note">
              Tool iframes need a{" "}
              <code>*.ros-platform.local</code> host. You are on{" "}
              <code>{window.location.hostname}</code> — open this page via{" "}
              <code>control.ros-platform.local</code> for live Code/Sim.
            </p>
          )}
          {view !== "sim" && (
            <section
              className="stage__pane"
              aria-label="Code"
              style={
                view === "split"
                  ? { flex: `0 0 calc(${Math.round(ratio * 100)}% - 6px)` }
                  : undefined
              }
              hidden={false}
              data-visible={view === "code" || view === "split"}
            >
              <span className="pane-tag" aria-hidden="true">01 // code</span>
              {codeSrc ? (
                <iframe
                  key={`code-${reloadKey}`}
                  title="Code"
                  src={codeSrc}
                  className="stage__frame"
                  allow="clipboard-read; clipboard-write"
                  onLoad={() => setDropped(false)}
                />
              ) : (
                <div className="stage__empty">
                  <p>Code stream unavailable on this host.</p>
                  <button type="button" className="btn" onClick={reconnect}>
                    Reconnect
                  </button>
                </div>
              )}
            </section>
          )}
          {view === "split" && (
            <div
              className="stage__divider"
              role="separator"
              aria-orientation="vertical"
              aria-label="Resize code and sim panes"
              tabIndex={0}
              onPointerDown={onDividerDown}
              onKeyDown={(e) => {
                if (e.key === "ArrowLeft") setRatio((r) => Math.max(0.2, r - 0.05));
                if (e.key === "ArrowRight") setRatio((r) => Math.min(0.8, r + 0.05));
              }}
            />
          )}
          <section
            className="stage__pane"
            aria-label="Sim"
            data-visible={view === "sim" || view === "split"}
            style={
              view === "split"
                ? { flex: `0 0 calc(${Math.round((1 - ratio) * 100)}% - 6px)` }
                : undefined
            }
          >
            <span className="pane-tag" aria-hidden="true">02 // sim</span>
            <GazeboScene active={view === "sim" || view === "split"} />
          </section>
        </div>
      </div>
      {view !== "code" && (
        <div className="sr-only" aria-live="polite">
          {view === "sim" ? "Sim view" : "Split view"}
        </div>
      )}
      {confirmStop && (
        <div className="modal" role="dialog" aria-modal="true" aria-label="Stop workspace">
          <div className="modal__card">
            <h2>Stop this workspace?</h2>
            <p className="muted">
              Unsaved work inside the pod is kept on its home volume, but
              running processes stop.
            </p>
            <div className="row">
              <button type="button" className="btn btn--danger" onClick={() => void confirmStopNow()}>
                Yes, stop
              </button>
              <button
                type="button"
                className="btn btn--ghost"
                onClick={() => setConfirmStop(false)}
              >
                Keep running
              </button>
            </div>
          </div>
        </div>
      )}
      <div className="viewtabs" role="navigation" aria-label="Switch view">
        {(["code", "sim", "split"] as View[]).map((v) => (
          <button
            key={v}
            type="button"
            className={`btn${view === v ? " btn--primary" : ""}`}
            aria-pressed={view === v}
            onClick={() => setView(v)}
          >
            {v === "code" ? "Code" : v === "sim" ? "Sim" : "Split"}
          </button>
        ))}
      </div>
      <ToastStack toasts={toasts} onDismiss={dismiss} />
    </div>
  );
}
