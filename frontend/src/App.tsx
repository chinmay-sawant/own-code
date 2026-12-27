import { useLayoutEffect, useState } from "react";
import { CopyCommand } from "./CopyCommand";
import { Install } from "./Install";
import { Shot } from "./Shot";
import { ThemeShowcase } from "./ThemeShowcase";
import { isLight, storedTheme, storeTheme, type ThemeId } from "./themes";

const REPO = "https://github.com/chinmay-sawant/own-code";

function Mark() {
  return (
    <svg width="20" height="20" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeLinejoin="round" aria-hidden="true">
      <path d="M10 1.8 18 6v8l-8 4.2L2 14V6z" strokeWidth="1.35" />
      <path d="M10 1.8v16.4M2 6l8 4.3L18 6" strokeWidth="1" opacity=".5" />
    </svg>
  );
}

export default function App() {
  const [theme, setTheme] = useState(storedTheme);
  const variant = isLight(theme) ? "-light" : "";

  useLayoutEffect(() => {
    document.documentElement.dataset.theme = theme;
  }, [theme]);

  function choose(id: ThemeId) {
    setTheme(id);
    storeTheme(id);
  }

  return (
    <>
      <header className="wrap top">
        <a className="brand" href="./">
          <Mark />
          own-code
        </a>
        <nav aria-label="Project">
          <a href={`${REPO}/tree/master/documentation`}>Docs</a>
          <a href={REPO}>GitHub</a>
        </nav>
      </header>

      <main className="wrap">
        <section className="hero" aria-labelledby="title">
          <div className="intro">
            <div>
              <h1 id="title">Read code and review diffs.</h1>
              <p className="lead">own-code is a desktop app with a file explorer, in‑place editing, unified and split diffs, and git history.</p>
            </div>
            <Install releaseUrl={`${REPO}/releases/latest`} />
          </div>
          <ThemeShowcase theme={theme} onChange={choose} />
        </section>

        <section className="wsl" aria-labelledby="wsl-title">
          <div>
            <h2 id="wsl-title">Run it straight from WSL2.</h2>
            <p>Start it from your WSL2 shell and the window opens on your Windows desktop. There is no remote extension or server to set up.</p>
            <p className="hint">Open the current folder.</p>
            <CopyCommand command="own-code -root ." label="Copy the command that opens the current folder" />
            <p className="hint">Or open it and get your terminal back.</p>
            <CopyCommand command="own-code -d -root ." label="Copy the command that opens a detached window" />
            <p className="aside">On Windows, you can also open a folder that lives inside WSL.</p>
          </div>
          <Shot
            name={`terminal${variant}`}
            alt="own-code's built-in terminal showing git log output below a Go file."
            crop={[316, 430, 830, 434]}
            phone={[318, 430, 500, 434]}
          />
        </section>

        <section aria-labelledby="split-title">
          <div className="line">
            <h2 id="split-title">Compare changes side by side.</h2>
            <p>Split view lines up old and new, with changed words highlighted.</p>
          </div>
          {/* A phone cannot fit both sides legibly: show the old side above the new one. */}
          <div className="phone-only" aria-hidden="true">
            <Shot name={`split${variant}`} alt="" phone={[318, 150, 500, 300]} />
          </div>
          <Shot name={`split${variant}`} alt="A split diff of a Go file, removed lines on the left and added lines on the right." phone={[908, 150, 500, 300]} />
        </section>

        <section className="palette" aria-labelledby="palette-title">
          <div>
            <h2 id="palette-title">Find commands from the keyboard.</h2>
            <p>
              Press <kbd>Ctrl</kbd> <kbd>P</kbd>, then type <kbd>&gt;</kbd> to list them.
            </p>
          </div>
          <Shot
            name={`palette${variant}`}
            alt="The command palette listing file, tab, navigation and view commands with their shortcuts."
            crop={[430, 60, 640, 600]}
            phone={[450, 70, 450, 520]}
          />
        </section>

        <section className="source" aria-labelledby="source-title">
          <h2 id="source-title">Open source, MIT licensed.</h2>
          <p>
            Built with Go on <a href="https://github.com/chinmay-sawant/ownframe">ownframe</a> and{" "}
            <a href="https://github.com/chinmay-sawant/blinkless">blinkless</a>, the author’s own HTML and CSS engine. No browser inside.
          </p>
          <a className="button" href={REPO}>
            View on GitHub
          </a>
        </section>
      </main>

      <footer className="wrap">
        <span>own-code</span>
        <a href={`${REPO}/blob/master/LICENSE`}>MIT License</a>
      </footer>
    </>
  );
}
