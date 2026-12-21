"""Publish a verified Frontier export to an allowed R2 snapshot bucket."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re

import boto3
from botocore.config import Config

from stage_retained import digest, files

BUCKET = "frontier-math-snapshots-staging"
PROD_BUCKET = "frontier-math-snapshots-prod"
ALLOWED_BUCKETS = (BUCKET, PROD_BUCKET)
POINTER = "manifest.json"
PREVIOUS_POINTER = "previous_snapshot.json"
LIMIT = 8_000_000_000


_MISSING = object()


def _resolve_prior_id(prior_doc, current):
    """Resolve prior snapshot_id from previous_snapshot.json against active current.

    Returns a snapshot ID string, explicit None (no previous snapshot), or
    _MISSING when prior history is unknown (key absent).
    """
    if not isinstance(prior_doc, dict):
        return _MISSING
    pending_prev = prior_doc.get("pending_previous")
    if isinstance(pending_prev, str):
        if pending_prev != current:
            return pending_prev
        if "snapshot_id" in prior_doc:
            value = prior_doc["snapshot_id"]
            if value is None or isinstance(value, str):
                return value
        return _MISSING
    if "snapshot_id" in prior_doc:
        value = prior_doc["snapshot_id"]
        if value is None or isinstance(value, str):
            return value
    return _MISSING


def _reconcile_pending(client, bucket, current, existing):
    """Clear any stale pending_previous in previous_snapshot.json against current."""
    if PREVIOUS_POINTER not in existing:
        return _MISSING
    prior_obj = client.get_object(Bucket=bucket, Key=PREVIOUS_POINTER)
    prior_doc = json.loads(prior_obj["Body"].read())
    resolved = _resolve_prior_id(prior_doc, current)
    if isinstance(prior_doc, dict) and isinstance(prior_doc.get("pending_previous"), str):
        if resolved is _MISSING:
            client.delete_object(Bucket=bucket, Key=PREVIOUS_POINTER)
        else:
            reconciled = json.dumps({"snapshot_id": resolved}).encode()
            client.put_object(Bucket=bucket, Key=PREVIOUS_POINTER, Body=reconciled,
                              ContentType="application/json", CacheControl="no-cache",
                              IfMatch=prior_obj["ETag"])
    return resolved


def publish(client, root, expected, budget, apply=False, bucket=BUCKET, limit=LIMIT):
    if bucket not in ALLOWED_BUCKETS:
        raise ValueError(f"unsupported bucket {bucket}")
    if not 0 < budget <= limit:
        raise ValueError("budget must be positive and within the bucket limit")
    raw = (root / POINTER).read_bytes()
    sid = json.loads(raw)["snapshot_id"]
    entries = {}
    for key, size, sha in files(root):
        src = root / key
        if (src.resolve() != root.resolve() / key or src.stat().st_size != size
                or digest(src) != sha or key in entries):
            raise ValueError(f"invalid export entry {key}")
        entries[key] = (size, sha)
    if entries[f"snapshots/{sid}/manifest.json"][1] != hashlib.sha256(raw).hexdigest():
        raise ValueError("local pointer changed")

    pages = client.get_paginator("list_objects_v2").paginate(Bucket=bucket)
    existing = {x["Key"]: x["Size"] for page in pages for x in page.get("Contents", [])}
    condition = {"IfNoneMatch": "*"}
    current = "empty"
    if POINTER in existing:
        previous = client.get_object(Bucket=bucket, Key=POINTER)
        current = json.loads(previous["Body"].read())["snapshot_id"]
        condition = {"IfMatch": previous["ETag"]}
    if expected != current:
        raise ValueError(f"expected {expected}, found {current}")
    prev_raw = None
    pending_raw = None
    if current == "empty":
        prev_raw = json.dumps({"snapshot_id": None}).encode()
    elif current != sid:
        prev_doc = {"snapshot_id": current}
        prev_raw = json.dumps(prev_doc).encode()
        pending_doc = {"pending_previous": current}
        if PREVIOUS_POINTER in existing:
            prior = json.loads(client.get_object(Bucket=bucket, Key=PREVIOUS_POINTER)["Body"].read())
            resolved_prior = _resolve_prior_id(prior, current)
            if resolved_prior is not _MISSING:
                pending_doc["snapshot_id"] = resolved_prior
        pending_raw = json.dumps(pending_doc).encode()
    planned = {**existing, **{k: v[0] for k, v in entries.items()}, POINTER: len(raw)}
    if prev_raw is not None:
        planned[PREVIOUS_POINTER] = max(len(prev_raw), len(pending_raw) if pending_raw is not None else 0)
    size = sum(planned.values())
    if size > budget:
        raise ValueError(f"need {size} bytes, bucket budget {budget}")
    print(f"{current} -> {sid}, {size} bytes retained, {len(entries.keys() - existing.keys())} new objects")
    if not apply:
        return

    for key, (length, sha) in entries.items():
        if key not in existing:
            with (root / key).open("rb") as body:
                client.put_object(Bucket=bucket, Key=key, Body=body, ContentLength=length,
                                  IfNoneMatch="*", ContentType="application/octet-stream")
        obj = client.get_object(Bucket=bucket, Key=key)
        check = hashlib.sha256()
        with obj["Body"] as stream:
            while chunk := stream.read(1024 * 1024):
                check.update(chunk)
        if obj["ContentLength"] != length or check.hexdigest() != sha:
            raise ValueError(f"remote mismatch {key}")
    if pending_raw is not None:
        client.put_object(Bucket=bucket, Key=PREVIOUS_POINTER, Body=pending_raw,
                          ContentType="application/json", CacheControl="no-cache")
    client.put_object(Bucket=bucket, Key=POINTER, Body=raw, ContentType="application/json",
                      CacheControl="no-cache", **condition)
    if client.get_object(Bucket=bucket, Key=POINTER)["Body"].read() != raw:
        raise ValueError("pointer readback mismatch")
    if prev_raw is not None:
        client.put_object(Bucket=bucket, Key=PREVIOUS_POINTER, Body=prev_raw,
                          ContentType="application/json", CacheControl="no-cache")
    elif current == sid:
        _reconcile_pending(client, bucket, current, existing)
    print(f"verified pointer {sid} in {bucket}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    parser.add_argument("--expected", required=True, help="previous snapshot ID or empty")
    parser.add_argument("--budget", required=True, type=int, help="available bucket bytes")
    parser.add_argument("--bucket", default=BUCKET, choices=ALLOWED_BUCKETS,
                        help="target R2 snapshot bucket")
    parser.add_argument("--limit", default=LIMIT, type=int,
                        help="maximum allowed bucket byte limit")
    parser.add_argument("--apply", action="store_true", help="write objects and switch pointer")
    args = parser.parse_args()
    account = os.environ["R2_ACCOUNT_ID"]
    if not re.fullmatch("[a-f0-9]{32}", account):
        parser.error("invalid R2 account ID")
    s3 = boto3.client("s3", region_name="auto",
                      endpoint_url=f"https://{account}.r2.cloudflarestorage.com",
                      aws_access_key_id=os.environ["R2_ACCESS_KEY_ID"],
                      aws_secret_access_key=os.environ["R2_SECRET_ACCESS_KEY"],
                      config=Config(request_checksum_calculation="when_required",
                                    response_checksum_validation="when_required"))
    publish(s3, **vars(args))
