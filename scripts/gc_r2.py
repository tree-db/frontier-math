"""Grace-window mark-and-sweep garbage collector for R2 snapshot buckets."""
import argparse
from datetime import datetime, timedelta, timezone
import json
import os
from pathlib import Path
import re
import sys

import boto3
from botocore.config import Config
from botocore.exceptions import ClientError

from stage_r2 import ALLOWED_BUCKETS, POINTER

SNAPSHOT_ID_RE = re.compile(r"[A-Z2-7]+")
SNAPSHOT_MANIFEST_RE = re.compile(r"snapshots/([^/]+)/manifest\.json")
SHA256_RE = re.compile(r"[a-f0-9]{64}")
SEGMENT_NAME_RE = re.compile(r"value-l[0-9]+-[0-9]+\.log")


def _is_non_negative_int(value):
    return isinstance(value, int) and not isinstance(value, bool) and value >= 0


def _to_utc(dt):
    if dt.tzinfo is None:
        return dt.replace(tzinfo=timezone.utc)
    return dt.astimezone(timezone.utc)


def _parse_created_at(value):
    if not isinstance(value, str) or not value:
        raise ValueError("invalid created_at_utc")
    normalized = value[:-1] + "+00:00" if value.endswith("Z") else value
    try:
        return _to_utc(datetime.fromisoformat(normalized))
    except ValueError as exc:
        raise ValueError(f"invalid created_at_utc: {value}") from exc


def validate_manifest(doc, expected_sid=None):
    """Validate a canonical v1 snapshot manifest and return its fields."""
    if not isinstance(doc, dict):
        raise ValueError("manifest must be a JSON object")
    schema_version = doc.get("schema_version")
    if isinstance(schema_version, bool) or schema_version != 1:
        raise ValueError("expected canonical static export")
    sid = doc.get("snapshot_id")
    if not isinstance(sid, str) or not SNAPSHOT_ID_RE.fullmatch(sid):
        raise ValueError("invalid snapshot_id")
    if expected_sid is not None and sid != expected_sid:
        raise ValueError(f"snapshot_id {sid} does not match path {expected_sid}")
    prefix = f"snapshots/{sid}/"
    meta_file = doc.get("meta_file")
    if meta_file != prefix + "meta.tar.zst":
        raise ValueError("wrong metadata generation")
    meta_bytes = doc.get("meta_bytes")
    if not _is_non_negative_int(meta_bytes):
        raise ValueError("invalid meta_bytes")
    meta_sha256 = doc.get("meta_sha256")
    if not isinstance(meta_sha256, str) or not SHA256_RE.fullmatch(meta_sha256):
        raise ValueError("invalid meta_sha256")
    segments = doc.get("remote_segments")
    if not isinstance(segments, list) or not segments:
        raise ValueError("missing Frontier segments")
    segment_keys = []
    segment_sizes = {}
    for segment in segments:
        if not isinstance(segment, dict):
            raise ValueError("invalid segment entry")
        sha = segment.get("sha256")
        path = segment.get("path")
        if not isinstance(sha, str) or not SHA256_RE.fullmatch(sha) or not isinstance(path, str):
            raise ValueError("invalid object")
        name = Path(path).name
        if not SEGMENT_NAME_RE.fullmatch(name):
            raise ValueError("invalid object")
        key = f"objects/{sha[:2]}/{sha}/{name}"
        if segment.get("object_key") != key:
            raise ValueError("unexpected object key")
        size = segment.get("bytes")
        if not _is_non_negative_int(size):
            raise ValueError("invalid segment bytes")
        segment_keys.append(key)
        segment_sizes[key] = size
    return {
        "snapshot_id": sid,
        "manifest_key": prefix + "manifest.json",
        "meta_file": meta_file,
        "meta_bytes": meta_bytes,
        "segment_keys": segment_keys,
        "segment_sizes": segment_sizes,
        "created_at_utc": _parse_created_at(doc["created_at_utc"]) if "created_at_utc" in doc else None,
    }


def _snapshot_keys(info):
    return {info["manifest_key"], info["meta_file"], *info["segment_keys"]}


def _snapshot_sizes(info, objects):
    sizes = {}
    manifest_key = info["manifest_key"]
    if manifest_key in objects:
        sizes[manifest_key] = objects[manifest_key]["Size"]
    meta_file = info["meta_file"]
    sizes[meta_file] = objects[meta_file]["Size"] if meta_file in objects else info["meta_bytes"]
    for key in info["segment_keys"]:
        sizes[key] = objects[key]["Size"] if key in objects else info["segment_sizes"][key]
    return sizes


def load_protected_keys(path):
    """Load protected R2 keys from a JSON key list or canonical snapshot manifest."""
    file_path = Path(path)
    if not file_path.is_file():
        raise ValueError(f"protect-keys file not found: {file_path}")
    try:
        doc = json.loads(file_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise ValueError(f"invalid protect-keys JSON: {file_path}") from exc
    if isinstance(doc, list):
        keys = set()
        for item in doc:
            if not isinstance(item, str) or not item:
                raise ValueError("protect-keys list entries must be non-empty strings")
            keys.add(item)
        return keys
    if isinstance(doc, dict):
        info = validate_manifest(doc)
        return _snapshot_keys(info)
    raise ValueError("protect-keys JSON must be a list of keys or a snapshot manifest object")


def _projected_size(snapshot_ids, snapshots, objects, protect_keys):
    key_sizes = {}
    for sid in snapshot_ids:
        for key, size in _snapshot_sizes(snapshots[sid], objects).items():
            key_sizes[key] = size
    for key in protect_keys:
        if key not in key_sizes:
            key_sizes[key] = objects[key]["Size"] if key in objects else 0
    return sum(key_sizes.values())


def _delete_keys(client, bucket, keys):
    for start in range(0, len(keys), 1000):
        batch = keys[start:start + 1000]
        response = client.delete_objects(
            Bucket=bucket,
            Delete={"Objects": [{"Key": key} for key in batch], "Quiet": True},
        )
        errors = response.get("Errors") or []
        if errors:
            raise RuntimeError(f"failed to delete objects in {bucket}: {errors}")


def gc(client, bucket, grace_days=7, max_bytes=None, protect_keys=None, apply=False, now=None):
    """Plan and optionally apply two-phase grace-window GC on an R2 snapshot bucket."""
    if bucket not in ALLOWED_BUCKETS:
        raise ValueError(f"unsupported bucket {bucket}")
    if grace_days < 0:
        raise ValueError("grace_days must be non-negative")
    if max_bytes is not None and max_bytes <= 0:
        raise ValueError("max_bytes must be positive")
    protected = set(protect_keys or ())
    current_time = _to_utc(now if now is not None else datetime.now(timezone.utc))
    cutoff = current_time - timedelta(days=grace_days)

    # 1. Fail closed on missing or invalid active pointer.
    try:
        pointer_raw = client.get_object(Bucket=bucket, Key=POINTER)["Body"].read()
    except ClientError as exc:
        raise ValueError(f"missing or unreadable active pointer {POINTER}") from exc
    try:
        pointer_doc = json.loads(pointer_raw)
    except json.JSONDecodeError as exc:
        raise ValueError(f"corrupt active pointer {POINTER}") from exc
    if not isinstance(pointer_doc, dict):
        raise ValueError(f"invalid active pointer {POINTER}")
    schema_version = pointer_doc.get("schema_version")
    if isinstance(schema_version, bool) or schema_version != 1:
        raise ValueError(f"invalid schema_version in {POINTER}")
    active_id = pointer_doc.get("snapshot_id")
    if not isinstance(active_id, str) or not SNAPSHOT_ID_RE.fullmatch(active_id):
        raise ValueError(f"invalid snapshot_id in {POINTER}")

    # 2. Enumerate bucket objects.
    pages = client.get_paginator("list_objects_v2").paginate(Bucket=bucket)
    objects = {
        item["Key"]: item
        for page in pages
        for item in page.get("Contents", [])
    }

    # 3. Read and validate all snapshots/*/manifest.json.
    snapshots = {}
    for key, item in objects.items():
        match = SNAPSHOT_MANIFEST_RE.fullmatch(key)
        if not match:
            continue
        expected_sid = match.group(1)
        raw = client.get_object(Bucket=bucket, Key=key)["Body"].read()
        try:
            doc = json.loads(raw)
        except json.JSONDecodeError as exc:
            raise ValueError(f"corrupt snapshot manifest {key}") from exc
        info = validate_manifest(doc, expected_sid=expected_sid)
        last_modified = _to_utc(item["LastModified"])
        info["sort_time"] = info["created_at_utc"] if info["created_at_utc"] is not None else last_modified
        snapshots[expected_sid] = info

    if active_id not in snapshots:
        raise ValueError(f"active snapshot {active_id} missing from snapshots/{active_id}/manifest.json")

    ordered_ids = sorted(
        snapshots.keys(),
        key=lambda sid: (snapshots[sid]["sort_time"], sid),
        reverse=True,
    )

    # 4. Select keep_snapshots.
    other_ids = [sid for sid in ordered_ids if sid != active_id]
    previous_id = other_ids[0] if other_ids else None
    pinned_ids = {active_id}
    if previous_id is not None:
        pinned_ids.add(previous_id)

    keep_set = set(pinned_ids)
    for sid in ordered_ids:
        if (current_time - snapshots[sid]["sort_time"]) < timedelta(days=grace_days):
            keep_set.add(sid)

    if max_bytes is not None:
        pinned_size = _projected_size(pinned_ids, snapshots, objects, protected)
        if pinned_size > max_bytes:
            warning = (
                f"WARNING: pinned snapshots {sorted(pinned_ids)} + protected keys require "
                f"{pinned_size} bytes, exceeding max_bytes {max_bytes}"
            )
            print(warning, file=sys.stderr)
            raise ValueError(warning)
        while _projected_size(keep_set, snapshots, objects, protected) > max_bytes:
            droppable = [sid for sid in ordered_ids if sid in keep_set and sid not in pinned_ids]
            if not droppable:
                break
            keep_set.remove(droppable[-1])

    kept_snapshots = [sid for sid in ordered_ids if sid in keep_set]
    dropped_snapshots = [sid for sid in ordered_ids if sid not in keep_set]

    # 5. Compute keep_keys.
    keep_keys = set(protected)
    for sid in kept_snapshots:
        keep_keys.update(_snapshot_keys(snapshots[sid]))

    # 6. Plan deletions (Phase 1: dropped snapshot prefixes, Phase 2: aged unreferenced objects).
    drop_prefixes = tuple(f"snapshots/{sid}/" for sid in dropped_snapshots)
    delete_snapshot_keys = sorted(
        key for key in objects
        if drop_prefixes and key.startswith(drop_prefixes) and key not in protected
    )
    delete_object_keys = sorted(
        key for key, item in objects.items()
        if key.startswith("objects/")
        and key not in keep_keys
        and _to_utc(item["LastModified"]) < cutoff
    )

    deleted_set = set(delete_snapshot_keys) | set(delete_object_keys)
    reclaim_bytes = sum(objects[key]["Size"] for key in deleted_set)
    retained_bytes = sum(item["Size"] for key, item in objects.items() if key not in deleted_set)

    # 7. Report plan and apply only when explicitly requested.
    summary = {
        "active": active_id,
        "kept_snapshots": kept_snapshots,
        "dropped_snapshots": dropped_snapshots,
        "delete_snapshot_keys": delete_snapshot_keys,
        "delete_object_keys": delete_object_keys,
        "reclaim_bytes": reclaim_bytes,
        "retained_bytes": retained_bytes,
        "applied": bool(apply),
    }
    print(json.dumps(summary, indent=2))
    if not apply:
        return summary

    if delete_snapshot_keys:
        _delete_keys(client, bucket, delete_snapshot_keys)
    if delete_object_keys:
        _delete_keys(client, bucket, delete_object_keys)
    return summary


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bucket", required=True, choices=ALLOWED_BUCKETS,
                        help="target R2 snapshot bucket")
    parser.add_argument("--grace-days", type=float, default=7,
                        help="minimum age in days before unreferenced snapshots/objects may be deleted")
    parser.add_argument("--max-bytes", type=int, default=None,
                        help="maximum deduplicated retained bytes (never drops active or previous)")
    parser.add_argument("--protect-keys-from", type=Path, default=None,
                        help="JSON file with key list or canonical snapshot manifest to protect")
    parser.add_argument("--apply", action="store_true",
                        help="delete planned keys (Phase 1 snapshot keys before Phase 2 objects)")
    args = parser.parse_args()
    account = os.environ["R2_ACCOUNT_ID"]
    if not re.fullmatch("[a-f0-9]{32}", account):
        parser.error("invalid R2 account ID")
    protected_keys = load_protected_keys(args.protect_keys_from) if args.protect_keys_from else set()
    s3 = boto3.client("s3", region_name="auto",
                      endpoint_url=f"https://{account}.r2.cloudflarestorage.com",
                      aws_access_key_id=os.environ["R2_ACCESS_KEY_ID"],
                      aws_secret_access_key=os.environ["R2_SECRET_ACCESS_KEY"],
                      config=Config(request_checksum_calculation="when_required",
                                    response_checksum_validation="when_required"))
    gc(s3, bucket=args.bucket, grace_days=args.grace_days, max_bytes=args.max_bytes,
       protect_keys=protected_keys, apply=args.apply)
