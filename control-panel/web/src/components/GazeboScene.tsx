import { useEffect, useRef, useState } from "react";
import { toolUrl } from "../gateway";

const SIM_COMMAND = "turtlebot3-sim";

type SceneManager = {
  destroy?: () => void;
  disconnect?: () => void;
  resize?: () => void;
};

type ViewerState = "idle" | "waiting" | "connecting" | "ready" | "error";

// The readiness probe is separate from the renderer: it listens for a live
// Gazebo world and only then starts gzweb. `topics` is answered immediately by
// gz-launch (it just lists the transport topics), unlike `worlds`, which blocks
// up to 2s waiting for the /gazebo/worlds service when no simulation exists.
const WORLD_POLL_MS = 2000;
const RECONNECT_MS = 2000;

function websocketUrl(): string {
  const httpUrl = toolUrl("sim");
  if (!httpUrl) return "";
  return httpUrl.replace(/^http:/, "ws:").replace(/^https:/, "wss:");
}

/**
 * The bridge answers a `topics` request with
 * `pub,topics,gz.msgs.StringMsg_V,<protobuf>`. Topic names are plain ASCII in
 * the serialized message, so a substring check is enough to know whether a
 * rendered world (SceneBroadcaster) is present.
 */
function hasWorldTopic(payload: string): boolean {
  return payload.includes("/world/") && payload.includes("scene/info");
}

export function GazeboScene({ active }: { active: boolean }) {
  const hostRef = useRef<HTMLDivElement>(null);
  const managerRef = useRef<SceneManager | null>(null);
  const [state, setState] = useState<ViewerState>("idle");
  const [error, setError] = useState("");
  const [copied, setCopied] = useState(false);

  function copyCommand() {
    navigator.clipboard
      ?.writeText(SIM_COMMAND)
      .then(() => {
        setCopied(true);
        window.setTimeout(() => setCopied(false), 1600);
      })
      .catch(() => setCopied(false));
  }

  // Once the Sim pane has been shown, keep watching for a world for the
  // lifetime of the page. The pane only ever hides via CSS (data-visible), so
  // there is no reason to tear the viewer down and every reason not to: the
  // Harmonic gz-launch websocket bridge segfaults on a clean client close.
  const [started, setStarted] = useState(false);
  useEffect(() => {
    if (active && !started) setStarted(true);
  }, [active, started]);

  useEffect(() => {
    if (!started) return;
    const url = websocketUrl();
    if (!url) {
      setState("idle");
      return;
    }

    setState("waiting");
    let cancelled = false;
    let pollTimer = 0;
    let reconnectTimer = 0;
    let canvasObserver: MutationObserver | null = null;
    let sceneStarted = false;
    let sceneReady = false;
    let worldMisses = 0;

    const clearCanvasObserver = () => {
      canvasObserver?.disconnect();
      canvasObserver = null;
    };

    const resetScene = () => {
      // CRITICAL: never call disconnect()/destroy(). The gz-launch websocket
      // bridge segfaults whenever a client disconnects. Drop the reference and
      // let the dead socket be replaced by a fresh connection instead.
      managerRef.current = null;
      sceneStarted = false;
      sceneReady = false;
      worldMisses = 0;
      clearCanvasObserver();
      hostRef.current?.replaceChildren();
    };

    const markReady = () => {
      if (sceneReady) return;
      sceneReady = true;
      clearCanvasObserver();
      setState("ready");
    };

    const watchForCanvas = () => {
      const host = hostRef.current;
      if (!host) return;
      if (host.querySelector("canvas")) {
        markReady();
        return;
      }
      clearCanvasObserver();
      // No timeout: the bridge may take as long as it needs. The observer
      // flips to ready the moment gzweb attaches its canvas.
      canvasObserver = new MutationObserver(() => {
        if (host.querySelector("canvas")) markReady();
      });
      canvasObserver.observe(host, { childList: true, subtree: true });
    };

    const startScene = async () => {
      if (sceneStarted || cancelled) return;
      sceneStarted = true;
      setState("connecting");
      try {
        const { SceneManager: SceneManagerCtor } = await import("gzweb");
        if (cancelled || !hostRef.current) return;
        hostRef.current.replaceChildren();
        managerRef.current = new SceneManagerCtor({
          elementId: hostRef.current.id,
          websocketUrl: url,
          enableLights: true,
        });
        watchForCanvas();
      } catch (err) {
        if (cancelled) return;
        sceneStarted = false;
        setState("error");
        setError(err instanceof Error ? err.message : "Could not load the Gazebo viewer.");
      }
    };

    const handleMessage = (event: MessageEvent) => {
      const data = event.data;
      let text = "";
      if (typeof data === "string") {
        text = data;
      } else if (data instanceof ArrayBuffer) {
        text = new TextDecoder().decode(new Uint8Array(data));
      } else {
        return;
      }

      if (hasWorldTopic(text)) {
        worldMisses = 0;
        if (!sceneReady) void startScene();
        return;
      }

      // Two consecutive misses avoid tearing down a working canvas on a
      // single racing/partial topic listing.
      worldMisses += 1;
      if (sceneStarted && worldMisses >= 2) {
        resetScene();
        setState("waiting");
      }
    };

    const scheduleReconnect = () => {
      if (cancelled) return;
      reconnectTimer = window.setTimeout(connect, RECONNECT_MS);
    };

    function connect() {
      if (cancelled) return;
      const ws = new WebSocket(url);
      ws.binaryType = "arraybuffer";

      ws.onopen = () => {
        if (cancelled) return;
        if (!sceneReady) setState("waiting");
        ws.send("topics,,,");
        pollTimer = window.setInterval(() => {
          if (ws.readyState === WebSocket.OPEN) ws.send("topics,,,");
        }, WORLD_POLL_MS);
      };
      ws.onmessage = handleMessage;
      ws.onerror = () => {
        // onclose fires next and drives the retry.
      };
      ws.onclose = () => {
        window.clearInterval(pollTimer);
        pollTimer = 0;
        if (cancelled) return;
        // The bridge restarting also kills the scene socket, so reset first and
        // start a fresh SceneManager once the world is back.
        if (sceneStarted) resetScene();
        setState((prev) => (prev === "error" ? prev : "waiting"));
        scheduleReconnect();
      };
    }

    connect();

    return () => {
      cancelled = true;
      window.clearInterval(pollTimer);
      window.clearTimeout(reconnectTimer);
      clearCanvasObserver();
      managerRef.current = null;
      // Deliberately do not close the socket here: the bridge crashes on a
      // clean close, and the browser closes it when the page unloads.
    };
  }, [started]);

  useEffect(() => {
    const host = hostRef.current;
    if (!host || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => managerRef.current?.resize?.());
    observer.observe(host);
    return () => observer.disconnect();
  }, []);

  return (
    <div className="gazebo-scene" data-active={active}>
      <div ref={hostRef} id="gazebo-scene-root" className="gazebo-scene__canvas" />
      {state === "idle" && (
        <div className="gazebo-scene__message">
          <strong>Gazebo viewer unavailable</strong>
          <span>Open this workspace through control.ros-platform.local.</span>
        </div>
      )}
      {state === "waiting" && (
        <div className="gazebo-scene__message">
          <span className="pane-tag">02 // sim · standby</span>
          <strong>Sim connects automatically</strong>
          <span>Start the robot in the Code terminal with:</span>
          <div className="bootcard" role="group" aria-label="Command to start the simulation">
            <code>{SIM_COMMAND}</code>
            <button
              type="button"
              className="bootcard__copy"
              aria-pressed={copied}
              onClick={copyCommand}
            >
              {copied ? "copied" : "copy"}
            </button>
          </div>
          <small>Worlds: <code>world</code> (default) · <code>empty</code> · <code>house</code></small>
        </div>
      )}
      {state === "connecting" && (
        <div className="gazebo-scene__message">
          <span>Opening Gazebo…</span>
          <small>The simulation is starting.</small>
        </div>
      )}
      {state === "error" && (
        <div className="gazebo-scene__message">
          <strong>Gazebo could not connect</strong>
          <span>{error}</span>
          <small>Waiting for the simulation again…</small>
        </div>
      )}
    </div>
  );
}
