"""Generate fixed aliases for a verified legacy Frontier release on the custom host."""
import argparse
import json
from pathlib import Path
import re

from stage_retained import digest


def generate(legacy, release):
    doc = json.loads((legacy / "manifest.json").read_bytes())
    routes = {}
    for row in doc["remote_segments"]:
        sha = row["sha256"]
        path = row["path"]
        if not re.fullmatch(r"(?:leaf|value)_vlog/value-l[0-9]+-[0-9]+\.log", path):
            raise ValueError(path)
        if row["url"] != "./release/segments/" + path or not re.fullmatch("[a-f0-9]{64}", sha):
            raise ValueError(row["url"])
        key = f"objects/{sha[:2]}/{sha}/{Path(path).name}"
        old = "/release/segments/" + path
        obj = release / key
        if old in routes or obj.stat().st_size != row["size"] or digest(obj) != sha:
            raise ValueError(f"unverified alias {old}")
        routes[old] = "/release/" + key
    if not routes:
        raise ValueError("empty legacy manifest")
    print("export default " + json.dumps(routes, sort_keys=True, indent=2) + ";")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("legacy", type=Path)
    parser.add_argument("release", type=Path)
    generate(**vars(parser.parse_args()))
