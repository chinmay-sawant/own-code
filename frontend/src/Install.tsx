import { useRef, useState, type KeyboardEvent } from "react";
import { CopyCommand } from "./CopyCommand";

// The commands are copied from documentation/install.md.
const UNIX = "curl -fsSL https://raw.githubusercontent.com/chinmay-sawant/own-code/master/install.sh | sh";
const WINDOWS =
  'curl -fSL -o "%TEMP%\\own-code-install.bat" https://raw.githubusercontent.com/chinmay-sawant/own-code/master/install.bat && "%TEMP%\\own-code-install.bat"';

const targets = [
  { id: "wsl2", label: "WSL2", hint: "Run this in your WSL2 shell.", command: UNIX },
  { id: "linux", label: "Linux", hint: "Run this in a terminal.", command: UNIX },
  { id: "macos", label: "macOS", hint: "Run this in a terminal.", command: UNIX },
  { id: "windows", label: "Windows", hint: "Run this in Command Prompt.", command: WINDOWS },
];

export function Install({ releaseUrl }: { releaseUrl: string }) {
  const [active, setActive] = useState(0);
  const tabs = useRef<(HTMLButtonElement | null)[]>([]);

  function onKeyDown(e: KeyboardEvent) {
    const n = targets.length;
    const next = { ArrowRight: (active + 1) % n, ArrowLeft: (active + n - 1) % n, Home: 0, End: n - 1 }[e.key];
    if (next === undefined) return;
    e.preventDefault();
    setActive(next);
    tabs.current[next]?.focus();
  }

  return (
    <div className="install">
      <div className="tabs" role="tablist" aria-label="Install on" onKeyDown={onKeyDown}>
        {targets.map((t, i) => (
          <button
            key={t.id}
            ref={(el) => {
              tabs.current[i] = el;
            }}
            type="button"
            role="tab"
            id={`tab-${t.id}`}
            aria-controls={`panel-${t.id}`}
            aria-selected={i === active}
            tabIndex={i === active ? 0 : -1}
            onClick={() => setActive(i)}
          >
            {t.label}
          </button>
        ))}
      </div>
      {/* All panels share one grid cell, so switching tabs never moves the page. */}
      <div className="panels">
        {targets.map((t, i) => (
          <div key={t.id} role="tabpanel" id={`panel-${t.id}`} aria-labelledby={`tab-${t.id}`} className={i === active ? "on" : ""}>
            <p className="hint">{t.hint}</p>
            <CopyCommand command={t.command} label={`Copy the ${t.label} install command`} />
          </div>
        ))}
      </div>
      <p className="hint">
        Or download a binary from the <a href={releaseUrl}>latest release</a>.
      </p>
    </div>
  );
}
