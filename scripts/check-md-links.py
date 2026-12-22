#!/usr/bin/env python3
"""Fail when a relative link or anchor in a tracked Markdown file does not resolve.

External links are not checked. Usage: scripts/check-md-links.py
"""
import os
import re
import subprocess
import sys


def slug(heading):
    heading = re.sub(r"`", "", heading.strip().lower())
    return re.sub(r"[^\w\- ]", "", heading).replace(" ", "-")


def lines_outside_fences(path):
    fence = False
    for n, line in enumerate(open(path, encoding="utf-8").read().split("\n"), 1):
        if line.startswith("```"):
            fence = not fence
        elif not fence:
            yield n, line


def anchors(path):
    found = set()
    for _, line in lines_outside_fences(path):
        m = re.match(r"^#{1,6} (.*)", line)
        if m:
            found.add(slug(m.group(1)))
    return found


files = subprocess.check_output(
    ["git", "ls-files", "--cached", "--others", "--exclude-standard", "*.md"], text=True
).split()
bad = 0
for f in files:
    for n, line in lines_outside_fences(f):
        for m in re.finditer(r"\]\(([^)\s]+)\)", line):
            target = m.group(1)
            if re.match(r"(https?:|mailto:)", target):
                continue
            path, _, anchor = target.partition("#")
            dest = f if path == "" else os.path.normpath(os.path.join(os.path.dirname(f), path))
            if not os.path.exists(dest):
                print(f"{f}:{n}: broken link {target}")
                bad += 1
            elif anchor and dest.endswith(".md") and anchor not in anchors(dest):
                print(f"{f}:{n}: broken anchor {target}")
                bad += 1
sys.exit(1 if bad else 0)
