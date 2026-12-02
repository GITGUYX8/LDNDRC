import { useState } from "react";
import { GlyphOne, GlyphRing, GlyphTwo } from "../components/glyphs";

interface CommandCard {
  title: string;
  note: string;
  commands: string[];
}

const KIT: { section: string; glyph: "one" | "two" | "ring"; cards: CommandCard[] }[] = [
  {
    section: "start the robot",
    glyph: "two",
    cards: [
      {
        title: "Launch the simulation",
        note: "Runs in the Code terminal. The Sim pane connects by itself.",
        commands: [
          "turtlebot3-sim",
          "turtlebot3-sim empty",
          "turtlebot3-sim house",
        ],
      },
      {
        title: "Drive the robot",
        note: "Keyboard teleop — WASD keys, Ctrl+C to quit.",
        commands: ["turtlebot3-teleop"],
      },
      {
        title: "Pick a different model",
        note: "burger (default) · waffle · waffle_pi",
        commands: ["TURTLEBOT3_MODEL=waffle_pi turtlebot3-sim"],
      },
    ],
  },
  {
    section: "look around",
    glyph: "one",
    cards: [
      {
        title: "What is the robot publishing?",
        note: "Topics are the robot's data streams.",
        commands: [
          "ros2 topic list",
          "ros2 topic echo /cmd_vel",
          "ros2 topic hz /scan",
        ],
      },
      {
        title: "Open the GUI tools",
        note: "RViz and rqt live on the Desktop — open it from the top bar.",
        commands: [
          "rviz2",
          "rqt",
        ],
      },
    ],
  },
  {
    section: "build your own",
    glyph: "ring",
    cards: [
      {
        title: "Workspace lifecycle",
        note: "dev_ws is your home workspace; it survives restarts.",
        commands: [
          "cd ~/dev_ws",
          "colcon build",
          "source install/setup.bash",
        ],
      },
      {
        title: "Run a node",
        note: "Packages from tutorials live in dev_ws/src.",
        commands: [
          "ros2 run demo_nodes_cpp talker",
          "ros2 run demo_nodes_py listener",
        ],
      },
      {
        title: "Launch files",
        note: "Launch files start many nodes at once.",
        commands: [
          "ros2 launch turtlebot3_gazebo turtlebot3_world.launch.py",
        ],
      },
    ],
  },
];

function CommandBlock({ cmd }: { cmd: string }) {
  const [copied, setCopied] = useState(false);
  function copy() {
    navigator.clipboard
      ?.writeText(cmd)
      .then(() => {
        setCopied(true);
        window.setTimeout(() => setCopied(false), 1600);
      })
      .catch(() => setCopied(false));
  }
  return (
    <div className="bootcard" role="group" aria-label={`Command: ${cmd}`}>
      <code>{cmd}</code>
      <button
        type="button"
        className="bootcard__copy"
        aria-pressed={copied}
        onClick={copy}
      >
        {copied ? "copied" : "copy"}
      </button>
    </div>
  );
}

/**
 * Student survival kit: every command a first-day student needs, grouped
 * by what they are trying to do rather than by ROS concept.
 */
export function CheatSheetPage() {
  return (
    <main className="cheatsheet">
      <header className="cheatsheet__head">
        <p className="cheatsheet__kicker mono">03 // survival kit</p>
        <h1>Cheat sheet</h1>
        <p className="muted">
          Everything you need on day one. Click <em>copy</em>, paste it into the
          Code terminal, press Enter.
        </p>
      </header>
      {KIT.map(({ section, glyph, cards }) => (
        <section key={section} className="cheatsheet__group" aria-label={section}>
          <h2>
            <span className="cheatsheet__glyph" aria-hidden="true">
              {glyph === "one" ? <GlyphOne size={18} /> : glyph === "two" ? <GlyphTwo size={18} /> : <GlyphRing size={18} />}
            </span>
            {section}
          </h2>
          <div className="cards">
            {cards.map((c) => (
              <article key={c.title} className="card">
                <h3>{c.title}</h3>
                <p className="muted small">{c.note}</p>
                <div className="cheatsheet__cmds">
                  {c.commands.map((cmd) => (
                    <CommandBlock key={cmd} cmd={cmd} />
                  ))}
                </div>
              </article>
            ))}
          </div>
        </section>
      ))}
    </main>
  );
}
