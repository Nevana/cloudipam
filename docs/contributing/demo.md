# Publish the demo

<https://demo.cloudipam.dev> shows the web UI with sample networks. It has no
server and no database: the page answers its own API calls in the browser.
Nothing a visitor enters leaves the browser, and a reload resets it. The visitor
has the role `roles/ipam.allocator`: read everything, and create, change and
delete subnetworks and secondary ranges.

A dialog says at the start of each visit what the demo leaves out; the `?` in
the note under the top bar opens it again. Its text is in `demo/build.py`: adapt
it when the demo can do more or less.

A visitor cannot use the API, `ipamctl` or the providers here. That needs a real
server in demo mode: [Run a public demo](../how-to/run-a-public-demo.md).

## How it is built

`make demo` builds `demo/dist`. It needs Docker, Go, Python 3 and Node.js:

1. It starts a throwaway server, fills it with sample networks
   (`demo/seed.py`) and gives them three months of history (`demo/age.sql`).
2. It records what the server answers (`demo/record.py`).
3. It asks `demo/demo.js` and the server the same questions, including writes,
   and fails if an answer differs (`demo/check.mjs`).
4. It copies the unchanged files of `web/static`, `demo/demo.js` and the
   recorded data to `demo/dist` (`demo/build.py`).

So the UI and the data always match the code. Only `demo/demo.js` is written by
hand: it repeats the address rules for subnetworks and secondary ranges. CI runs
`make demo` on every pull request that changes code. If the check fails after a
change of the API or the rules, adapt `demo/demo.js`.

`demo.js` moves all recorded times forward, so the sample data looks recent
however old the build is.

## Record the README tour

The README shows a tour of the web UI, once on a desktop and once on a phone,
each in dark and light. `demo/video.js` clicks through it on a throwaway server
with the same sample networks:

```bash
make demo-video
```

This replaces `docs/images/demo-*.gif`. It also needs ffmpeg and
[Playwright](https://playwright.dev) with Chromium; `PLAYWRIGHT_MODULE` names
the path of a Playwright that Node.js does not find by itself. Record again when
a release changes how these screens look, and watch the result before you commit
it.

## Look at it locally

```bash
make demo
cd demo && npx wrangler@4 dev
```

## Deploy

The Cloudflare Worker `cloudipam-demo` serves `demo/dist` as static files,
without Worker code. `demo/wrangler.jsonc` holds the configuration. With access
to the Cloudflare account:

```bash
make demo
cd demo
npx wrangler@4 login
npx wrangler@4 deploy
```

The first deploy creates the DNS record for `demo.cloudipam.dev`. It fails if
the name already has one. Deploy again after each release; nothing does it
automatically.
