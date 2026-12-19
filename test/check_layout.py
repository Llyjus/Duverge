"""Validate the Go test tree. --sync adds missing test-only source links."""
import argparse
import os
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SUITES = {
    "game/test/integration/instance": "game/internal/instance",
    "game/test/integration/grpc": "game/internal/transport/grpc",
    "gateway/test/unit_test/login": "gateway/internal/service/html/login",
    "gateway/test/unit_test/handler": "gateway/internal/service/tcp/handler",
    "gateway/test/unit_test/game": "gateway/internal/service/tcp/game",
    "gateway/test/integration_test/chat": "gateway/internal/service/tcp/chat",
    "room/test/integration_test/operation": "room/internal/operation",
}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sync", action="store_true")
    args = parser.parse_args()
    errors = []
    for module in ("game", "gateway", "room"):
        for path in (ROOT / module).rglob("*_test.go"):
            if path.relative_to(ROOT / module).parts[0] != "test":
                errors.append(f"Misplaced test: {path}")
    for suite, package in SUITES.items():
        dest = ROOT / suite
        for path in (ROOT / package).glob("*.go"):
            if path.name.endswith("_test.go"):
                continue
            link = dest / f"source_{path.stem}_test.go"
            if args.sync and not link.exists() and not link.is_symlink():
                link.symlink_to(os.path.relpath(path, dest))
            if not link.is_symlink() or link.resolve() != path:
                errors.append(f"Missing or incorrect source link: {link}")
        for link in dest.glob("source_*_test.go"):
            if not link.is_file():
                errors.append(f"Stale source link: {link}")
    if errors:
        raise SystemExit("\n".join(errors))
    print("Go test layout OK")


if __name__ == "__main__":
    main()
