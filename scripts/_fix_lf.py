#!/usr/bin/env python3
"""Normalize scripts/*.sh to Unix LF line endings."""
from pathlib import Path

root = Path(__file__).resolve().parents[1]
for name in ("build_base.sh", "docker_e2e.sh"):
    path = root / "scripts" / name
    data = path.read_bytes().replace(b"\r\n", b"\n").replace(b"\r", b"\n")
    path.write_bytes(data)
    print(f"normalized {path}")
