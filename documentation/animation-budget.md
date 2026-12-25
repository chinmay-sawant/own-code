# Animation budget

own-code repaints only when something changes, and parks its loop when idle. Motion is
therefore a budget, not a free decoration: every animation keeps frames flowing while it
runs, and one that never ends keeps the CPU awake forever.

## Rules

1. **Short.** A transition or one-shot animation lasts at most **260 ms**. Hover and focus
   color changes use **110–120 ms**.
2. **Cheap properties.** Animate `opacity`, `transform`, and color properties
   (`color`, `background-color`, `border-color`). Layout properties (`width`, `height`,
   `top`, `left`) only with a short transition on a single element that already moves
   (the details drawer and the window-control slide are the existing cases).
3. **One infinite animation.** The text caret blink (`edit-blink`, 500 ms) is the only
   `infinite` animation. It exists only while an editor is focused. A spinner or progress
   shimmer must use a text frame stepped by the app tick instead, so it stops when the
   task ends.
4. **Respect reduced motion.** Every animation and transition has a
   `prefers-reduced-motion: reduce` override in `components/css/motion.css`.
5. **Idle means idle.** With no input, no running task and no open editor caret, the app
   uses close to no CPU. `TestIdleTickCPUStaysLow` measures it; do not raise its limit
   to make a change pass.

## What exists today

| Where | What | Time | Notes |
|---|---|---|---|
| `motion.css` | Details drawer slide | 180 ms | `transform` |
| `motion.css` | Toast fade and rise | 170 ms | `opacity`, `transform` |
| `motion.css` | Welcome card rise (`cv-rise`) | 260 ms | once, on show |
| `motion.css` | Hover/focus color on rows and buttons | 110 ms | color properties only |
| `editor.css` | Row background | 120 ms | `background-color` |
| `window-control.css` | Side panel slide | 160 ms | `right` |
| `editor.css` | Caret blink (`edit-blink`) | 500 ms | `infinite`, editing only |

## Enforcement

- `TestAnimationBudget` reads `components/css/*.css` and fails when a duration exceeds the
  limit, a second `infinite` animation appears, or an animation has no reduced-motion
  override.
- `TestIdleTickCPUStaysLow` runs the app tick with no input for two seconds and fails when
  the process used more than 40% of one core.
- Both run in `go test -p 1 ./internal/app`.

## Adding motion

Add the rule and its reduced-motion override together in `motion.css`, add a row to the
table above, and run the two tests. If a change needs more than the budget allows, say so
in the pull request instead of raising the limit.
