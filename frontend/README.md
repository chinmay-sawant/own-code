# own-code website

A one-page site for own-code: Vite, React, TypeScript and plain CSS.

```sh
npm ci
npm run dev       # local development
npm run build     # type check, then build to dist/
npm run preview   # serve the build
```

The build uses relative asset paths, so `dist/` works at a domain root or under a sub-path.

## Replacing screenshots

Replace these 16 files in `public/screenshots/` with 1500x900 WebPs of the same names:

`hero-{midnight,dracula,light,solarized,nord,contrast,glass,glass-light,ember,ember-light}.webp`,
`split.webp`, `split-light.webp`, `palette.webp`, `palette-light.webp`, `terminal.webp`, `terminal-light.webp`.

The `-light` files are shown with the Light, Solarized Light, Liquid Glass Light and Ember Light themes.
Take all hero shots of the same view, so that switching themes changes only the colours.

Some screenshots are cropped to stay readable. The `crop` and `phone` rectangles
(`[x, y, width, height]` in screenshot pixels) are in `src/App.tsx` and
`src/ThemeShowcase.tsx`; check them after a retake.

## Keeping facts in step

- Install commands: `src/Install.tsx`, from `docs/install.md`.
- Theme colours: `src/themes.css`, from `themeCatalog()` in `internal/app/themes.go`.
