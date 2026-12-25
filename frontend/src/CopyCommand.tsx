import { useRef, useState } from "react";

export function CopyCommand({ command, label }: { command: string; label: string }) {
  const [status, setStatus] = useState("");
  const code = useRef<HTMLElement>(null);
  const timer = useRef(0);

  async function copy() {
    try {
      await navigator.clipboard.writeText(command);
      setStatus("Copied");
    } catch {
      // No clipboard access (plain http, or denied): select it for a manual copy.
      getSelection()?.selectAllChildren(code.current!);
      setStatus("Selected");
    }
    clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setStatus(""), 2000);
  }

  return (
    <div className="command">
      <code ref={code}>
        {command.split(/( -{1,2}[A-Za-z]+)/).map((part, i) =>
          i % 2 ? (
            <span className="flag" key={i}>
              {part}
            </span>
          ) : (
            part
          ),
        )}
      </code>
      <button type="button" className="copy" onClick={copy} aria-label={label}>
        {status || "Copy"}
      </button>
      <span className="sr-only" aria-live="polite">
        {status && (status === "Copied" ? "Command copied" : "Command selected. Copy it with your keyboard.")}
      </span>
    </div>
  );
}
