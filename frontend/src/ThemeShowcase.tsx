import { useEffect, useState } from "react";
import { Shot, shotUrl } from "./Shot";
import { themes, type ThemeId } from "./themes";

const preload = (id: ThemeId) => {
  const img = new Image();
  img.src = shotUrl(`hero-${id}`);
  return img;
};

export function ThemeShowcase({ theme, onChange }: { theme: ThemeId; onChange: (id: ThemeId) => void }) {
  // The picture changes only once the next one has decoded, so there is no blank frame.
  const [shown, setShown] = useState(theme);
  const name = (id: ThemeId) => themes.find((t) => t.id === id)!.name;

  useEffect(() => {
    let current = true;
    const done = () => current && setShown(theme);
    preload(theme).decode().then(done, done);
    return () => {
      current = false;
    };
  }, [theme]);

  return (
    <figure className="showcase">
      <Shot
        name={`hero-${shown}`}
        alt={`own-code in the ${name(shown)} theme: changed files and commit history on the left, a unified diff of a Go file on the right.`}
        phone={[317, 80, 500, 560]}
        priority
      />
      <figcaption>
        <fieldset className="swatches">
          <legend className="sr-only">Theme for the screenshot and this page</legend>
          {themes.map((t) => (
            <label key={t.id} data-theme={t.id} title={t.name} onPointerEnter={() => preload(t.id)}>
              <input
                type="radio"
                name="theme"
                className="sr-only"
                checked={theme === t.id}
                onFocus={() => preload(t.id)}
                onChange={() => {
                  onChange(t.id);
                }}
              />
              <span className="swatch" aria-hidden="true">
                <i />
                <i />
                <i />
              </span>
              <span className="sr-only">{t.name}</span>
            </label>
          ))}
        </fieldset>
        <p className="theme-name" aria-live="polite">
          Theme: {name(theme)}
        </p>
      </figcaption>
    </figure>
  );
}
