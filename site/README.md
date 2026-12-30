# LANCamp - download page

The page friends open to find out what LANCamp is, download it and install it. Built with [Astro](https://astro.build) as a fully static site.
Every push to `main` deploys it to GitHub Pages at <https://oism1774.github.io/lancamp/>, so every path lives under `/lancamp/`.

## Requirements

- Node.js 22.23.4 or newer (required by Astro 7)
- npm

## Run locally

```bash
npm install
npm run dev
```

Then open <http://localhost:4321/lancamp/>. The dev server reloads on save.

## Build

```bash
npm run build
```

The static site is written to `dist/`. Deploy the contents of that folder as the site root for `/lancamp/`.

To check the production build locally:

```bash
npm run preview
```

and open <http://localhost:4321/lancamp/>.

## Project layout

```
astro.config.mjs            site + base ('/lancamp'), static output
src/pages/index.astro       the page: head/meta, camp scene, install guide, layout CSS
src/components/
  Sign.astro                a wooden sign by the trail ("what is this" texts)
  Step.astro                one step of the install guide: picture, title, text
  Download.astro            the main button: Windows, Debian or "copy the link" on phones
src/assets/                 pixel art: camp (desktop and phone), second flame frame, logo
src/styles/global.css       colour and font tokens, shared classes
src/fonts/                  Cyrillic fallbacks for Silkscreen and VT323
public/                     favicon, og.png (chat preview) and SVG marks, copied as-is
design/                     the first "coming soon" brief and references (not deployed)
```

Notes:

- A small script in `<head>` sets `data-os` on `<html>` (`win`, `deb`, `mac`, `phone`). CSS shows the matching button and guide steps, so the page also works without the script, as the Windows version.
- The download addresses never change: the `lancamp-app` release pipeline puts each new version there.
- The scene is one picture scaled by `--k` (screen pixels per art pixel). Coordinates of signs and labels are in art pixels.
- There is one main breakpoint at 860px: below it the phone picture is used and the signs are centred.
- After replacing `public/og.png`, raise `?v=` in `index.astro`, otherwise chats keep the cached picture.
- The page makes no third-party requests. Animation stops under `prefers-reduced-motion: reduce`.
