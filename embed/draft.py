"""One static HTML page, one independent draft. Run with python3."""
import argparse
import os
import stat
import tempfile
from pathlib import Path


def replace(path, data):
    mode = stat.S_IMODE(path.stat().st_mode)
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as out:
        try:
            out.write(data)
            out.flush()
            os.fchmod(out.fileno(), mode)
            os.replace(out.name, path)
        finally:
            Path(out.name).unlink(missing_ok=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("start", "keep", "discard"))
    parser.add_argument("original", type=Path)
    parser.add_argument("draft", type=Path)
    parser.add_argument("baseline", type=Path)
    args = parser.parse_args()
    src, draft, base = args.original, args.draft, args.baseline
    if (any(p.is_symlink() for p in (src, draft, base))
            or any(p.resolve().is_relative_to(src.resolve().parent) for p in (draft, base))
            or len({p.resolve() for p in (src, draft, base)}) != 3):
        parser.error("Use distinct files and a private draft and baseline outside the site root, not symlinks.")
    current = src.read_bytes()
    if args.action == "start":
        if draft.exists() or base.exists():
            parser.error("A draft or baseline already exists.")
        with base.open("xb") as f:
            f.write(current)
        with draft.open("xb") as f:
            f.write(current)
        return
    if args.action == "discard":
        replace(draft, current)
        replace(base, current)
        return
    if current != base.read_bytes():
        parser.error("Original changed since preview started; resolve the conflict first.")
    approved = draft.read_bytes()
    replace(src, approved)
    replace(base, approved)


if __name__ == "__main__":
    main()
