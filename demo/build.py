"""Puts the browser demo together in demo/dist: the unchanged web UI, demo.js and the recorded data.

build.py <data.json> <openapi.json>
"""

import json
import pathlib
import shutil
import sys

HERE = pathlib.Path(__file__).parent
REPO = HERE.parent

BAR = """<aside class="demo-bar" aria-label="About this demo">
    <span><a href="https://cloudipam.dev">cloudipam</a> demo<span class="long"> with sample data. It runs only in your browser; a reload resets it.</span></span>
    <a class="btn small demo-try" href="/explorer/stage/{stage}">Try it<span class="long">: add a subnetwork</span></a>
    <button type="button" class="btn small icon demo-about" aria-label="What is in this demo?">?</button>
    <button type="button" class="btn small icon demo-hide" aria-label="Hide this note">×</button>
  </aside>

  <main>"""

INTRO = """<dialog id="demo-intro" aria-labelledby="demo-intro-title">
    <div class="m-head"><h2 class="t" id="demo-intro-title">This is a demo</h2></div>
    <div class="m-body">
      <p>Look around and try things out. The networks are made up, and not every feature of cloudipam is included.</p>
      <h3>You can</h3>
      <ul>
        <li>browse networks, free space, alerts and the activity log</li>
        <li>add, change and delete subnetworks and secondary ranges</li>
      </ul>
      <h3>Not in the demo</h3>
      <ul>
        <li>creating organizations, blocks and stages, and importing</li>
        <li>managing users, access and API tokens</li>
        <li>the REST API, <code>ipamctl</code> and the OpenTofu and Crossplane providers</li>
      </ul>
      <p>Everything stays in your browser, and a reload resets it.</p>
    </div>
    <div class="m-foot">
      <a class="btn" href="https://cloudipam.dev/#quick-start">Install cloudipam</a>
      <button type="button" class="btn primary demo-start" autofocus>Start the demo</button>
    </div>
  </dialog>
  <div id="toasts">"""


def main(data_file, openapi_file):
    out = HERE / "dist"
    shutil.rmtree(out, ignore_errors=True)
    shutil.copytree(REPO / "web/static", out)
    for name in ("demo.js", "demo.css", "_headers"):
        shutil.copy(HERE / name, out)
    shutil.copy(data_file, out / "data.json")
    shutil.copy(openapi_file, out / "openapi.json")
    shutil.copy(REPO / "api/openapi.yaml", out)

    data = json.loads(pathlib.Path(data_file).read_text(encoding="utf-8"))
    block = next(b["id"] for b in data["blocks"] if b["name"] == "aws-main")
    stage = next(s["id"] for s in data["stages"] if s["block_id"] == block and s["name"] == "dev")

    html = (out / "index.html").read_text(encoding="utf-8")
    for old, new in (
        ("<title>cloudipam</title>", "<title>cloudipam demo</title>"),
        ('<script src="/boot.js">', '<script src="/demo.js"></script>\n  <script src="/boot.js">'),
        ("</head>", '  <link rel="stylesheet" href="/demo.css">\n</head>'),
        ("<main>", BAR.format(stage=stage)),
        ('<div id="toasts">', INTRO),
        # Any sign-in works; filled in, so nobody types a real password.
        ('autocomplete="username"', 'autocomplete="off" value="demo@acme.example"'),
        ('autocomplete="current-password"', 'autocomplete="off" value="demo-password"'),
    ):
        if html.count(old) != 1:
            sys.exit(f"web/static/index.html has {html.count(old)} times {old!r}, expected once: adapt demo/build.py")
        html = html.replace(old, new)
    (out / "index.html").write_text(html, encoding="utf-8")


main(*sys.argv[1:3])
