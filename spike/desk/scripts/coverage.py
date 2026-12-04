#!/usr/bin/env python3
"""Per-file and per-module line coverage from `llvm-cov export` JSON, with a
threshold gate. Question 6 of docs/desktop-spike.md.

Usage: scripts/coverage.py <export.json> [Module=min% ...]
Exits 1 when a module is below its threshold.
"""
import json
import os
import sys

data = json.load(open(sys.argv[1]))
thresholds = dict(a.split("=") for a in sys.argv[2:])
root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
modules = {}
print(f"{'file':60} {'lines':>7} {'covered':>8} {'%':>6}")
for f in data["data"][0]["files"]:
    path = f["filename"]
    if not path.startswith(root + "/Sources/"):
        continue  # dependencies, tests, generated code
    rel = path[len(root) + 1:]
    module = rel.split("/")[1]
    lines = f["summary"]["lines"]
    m = modules.setdefault(module, [0, 0])
    m[0] += lines["count"]
    m[1] += lines["covered"]
    print(f"{rel:60} {lines['count']:7} {lines['covered']:8} {lines['percent']:6.1f}")
print()
failed = False
for module, (count, covered) in sorted(modules.items()):
    pct = 100.0 * covered / count if count else 100.0
    need = float(thresholds.get(module, 0))
    mark = "" if pct >= need else f"  < {need:.0f}% FAIL"
    failed |= pct < need
    print(f"{module:20} {covered:6}/{count:<6} {pct:6.1f}%{mark}")
sys.exit(1 if failed else 0)
