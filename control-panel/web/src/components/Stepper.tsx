import type { CSSProperties } from "react";
import type { SessionStatus } from "../api";
import { GlyphOne, GlyphRing, GlyphTriangle, GlyphTwo } from "./glyphs";

export interface Step {
  label: string;
  state: "done" | "active" | "todo";
}

/**
 * Map backend session status onto the 5-step launch stepper.
 * The API only reports provisioning/ready/stopping/stopped/error, so while
 * provisioning we honestly show step 1 done and steps 2-4 live (pod work
 * is in flight server-side), step 5 pending until the Get() self-heal flips
 * the record to ready.
 */
export function stepsFor(status: SessionStatus | "creating"): Step[] {
  switch (status) {
    case "creating":
      return [
        { label: "Creating your session", state: "active" },
        { label: "Scheduling the workspace pod", state: "todo" },
        { label: "Pulling image & starting containers", state: "todo" },
        { label: "Starting ROS services", state: "todo" },
        { label: "Ready", state: "todo" },
      ];
    case "provisioning":
      return [
        { label: "Creating your session", state: "done" },
        { label: "Scheduling the workspace pod", state: "active" },
        { label: "Pulling image & starting containers", state: "active" },
        { label: "Starting ROS services", state: "active" },
        { label: "Ready", state: "todo" },
      ];
    case "ready":
      return [
        { label: "Creating your session", state: "done" },
        { label: "Scheduling the workspace pod", state: "done" },
        { label: "Pulling image & starting containers", state: "done" },
        { label: "Starting ROS services", state: "done" },
        { label: "Ready", state: "done" },
      ];
    case "stopping":
      return [
        { label: "Creating your session", state: "done" },
        { label: "Scheduling the workspace pod", state: "done" },
        { label: "Pulling image & starting containers", state: "done" },
        { label: "Starting ROS services", state: "done" },
        { label: "Ready", state: "active" },
      ];
    default:
      return [
        { label: "Creating your session", state: "todo" },
        { label: "Scheduling the workspace pod", state: "todo" },
        { label: "Pulling image & starting containers", state: "todo" },
        { label: "Starting ROS services", state: "todo" },
        { label: "Ready", state: "todo" },
      ];
  }
}

/* One node-graph fragment per provisioning step. */
const GLYPHS = [GlyphOne, GlyphTwo, GlyphTriangle, GlyphRing, GlyphRing];

const STATE_WORD: Record<Step["state"], string> = {
  done: "done",
  active: "running",
  todo: "queued",
};

/**
 * Provisioning stepper drawn as a small node graph: each step is a circular
 * node on a dashed wire. Done nodes turn green and the wire behind them goes
 * solid; active nodes pulse an orange halo, staggered by index so the glow
 * visibly travels down the chain instead of blinking everywhere at once.
 */
export function Stepper({ steps }: { steps: Step[] }) {
  return (
    <ol className="stepper" aria-label="Workspace provisioning progress">
      {steps.map((s, i) => {
        const Glyph = GLYPHS[i % GLYPHS.length];
        return (
          <li
            key={s.label}
            className={`step step--${s.state}`}
            style={{ "--i": i } as CSSProperties}
          >
            <span className="step__track" aria-hidden="true">
              <span className="step__node">
                <Glyph size={17} />
                {s.state === "done" && <span className="step__check">✓</span>}
              </span>
              {i < steps.length - 1 && <span className="step__wire" />}
            </span>
            <span className="step__body">
              <span className="step__label">{s.label}</span>
              <span className="step__state mono" aria-hidden="true">
                {STATE_WORD[s.state]}
              </span>
            </span>
            <span className="sr-only">
              {s.state === "done"
                ? "done"
                : s.state === "active"
                  ? "in progress"
                  : "pending"}
            </span>
          </li>
        );
      })}
    </ol>
  );
}
