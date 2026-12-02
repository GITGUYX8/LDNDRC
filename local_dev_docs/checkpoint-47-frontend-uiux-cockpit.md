# Checkpoint 47 — The Cockpit Gets Its Face

## The big picture first

The control panel already worked: it could start a workspace, route the
browser tabs, and put Gazebo and VS Code side by side. What it did not have
was a *face* — something a student could open and immediately understand,
and something that felt like it belonged next to a riced Linux desktop.

This checkpoint is the whole frontend UI/UX pass: the black-paper theme, the
student record landing page with its statue and glitch type, the boot-log
stepper that turns waiting into a story, the two-pane workbench, the matte
backdrop, and finally the LDNDRC emblem pulled from `logo-main` and used
everywhere. The constraint throughout was simple: keep the text readable
first, let the art be scenery, and never let decoration get between a
student and the "Launch workspace" button.

## What got built

| File | Friendly name | What it does |
|---|---|---|
| `control-panel/web/src/styles.css` | The Paint Shop | Every colour, layout, glass layer, stepper wire and breakpoint in one stylesheet. |
| `control-panel/web/src/pages/Launch.tsx` | The Student Record | The landing page: name, telemetry, launch button, session archive, and the provisioning card. |
| `control-panel/web/src/components/Stepper.tsx` | The Flight Board | Turns the five provisioning steps into a node graph that lights up as the workspace starts. |
| `control-panel/web/src/components/GlitchText.tsx` | The Flickering Nameplate | Scrambles text into noise and resolves it again — idle bursts or on hover. |
| `control-panel/web/src/pages/Workspace.tsx` | The Two-Pane Workbench | Code and sim in one screen with a draggable divider and a remembered split. |
| `control-panel/web/src/components/TopBar.tsx` | The Command Strip | Brand mark, view switcher, timer, stop button and status light. |
| `control-panel/web/src/pages/Login.tsx` | The Front Door | Sign-in card with the same brand mark as the top bar. |
| `control-panel/web/src/App.tsx` | The Switchboard | Routes, auth gate, and the global backdrop hook (later simplified away). |
| `control-panel/web/index.html` | The Window Decal | Page title and the browser-tab icon. |
| `control-panel/web/public/favicon.png` | The Tab Badge | 64px logo-main icon for the browser tab. |
| `control-panel/web/public/apple-touch-icon.png` | The Pocket Badge | 180px version for phone home screens. |
| `control-panel/web/src/assets/matte.webp` | The Wallpaper | Fixed global background — dark, grainy, quietly industrial. |
| `control-panel/web/src/assets/statue.jpg` | The Bust | Cropped Rick portrait used as the record's backdrop scenery. |
| `control-panel/web/src/assets/emblem.webp` | The Panel Emblem | Right-shifted logo plate for the launch status card. |
| `control-panel/web/src/assets/mark.png` | The Wordmark | Transparent logo-main mark shown beside "LDNDRC". |

## How each piece works

### The Paint Shop — `src/styles.css`

Think of this as the whole set's wardrobe. Every idea lives here as a token
or a class: the black paper (`#000`), bone ink (`#cdc4ba`), burnt-orange
signal (`#ce5e32`), the hairline borders, the 2px corners, and the three
fonts (Fraunces for display, Space Grotesk for body, Space Mono for
telemetry).

The record page is built as a stack: a full-bleed hero, then an archive
strip pinned to the bottom. The hero has three layers — the bust image at
the back, a two-axis shadow scrim over it, and the copy on top with a
slightly blurred glass wash that fades out from the text edge. That layering
is why the name and the launch button stay the brightest things on screen
even when the portrait is bright.

The stepper styles draw the node graph: circular nodes, dashed wires, green
done nodes with check badges, and staggered orange halos for active steps.
Media queries at 820px and 620px reflow the overlay so the statue becomes a
full-width background on phones instead of a side column.

### The Student Record — `src/pages/Launch.tsx`

This is the lobby. It fetches the overview (sessions, pod spec, GPU, host
role, WebGL string), then renders the "student record": a kicker, the big
name, a small meta line, six telemetry rows, two calls to action, and the
archive. The layout deliberately keeps the launch button above the fold and
gives the archive a short internal scroller (three rows visible, expandable),
so the page itself never grows a long scrollbar.

The same file also owns the other launch states — loading, provisioning,
ready, error — which is why the status card and the record share one route.

### The Flight Board — `src/components/Stepper.tsx`

Waiting for a pod used to be a spinner. Now it is a five-stop journey:
creating your session, scheduling the pod, pulling the image, starting ROS,
ready. `stepsFor()` maps the backend's coarse status onto those five stops;
the component then draws them as a vertical node graph with a platform glyph
on each node.

Done stops turn green and the wire behind them goes solid. Active stops pulse
an orange halo, staggered by index, so the glow visibly travels down the
chain instead of blinking everywhere at once. Queued stops stay dim and
dashed. In a live provisioning run we watched the first node go done, the
next three run, and the last stay queued.

### The Flickering Nameplate — `src/components/GlitchText.tsx`

A small scramble engine with two modes. In **hover** mode it loops while the
pointer is over the text: decode, hold, blank, repeat. In **idle** mode it
fires a short burst every 6.2 seconds — that is the student's name doing a
quiet little shiver.

It is text-only, on purpose: no glow, no shadow, no font change. The real
string is also kept in a visually hidden copy, so screen readers never hear
the noise. The name uses idle mode; the "student record" kicker and the
"archive" header use hover decode.

### The Two-Pane Workbench — `src/pages/Workspace.tsx`

Code and sim stay mounted at all times (the sim iframe never reconnects just
because you switched views). The divider is a real drag handle: pointer
capture keeps the drag alive even when the cursor crosses an iframe, and the
ratio is saved to `localStorage`. Each pane uses
`flex: 0 0 calc(NN% - 6px)` so the 12px divider is accounted for instead of
pushing the right pane off-screen.

### The Command Strip and Front Door — `TopBar.tsx` / `Login.tsx`

Both use the same `.brand` markup, so the wordmark looks identical whether
you are signing in or already working. The `◆` glyph that used to sit beside
"LDNDRC" is now the `logo-main` mark, sized in `em` so it scales with the
brand text.

### The Wallpaper and the Emblem — the assets

`matte.webp` is the one global backdrop: dark, grainy, fixed. It replaced a
short-lived idea where `/launch` had its own logo plate; the plate was
dropped so every route shares the same wall.

The emblem is the LDNDRC mark, right-of-centre on a black field, rendered
sharp from `logo-main` (no blur). It is painted into the launch status card
with `background-blend-mode: screen`, which means the black field disappears
into the panel and only the grey strokes show. That is why the logo never
fights the text: it sits in the empty right half of the card while the
stepper stays on the left.

### The Window Decal — `index.html` + the public icons

The old favicon was an inline orange diamond SVG. It is now a 64px PNG of
`logo-main` on black, plus a 180px Apple touch icon. Because browsers cache
favicons hard, a hard reload or a fresh tab may be needed before the old
diamond disappears.

## How it all connects

1. You open the live URL and land on **Login** — matte wall, logo-main
   wordmark, orange sign-in button.
2. Sign in and you reach **The Student Record** — bust behind the copy, the
   glitchy name, telemetry, the launch button, and the short archive.
3. Press **Launch workspace** and the page becomes **The Flight Board** —
   the same route, but now the provisioning card with the sharp emblem on
   the right and the node graph on the left.
4. When the session is ready, the app sends you to **The Two-Pane
   Workbench** — code and sim split by a draggable divider, with the command
   strip on top showing the brand, timer and stop control.
5. The archive on the record page remembers every session you have run, so
   you can relaunch or clean up from the same lobby.

## Proof it works

All of this was checked against the live cluster (`control.ros-platform.local`),
not just in a local build:

- **No page scroll on the record page** — `scrollH === innerHeight` and
  `canScroll: false` at 1440×900, 2560×1440, and 663×755. The launch button
  was visible above the fold in all three, and the archive scrolled
  internally (`ledgerScrollable: true`).
- **Stepper** — verified during a real ~25s provisioning run: first node
  green with a check, next three orange and running, last dim and queued.
- **Split drag** — code pane grew 686→1004px while the sim shrank 686→368px,
  and the ratio persisted as 0.73 after reload.
- **Heading glitch** — name bursts on a ~275ms cycle every ~6.2s; the kicker
  and archive headers decode on hover; the statue itself stays clean.
- **Matte backdrop** — every route reports the same matte image; no route
  still references the removed logo plate.
- **Branding** — `/favicon.png` returns `200 image/png` (1171 bytes); the
  login page loads at 200 with no layout or scroll regressions; the panel
  emblem was confirmed live on a real provisioning card.

All of it is committed locally on `feat/integrated-mission-control-ui`
(most recent: `709bd6b`), and nothing has been pushed.

## The one-liner version

| Piece | One-liner |
|---|---|
| `styles.css` | One stylesheet that turns black paper, bone ink and burnt orange into a Riced cockpit. |
| `Launch.tsx` | The student's lobby: record, launch button, archive, and the wait-state card. |
| `Stepper.tsx` | A five-stop flight board that makes provisioning feel like progress instead of a spinner. |
| `GlitchText.tsx` | A text-only scramble that shivers the name and decodes headings on hover. |
| `Workspace.tsx` | Two panes, one draggable divider, and a split that survives reload. |
| `TopBar.tsx` / `Login.tsx` | The same logo-main wordmark on the command strip and the front door. |
| `matte.webp` | The one dark, grainy wall behind every page. |
| `statue.jpg` + `emblem.webp` | Scenery: the bust behind the copy and the sharp mark in the status card. |
| `favicon.png` | The LDNDRC badge in the browser tab. |

## What's next

- [ ] Enforce roles properly: JWT role claim + `ADMIN_USERS` so the admin portal is actually admin-only (the auth stub still accepts any credentials).
- [ ] Apply CSRF to every mutation and set the `Secure` flag on the auth cookie.
- [ ] Update the stale `K3S_JOIN_URL` (`192.168.1.42`) in `manifests/control-panel-deployment.yaml`.
- [ ] Chase the Gazebo bridge crash on page unload (gz-launch 7.1.2 client-disconnect SIGSEGV); supervisord currently restarts it.
- [ ] Optional polish: crop a simpler monogram from `logo-main` for the small wordmark if the full emblem feels busy at top-bar size.
- [ ] Optional housekeeping: purge the stopped test sessions so the archive starts clean for students.
