"""Assemble an offline release directory from complete TreeDB static exports."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import shutil
import tempfile


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def files(root):
    pointer = root / "manifest.json"
    if pointer.is_symlink():
        raise ValueError("symlink pointer")
    raw = pointer.read_bytes()
    doc = json.loads(raw)
    if not doc.get("remote_segments"):
        raise ValueError("missing Frontier segments")
    sid = doc["snapshot_id"]
    if doc["schema_version"] != 1 or not re.fullmatch("[A-Z2-7]+", sid):
        raise ValueError("expected canonical static export")
    prefix = f"snapshots/{sid}/"
    if doc["meta_file"] != prefix + "meta.tar.zst":
        raise ValueError("wrong metadata generation")
    yield prefix + "manifest.json", len(raw), hashlib.sha256(raw).hexdigest()
    yield doc["meta_file"], doc["meta_bytes"], doc["meta_sha256"]
    for segment in doc["remote_segments"]:
        sha = segment["sha256"]
        name = Path(segment["path"]).name
        if not re.fullmatch("[a-f0-9]{64}", sha) or not re.fullmatch(r"value-l[0-9]+-[0-9]+\.log", name):
            raise ValueError("invalid object")
        key = f"objects/{sha[:2]}/{sha}/{name}"
        if segment["object_key"] != key:
            raise ValueError("unexpected object key")
        yield key, segment["bytes"], sha


def stage(active, retained, out, budget):
    if out.exists() or out.is_symlink():
        raise ValueError("destination must be new")
    entries = {}
    pointer = (active / "manifest.json").read_bytes()
    total = len(pointer)
    for root in [active, *retained]:
        for key, size, sha in files(root):
            src = root / key
            if src.resolve() != root.resolve() / key or not src.is_file():
                raise ValueError(f"invalid source {key}")
            if src.stat().st_size != size or digest(src) != sha:
                raise ValueError(f"corrupt source {key}")
            if key in entries:
                if entries[key][1] != sha:
                    raise ValueError(f"immutable collision {key}")
                continue
            total += size
            entries[key] = src, sha
    if total > budget:
        raise ValueError(f"need {total} bytes, available {budget}")
    out.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=out.parent) as temp:
        dest = Path(temp) / "release"
        for key, (src, sha) in entries.items():
            target = dest / key
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(src, target)
            if digest(target) != sha:
                raise ValueError(f"copy changed {key}")
        sid = json.loads(pointer)["snapshot_id"]
        if (dest / "snapshots" / sid / "manifest.json").read_bytes() != pointer:
            raise ValueError("active pointer changed")
        (dest / "manifest.json").write_bytes(pointer)
        dest.rename(out)
    print(f"active {sid}, {len(entries)} immutable files, {total} bytes")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("active", type=Path)
    parser.add_argument("retained", nargs="*", type=Path)
    parser.add_argument("out", type=Path)
    parser.add_argument("--budget", required=True, type=int,
                        help="remaining bytes after app, legacy URLs and headroom")
    stage(**vars(parser.parse_args()))
