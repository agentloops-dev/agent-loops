# Web component gallery

Build the web app with `scripts/web.sh build` from the repository root.
Then run `node dev/index.mjs` from `Web` and open the address it prints.
Use **Light** or **Dark** to see every state in that appearance.

The gallery reads `design/components.json`. When you add a web component to
the catalog, add its sample to `Web/dev/samples.tsx`. The gallery uses the
app stylesheet and the app components. Its development server stays on
loopback, and the production build does not include the gallery.

The web test suite uses Docker to run the pinned Chromium image. Each renderer architecture has its own
references because some controls draw slightly differently. To compare
the gallery pictures on their own, build the app and run this from `Web`.

```sh
node --test test/gallery.test.mjs
```

On CI, download the `web-gallery-actual` artifact when the comparison fails.
On a local run, look at the new pictures in
`Web/node_modules/.cache/gallery-actual`. To update the references after an
intended change, run this from `Web`.

```sh
UPDATE_GALLERY=1 node --test test/gallery.test.mjs
```

Commit the updated pictures in `Web/test/Gallery/Snapshots` and request a
design review.
