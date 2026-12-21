from datetime import datetime, timedelta, timezone
import hashlib
import json
from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))

import boto3
from moto import mock_aws

from gc_r2 import gc, load_protected_keys
from stage_r2 import POINTER, PREVIOUS_POINTER, PROD_BUCKET, publish
from test_stage_r2 import fixture


def make_snapshot(sid, segments, created_at_utc=None):
    """Build manifest bytes, meta bytes, and segment entries for a snapshot."""
    meta = f"meta-{sid}".encode()
    remote_segments = []
    objects = {}
    for name, data in segments:
        sha = hashlib.sha256(data).hexdigest()
        key = f"objects/{sha[:2]}/{sha}/{name}"
        remote_segments.append({
            "sha256": sha,
            "bytes": len(data),
            "path": name,
            "object_key": key,
        })
        objects[key] = data
    doc = {
        "schema_version": 1,
        "snapshot_id": sid,
        "meta_file": f"snapshots/{sid}/meta.tar.zst",
        "meta_bytes": len(meta),
        "meta_sha256": hashlib.sha256(meta).hexdigest(),
        "remote_segments": remote_segments,
    }
    if created_at_utc is not None:
        doc["created_at_utc"] = created_at_utc
    manifest = json.dumps(doc).encode()
    return manifest, meta, objects


class _AgedPaginator:
    def __init__(self, real_paginator, overrides, default_time):
        self._real = real_paginator
        self._overrides = overrides
        self._default_time = default_time

    def paginate(self, **kwargs):
        for page in self._real.paginate(**kwargs):
            contents = []
            for item in page.get("Contents", []):
                entry = dict(item)
                entry["LastModified"] = self._overrides.get(item["Key"], self._default_time)
                contents.append(entry)
            updated = dict(page)
            updated["Contents"] = contents
            yield updated


def _wrap_last_modified(client, overrides, default_time):
    real_get_paginator = client.get_paginator

    def get_paginator(operation_name):
        paginator = real_get_paginator(operation_name)
        if operation_name == "list_objects_v2":
            return _AgedPaginator(paginator, overrides, default_time)
        return paginator

    client.get_paginator = get_paginator


@mock_aws
class GcR2Tests(unittest.TestCase):
    def setUp(self):
        self.now = datetime(2026, 4, 15, 12, 0, 0, tzinfo=timezone.utc)
        self.s3 = boto3.client("s3", region_name="us-east-1")
        self.s3.create_bucket(Bucket=PROD_BUCKET)
        self.times = {}

    def put_snapshot(self, sid, segments, created_at_utc=None, last_modified=None, make_active=False):
        manifest, meta, objects = make_snapshot(sid, segments, created_at_utc=created_at_utc)
        manifest_key = f"snapshots/{sid}/manifest.json"
        meta_key = f"snapshots/{sid}/meta.tar.zst"
        self.s3.put_object(Bucket=PROD_BUCKET, Key=manifest_key, Body=manifest)
        self.s3.put_object(Bucket=PROD_BUCKET, Key=meta_key, Body=meta)
        if last_modified is not None:
            self.times[manifest_key] = last_modified
            self.times[meta_key] = last_modified
        for key, data in objects.items():
            self.s3.put_object(Bucket=PROD_BUCKET, Key=key, Body=data)
            if last_modified is not None:
                self.times[key] = last_modified
        if make_active:
            self.s3.put_object(Bucket=PROD_BUCKET, Key=POINTER, Body=manifest)
            if last_modified is not None:
                self.times[POINTER] = last_modified
        return manifest, meta, objects

    def list_keys(self):
        resp = self.s3.list_objects_v2(Bucket=PROD_BUCKET)
        return {item["Key"] for item in resp.get("Contents", [])}

    def put_previous(self, sid):
        self.s3.put_object(
            Bucket=PROD_BUCKET,
            Key=PREVIOUS_POINTER,
            Body=json.dumps({"snapshot_id": sid}).encode(),
        )

    def test_1_dry_run_reports_exact_plan_and_deletes_zero(self):
        old_time = self.now - timedelta(days=10)
        new_time = self.now - timedelta(days=1)
        _, _, old_objs = self.put_snapshot(
            "OLD", [("value-l0-1.log", b"old-only")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
        )
        self.put_snapshot(
            "PREV", [("value-l0-1.log", b"prev-data")],
            created_at_utc=(self.now - timedelta(days=8)).isoformat().replace("+00:00", "Z"),
            last_modified=self.now - timedelta(days=8),
        )
        self.put_snapshot(
            "ACTIVE", [("value-l0-1.log", b"active-data")],
            created_at_utc=new_time.isoformat().replace("+00:00", "Z"),
            last_modified=new_time,
            make_active=True,
        )
        self.put_previous("PREV")
        _wrap_last_modified(self.s3, self.times, self.now)
        before = self.list_keys()
        plan = gc(self.s3, PROD_BUCKET, grace_days=7, apply=False, now=self.now)
        self.assertEqual(plan["active"], "ACTIVE")
        self.assertEqual(plan["kept_snapshots"], ["ACTIVE", "PREV"])
        self.assertEqual(plan["dropped_snapshots"], ["OLD"])
        self.assertEqual(
            plan["delete_snapshot_keys"],
            ["snapshots/OLD/manifest.json", "snapshots/OLD/meta.tar.zst"],
        )
        self.assertEqual(plan["delete_object_keys"], sorted(old_objs.keys()))
        self.assertFalse(plan["applied"])
        self.assertEqual(self.list_keys(), before)

    def test_2_rapid_three_build_keeps_active_previous_and_grace_deletes_fourth_in_order(self):
        old_time = self.now - timedelta(days=12)
        t3 = self.now - timedelta(hours=3)
        t2 = self.now - timedelta(hours=2)
        t1 = self.now - timedelta(hours=1)
        _, _, old_objs = self.put_snapshot(
            "SNAPD", [("value-l0-1.log", b"snapd-data")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
        )
        self.put_snapshot(
            "SNAPC", [("value-l0-1.log", b"snapc-data")],
            created_at_utc=t3.isoformat().replace("+00:00", "Z"),
            last_modified=t3,
        )
        self.put_snapshot(
            "SNAPB", [("value-l0-1.log", b"snapb-data")],
            created_at_utc=t2.isoformat().replace("+00:00", "Z"),
            last_modified=t2,
        )
        self.put_snapshot(
            "SNAPA", [("value-l0-1.log", b"snapa-data")],
            created_at_utc=t1.isoformat().replace("+00:00", "Z"),
            last_modified=t1,
            make_active=True,
        )
        self.put_previous("SNAPB")
        _wrap_last_modified(self.s3, self.times, self.now)

        deleted_order = []
        real_delete = self.s3.delete_objects

        def record_delete(**kwargs):
            deleted_order.append([obj["Key"] for obj in kwargs["Delete"]["Objects"]])
            return real_delete(**kwargs)

        self.s3.delete_objects = record_delete
        plan = gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertEqual(plan["kept_snapshots"], ["SNAPA", "SNAPB", "SNAPC"])
        self.assertEqual(plan["dropped_snapshots"], ["SNAPD"])
        self.assertEqual(len(deleted_order), 3)
        self.assertEqual(deleted_order[0], ["snapshots/SNAPD/meta.tar.zst"])
        self.assertEqual(deleted_order[1], ["snapshots/SNAPD/manifest.json"])
        self.assertEqual(deleted_order[2], sorted(old_objs.keys()))
        remaining = self.list_keys()
        for key in deleted_order[0] + deleted_order[1] + deleted_order[2]:
            self.assertNotIn(key, remaining)

    def test_3_unreferenced_young_object_kept_for_inflight_safety(self):
        new_time = self.now - timedelta(days=1)
        old_time = self.now - timedelta(days=10)
        self.put_snapshot(
            "ACTIVE", [("value-l0-1.log", b"active")],
            created_at_utc=new_time.isoformat().replace("+00:00", "Z"),
            last_modified=new_time,
            make_active=True,
        )
        young_sha = hashlib.sha256(b"inflight").hexdigest()
        young_key = f"objects/{young_sha[:2]}/{young_sha}/value-l0-9.log"
        old_sha = hashlib.sha256(b"stale").hexdigest()
        old_key = f"objects/{old_sha[:2]}/{old_sha}/value-l0-8.log"
        self.s3.put_object(Bucket=PROD_BUCKET, Key=young_key, Body=b"inflight")
        self.s3.put_object(Bucket=PROD_BUCKET, Key=old_key, Body=b"stale")
        self.times[young_key] = self.now - timedelta(hours=12)
        self.times[old_key] = old_time
        _wrap_last_modified(self.s3, self.times, self.now)

        plan = gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertEqual(plan["delete_object_keys"], [old_key])
        remaining = self.list_keys()
        self.assertIn(young_key, remaining)
        self.assertNotIn(old_key, remaining)

    def test_4_shared_deduplicated_object_referenced_by_previous_is_kept(self):
        old_time = self.now - timedelta(days=14)
        mid_time = self.now - timedelta(days=10)
        new_time = self.now - timedelta(days=1)
        shared = b"shared-segment"
        _, _, old_objs = self.put_snapshot(
            "OLD", [("value-l0-1.log", shared), ("value-l0-2.log", b"old-unique")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
        )
        shared_key = [k for k in old_objs if k.endswith("value-l0-1.log")][0]
        old_unique_key = [k for k in old_objs if k.endswith("value-l0-2.log")][0]
        self.put_snapshot(
            "PREV", [("value-l0-1.log", shared)],
            created_at_utc=mid_time.isoformat().replace("+00:00", "Z"),
            last_modified=mid_time,
        )
        self.put_snapshot(
            "ACTIVE", [("value-l0-3.log", b"active-only")],
            created_at_utc=new_time.isoformat().replace("+00:00", "Z"),
            last_modified=new_time,
            make_active=True,
        )
        self.put_previous("PREV")
        # Keep the shared object aged past grace_days to prove keep_keys protects it.
        self.times[shared_key] = old_time
        _wrap_last_modified(self.s3, self.times, self.now)

        plan = gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertEqual(plan["delete_object_keys"], [old_unique_key])
        self.assertIn(shared_key, self.list_keys())

    def test_5_protect_keys_from_list_and_manifest_and_fail_closed(self):
        old_time = self.now - timedelta(days=15)
        new_time = self.now - timedelta(days=1)
        legacy_manifest, _, legacy_objs = self.put_snapshot(
            "LEGACY", [("value-l0-1.log", b"legacy-data")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
        )
        self.put_snapshot(
            "PREV", [("value-l0-1.log", b"prev-data")],
            created_at_utc=(self.now - timedelta(days=9)).isoformat().replace("+00:00", "Z"),
            last_modified=self.now - timedelta(days=9),
        )
        self.put_snapshot(
            "ACTIVE", [("value-l0-1.log", b"active-data")],
            created_at_utc=new_time.isoformat().replace("+00:00", "Z"),
            last_modified=new_time,
            make_active=True,
        )
        self.put_previous("PREV")
        _wrap_last_modified(self.s3, self.times, self.now)

        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            key_list_path = tmp_path / "keys.json"
            legacy_keys = [
                "snapshots/LEGACY/manifest.json",
                "snapshots/LEGACY/meta.tar.zst",
                *legacy_objs.keys(),
            ]
            key_list_path.write_text(json.dumps(legacy_keys), encoding="utf-8")
            protected_from_list = load_protected_keys(key_list_path)
            plan_list = gc(
                self.s3, PROD_BUCKET, grace_days=7,
                protect_keys=protected_from_list, apply=True, now=self.now,
            )
            self.assertEqual(plan_list["delete_snapshot_keys"], [])
            self.assertEqual(plan_list["delete_object_keys"], [])
            for key in legacy_keys:
                self.assertIn(key, self.list_keys())

            manifest_path = tmp_path / "legacy-manifest.json"
            manifest_path.write_bytes(legacy_manifest)
            protected_from_manifest = load_protected_keys(manifest_path)
            self.assertEqual(protected_from_manifest, set(legacy_keys))
            plan_manifest = gc(
                self.s3, PROD_BUCKET, grace_days=7,
                protect_keys=protected_from_manifest, apply=True, now=self.now,
            )
            self.assertEqual(plan_manifest["delete_snapshot_keys"], [])
            self.assertEqual(plan_manifest["delete_object_keys"], [])

            with self.assertRaises(ValueError):
                load_protected_keys(tmp_path / "missing.json")
            bad_path = tmp_path / "bad.json"
            bad_path.write_text("{not-json", encoding="utf-8")
            with self.assertRaises(ValueError):
                load_protected_keys(bad_path)
            bad_list = tmp_path / "bad-list.json"
            bad_list.write_text(json.dumps([123]), encoding="utf-8")
            with self.assertRaises(ValueError):
                load_protected_keys(bad_list)

    def test_6_site_and_root_manifest_never_deleted(self):
        old_time = self.now - timedelta(days=20)
        self.s3.put_object(Bucket=PROD_BUCKET, Key="_site/index.html", Body=b"<html></html>")
        self.times["_site/index.html"] = old_time
        self.put_snapshot(
            "OLD", [("value-l0-1.log", b"old")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
        )
        self.put_snapshot(
            "ACTIVE", [("value-l0-1.log", b"active")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
            make_active=True,
        )
        self.times[POINTER] = old_time
        _wrap_last_modified(self.s3, self.times, self.now)

        gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        remaining = self.list_keys()
        self.assertIn("_site/index.html", remaining)
        self.assertIn(POINTER, remaining)

    def test_7_missing_or_corrupt_manifests_fail_closed_with_zero_deletions(self):
        old_time = self.now - timedelta(days=20)
        _wrap_last_modified(self.s3, self.times, self.now)
        with self.assertRaises(ValueError):
            gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)

        self.put_snapshot(
            "ACTIVE", [("value-l0-1.log", b"active")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
            make_active=True,
        )
        self.s3.put_object(Bucket=PROD_BUCKET, Key=POINTER, Body=b"{bad")
        with self.assertRaises(ValueError):
            gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)

        # Restore valid root pointer, corrupt a secondary snapshot manifest.
        valid_manifest, _, _ = make_snapshot(
            "ACTIVE", [("value-l0-1.log", b"active")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
        )
        self.s3.put_object(Bucket=PROD_BUCKET, Key=POINTER, Body=valid_manifest)
        self.s3.put_object(
            Bucket=PROD_BUCKET,
            Key="snapshots/BADSNAP/manifest.json",
            Body=json.dumps({"schema_version": 2, "snapshot_id": "BADSNAP"}).encode(),
        )
        before = self.list_keys()
        with self.assertRaises(ValueError):
            gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertEqual(self.list_keys(), before)

    def test_8_max_bytes_deduplicated_and_protects_pinned_and_young_objects(self):
        t_old = self.now - timedelta(days=10)
        t_mid = self.now - timedelta(days=2)
        t_new = self.now - timedelta(days=1)
        shared = b"S" * 100
        old_unique = b"O" * 100
        # Case A: aged third snapshot trimmed by max_bytes -> Phase 1 & Phase 2 reclaim.
        _, _, old_objs = self.put_snapshot(
            "OLD", [("value-l0-1.log", shared), ("value-l0-2.log", old_unique)],
            created_at_utc=t_old.isoformat().replace("+00:00", "Z"),
            last_modified=t_old,
        )
        old_unique_key = [k for k in old_objs if k.endswith("value-l0-2.log")][0]
        self.put_snapshot(
            "PREV", [("value-l0-1.log", shared)],
            created_at_utc=t_mid.isoformat().replace("+00:00", "Z"),
            last_modified=t_mid,
        )
        self.put_snapshot(
            "ACTIVE", [("value-l0-1.log", shared)],
            created_at_utc=t_new.isoformat().replace("+00:00", "Z"),
            last_modified=t_new,
            make_active=True,
        )
        # Keep a young third snapshot within grace_days so max_bytes actually triggers trimming.
        t_young3 = self.now - timedelta(days=3)
        young3_unique = b"Y" * 100
        _, _, young3_objs = self.put_snapshot(
            "YOUNG3", [("value-l0-1.log", shared), ("value-l0-3.log", young3_unique)],
            created_at_utc=t_young3.isoformat().replace("+00:00", "Z"),
            last_modified=t_young3,
        )
        young3_unique_key = [k for k in young3_objs if k.endswith("value-l0-3.log")][0]
        self.put_previous("PREV")
        _wrap_last_modified(self.s3, self.times, self.now)

        # Compute exact deduplicated size of {ACTIVE, PREV}.
        pinned_keys = {
            "snapshots/ACTIVE/manifest.json",
            "snapshots/ACTIVE/meta.tar.zst",
            "snapshots/PREV/manifest.json",
            "snapshots/PREV/meta.tar.zst",
            [k for k in old_objs if k.endswith("value-l0-1.log")][0],
        }
        listing = {
            x["Key"]: x["Size"]
            for x in self.s3.list_objects_v2(Bucket=PROD_BUCKET)["Contents"]
        }
        pinned_bytes = sum(listing[k] for k in pinned_keys)

        # Fail closed if max_bytes is below {ACTIVE, PREV}.
        with self.assertRaisesRegex(ValueError, "WARNING"):
            gc(self.s3, PROD_BUCKET, grace_days=7, max_bytes=pinned_bytes - 1, apply=True, now=self.now)

        # Trim YOUNG3 (young object stays protected while snapshot manifest/meta are removed)
        # and OLD (aged object is reclaimed in Phase 2).
        plan = gc(self.s3, PROD_BUCKET, grace_days=7, max_bytes=pinned_bytes, apply=True, now=self.now)
        self.assertEqual(plan["kept_snapshots"], ["ACTIVE", "PREV"])
        self.assertEqual(plan["dropped_snapshots"], ["YOUNG3", "OLD"])
        self.assertIn(old_unique_key, plan["delete_object_keys"])
        self.assertNotIn(young3_unique_key, plan["delete_object_keys"])
        self.assertGreater(plan["budget_excess_bytes"], 0)
        remaining = self.list_keys()
        self.assertIn(young3_unique_key, remaining)
        self.assertNotIn(old_unique_key, remaining)
        self.assertNotIn("snapshots/YOUNG3/manifest.json", remaining)
        self.assertNotIn("snapshots/OLD/manifest.json", remaining)

    def test_9_last_modified_fallback_when_created_at_utc_omitted(self):
        t_oldest = self.now - timedelta(days=15)
        t_middle = self.now - timedelta(days=12)
        t_newest = self.now - timedelta(days=9)
        # Omit created_at_utc on all snapshots; names intentionally do NOT match chronological order.
        self.put_snapshot("ZZZOLD", [("value-l0-1.log", b"z")], last_modified=t_oldest)
        self.put_snapshot("AAAPREV", [("value-l0-1.log", b"a")], last_modified=t_middle)
        self.put_snapshot("MMMACTIVE", [("value-l0-1.log", b"m")], last_modified=t_newest, make_active=True)
        self.put_previous("AAAPREV")
        _wrap_last_modified(self.s3, self.times, self.now)

        plan = gc(self.s3, PROD_BUCKET, grace_days=7, apply=False, now=self.now)
        self.assertEqual(plan["kept_snapshots"], ["MMMACTIVE", "AAAPREV"])
        self.assertEqual(plan["dropped_snapshots"], ["ZZZOLD"])

    def test_10_incomplete_and_divergent_root_manifest_fail_closed(self):
        old_time = self.now - timedelta(days=20)
        self.put_snapshot(
            "OLD", [("value-l0-1.log", b"old-data")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
        )
        active_manifest, _, _ = self.put_snapshot(
            "ACTIVE", [("value-l0-1.log", b"active-data")],
            created_at_utc=self.now.isoformat().replace("+00:00", "Z"),
            last_modified=self.now,
            make_active=True,
        )
        _wrap_last_modified(self.s3, self.times, self.now)

        # Incomplete root manifest (only schema_version + snapshot_id) fails closed.
        self.s3.put_object(
            Bucket=PROD_BUCKET, Key=POINTER,
            Body=json.dumps({"schema_version": 1, "snapshot_id": "ACTIVE"}).encode(),
        )
        before = self.list_keys()
        with self.assertRaises(ValueError):
            gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertEqual(self.list_keys(), before)

        # Valid-schema root manifest that diverges from snapshots/ACTIVE/manifest.json fails closed.
        divergent = json.loads(active_manifest)
        divergent["created_at_utc"] = (self.now - timedelta(days=1)).isoformat().replace("+00:00", "Z")
        self.s3.put_object(Bucket=PROD_BUCKET, Key=POINTER, Body=json.dumps(divergent).encode())
        with self.assertRaisesRegex(ValueError, "diverges"):
            gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertEqual(self.list_keys(), before)

    def test_11_interrupted_upload_preserves_previous_snapshot_pointer(self):
        with tempfile.TemporaryDirectory() as tmp:
            root_a, root_b = Path(tmp) / "A", Path(tmp) / "B"
            fixture(root_a, "SNAPA")
            fixture(root_b, "SNAPB")
            publish(self.s3, root_a, "empty", 8000, True, bucket=PROD_BUCKET)
            publish(self.s3, root_b, "SNAPA", 8000, True, bucket=PROD_BUCKET)
            prev_doc = json.loads(
                self.s3.get_object(Bucket=PROD_BUCKET, Key=PREVIOUS_POINTER)["Body"].read()
            )
            self.assertEqual(prev_doc, {"snapshot_id": "SNAPA"})

        t_old = self.now - timedelta(days=20)
        t_mid = self.now - timedelta(days=10)
        t_new = self.now - timedelta(days=1)
        self.times["snapshots/SNAPA/manifest.json"] = t_old
        self.times["snapshots/SNAPA/meta.tar.zst"] = t_old
        self.times["snapshots/SNAPB/manifest.json"] = t_mid
        self.times["snapshots/SNAPB/meta.tar.zst"] = t_mid
        # Upload SNAPC without flipping root manifest.json (simulating interrupted publish).
        self.put_snapshot(
            "SNAPC", [("value-l0-2.log", b"interrupted-c")],
            created_at_utc=t_new.isoformat().replace("+00:00", "Z"),
            last_modified=t_new,
            make_active=False,
        )
        _wrap_last_modified(self.s3, self.times, self.now)

        # Even with max_bytes tight enough to force trimming, SNAPA & SNAPB stay pinned.
        plan = gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now, max_bytes=1200)
        self.assertIn("SNAPA", plan["kept_snapshots"])
        self.assertIn("SNAPB", plan["kept_snapshots"])
        self.assertNotIn("snapshots/SNAPA/manifest.json", plan["delete_snapshot_keys"])
        self.assertNotIn("snapshots/SNAPA/meta.tar.zst", plan["delete_snapshot_keys"])
        self.assertIn("snapshots/SNAPA/manifest.json", self.list_keys())
        self.assertIn("snapshots/SNAPB/manifest.json", self.list_keys())
        self.assertIn(PREVIOUS_POINTER, self.list_keys())

    def test_12_concurrent_pointer_flip_aborts_before_deletion(self):
        old_time = self.now - timedelta(days=15)
        mid_time = self.now - timedelta(days=10)
        new_time = self.now - timedelta(days=1)
        old_manifest, _, old_objs = self.put_snapshot(
            "OLD", [("value-l0-1.log", b"old-data")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
        )
        self.put_snapshot(
            "PREV", [("value-l0-1.log", b"prev-data")],
            created_at_utc=mid_time.isoformat().replace("+00:00", "Z"),
            last_modified=mid_time,
        )
        self.put_snapshot(
            "ACTIVE", [("value-l0-1.log", b"active-data")],
            created_at_utc=new_time.isoformat().replace("+00:00", "Z"),
            last_modified=new_time,
            make_active=True,
        )
        self.put_previous("PREV")
        _wrap_last_modified(self.s3, self.times, self.now)

        # Simulate a concurrent publisher flipping root manifest.json to OLD right before Phase 1 deletes.
        real_delete = self.s3.delete_objects
        real_get_object = self.s3.get_object
        flipped = {"done": False}

        def racing_delete(**kwargs):
            raise AssertionError("delete_objects must not run after active pointer changes")

        def intercept_get(**kwargs):
            resp = real_get_object(**kwargs)
            if kwargs["Key"] == "snapshots/OLD/manifest.json" and not flipped["done"]:
                self.s3.put_object(Bucket=PROD_BUCKET, Key=POINTER, Body=old_manifest)
                flipped["done"] = True
            return resp

        self.s3.get_object = intercept_get
        self.s3.delete_objects = racing_delete
        before = self.list_keys()
        with self.assertRaisesRegex(ValueError, "changed during GC"):
            gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.s3.delete_objects = real_delete
        self.assertEqual(self.list_keys(), before)
        for key in old_objs:
            self.assertIn(key, self.list_keys())

    def test_13_incomplete_transition_pending_previous_fails_closed(self):
        with tempfile.TemporaryDirectory() as tmp:
            root_a, root_b, root_c = Path(tmp) / "A", Path(tmp) / "B", Path(tmp) / "C"
            fixture(root_a, "SNAPA")
            fixture(root_b, "SNAPB")
            fixture(root_c, "SNAPC")
            publish(self.s3, root_a, "empty", 8000, True, bucket=PROD_BUCKET)
            publish(self.s3, root_b, "SNAPA", 8000, True, bucket=PROD_BUCKET)

            # Inject failure on the post-flip previous_snapshot.json clear during SNAPC publish.
            real_put = self.s3.put_object
            prev_puts = {"count": 0}

            def fail_clear(**kwargs):
                if kwargs["Key"] == PREVIOUS_POINTER:
                    prev_puts["count"] += 1
                    if prev_puts["count"] == 2:
                        raise RuntimeError("simulated crash before clearing pending_previous")
                return real_put(**kwargs)

            self.s3.put_object = fail_clear
            with self.assertRaisesRegex(RuntimeError, "simulated crash"):
                publish(self.s3, root_c, "SNAPB", 8000, True, bucket=PROD_BUCKET)
            self.s3.put_object = real_put

        pending_doc = json.loads(
            self.s3.get_object(Bucket=PROD_BUCKET, Key=PREVIOUS_POINTER)["Body"].read()
        )
        self.assertEqual(pending_doc, {"snapshot_id": "SNAPA", "pending_previous": "SNAPB"})

        # Age SNAPA past grace_days; GC must fail closed with 0 deletions due to pending_previous.
        old_time = self.now - timedelta(days=20)
        self.times["snapshots/SNAPA/manifest.json"] = old_time
        self.times["snapshots/SNAPA/meta.tar.zst"] = old_time
        _wrap_last_modified(self.s3, self.times, self.now)

        before = self.list_keys()
        with self.assertRaisesRegex(ValueError, "pending_previous"):
            gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertEqual(self.list_keys(), before)
        self.assertIn("snapshots/SNAPB/manifest.json", self.list_keys())

        # Retry publish on the already-active SNAPC to reconcile pending_previous.
        with tempfile.TemporaryDirectory() as tmp:
            root_c = Path(tmp) / "C"
            fixture(root_c, "SNAPC")
            publish(self.s3, root_c, "SNAPC", 8000, True, bucket=PROD_BUCKET)
        reconciled_doc = json.loads(
            self.s3.get_object(Bucket=PROD_BUCKET, Key=PREVIOUS_POINTER)["Body"].read()
        )
        self.assertEqual(reconciled_doc, {"snapshot_id": "SNAPB"})

        # Ordinary GC now succeeds and pins recovered SNAPB (while allowing aged SNAPA to drop).
        plan = gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertIn("SNAPB", plan["kept_snapshots"])
        self.assertIn("SNAPC", plan["kept_snapshots"])
        self.assertIn("snapshots/SNAPB/manifest.json", self.list_keys())

    def test_14_previous_pointer_missing_manifest_fails_closed(self):
        old_time = self.now - timedelta(days=20)
        mid_time = self.now - timedelta(days=10)
        new_time = self.now - timedelta(days=1)
        self.put_snapshot(
            "OLD", [("value-l0-1.log", b"old-data")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
        )
        self.put_snapshot(
            "OTHER", [("value-l0-1.log", b"other-data")],
            created_at_utc=mid_time.isoformat().replace("+00:00", "Z"),
            last_modified=mid_time,
        )
        self.put_snapshot(
            "ACTIVE", [("value-l0-1.log", b"active-data")],
            created_at_utc=new_time.isoformat().replace("+00:00", "Z"),
            last_modified=new_time,
            make_active=True,
        )
        self.s3.put_object(
            Bucket=PROD_BUCKET, Key=PREVIOUS_POINTER,
            Body=json.dumps({"snapshot_id": "MISSING"}).encode(),
        )
        _wrap_last_modified(self.s3, self.times, self.now)

        before = self.list_keys()
        with self.assertRaisesRegex(ValueError, "missing snapshot MISSING"):
            gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertEqual(self.list_keys(), before)

    def test_15_previous_id_override_preserves_persisted_previous_pointer(self):
        old_time = self.now - timedelta(days=20)
        mid_time = self.now - timedelta(days=10)
        new_time = self.now - timedelta(days=1)
        self.put_snapshot(
            "SNAPA", [("value-l0-1.log", b"a-data")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
        )
        self.put_snapshot(
            "SNAPB", [("value-l0-1.log", b"b-data")],
            created_at_utc=mid_time.isoformat().replace("+00:00", "Z"),
            last_modified=mid_time,
        )
        self.put_snapshot(
            "SNAPC", [("value-l0-1.log", b"c-data")],
            created_at_utc=new_time.isoformat().replace("+00:00", "Z"),
            last_modified=new_time,
            make_active=True,
        )
        self.s3.put_object(
            Bucket=PROD_BUCKET, Key=PREVIOUS_POINTER,
            Body=json.dumps({"snapshot_id": "SNAPA"}).encode(),
        )
        _wrap_last_modified(self.s3, self.times, self.now)

        # Explicit --previous-id SNAPB must NOT delete SNAPA named by previous_snapshot.json.
        plan = gc(self.s3, PROD_BUCKET, grace_days=7, previous_id="SNAPB", apply=True, now=self.now)
        self.assertIn("SNAPA", plan["kept_snapshots"])
        self.assertIn("SNAPB", plan["kept_snapshots"])
        self.assertIn("snapshots/SNAPA/manifest.json", self.list_keys())

        # Subsequent normal GC without override must succeed cleanly.
        plan2 = gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertIn("SNAPA", plan2["kept_snapshots"])
        self.assertIn("SNAPC", plan2["kept_snapshots"])

    def test_16_phase1_deletes_non_manifest_before_manifest_on_partial_failure(self):
        old_time = self.now - timedelta(days=20)
        mid_time = self.now - timedelta(days=10)
        new_time = self.now - timedelta(days=1)
        self.put_snapshot(
            "OLD", [("value-l0-1.log", b"old-data")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
        )
        self.put_snapshot(
            "PREV", [("value-l0-1.log", b"prev-data")],
            created_at_utc=mid_time.isoformat().replace("+00:00", "Z"),
            last_modified=mid_time,
        )
        self.put_snapshot(
            "ACTIVE", [("value-l0-1.log", b"active-data")],
            created_at_utc=new_time.isoformat().replace("+00:00", "Z"),
            last_modified=new_time,
            make_active=True,
        )
        self.put_previous("PREV")
        _wrap_last_modified(self.s3, self.times, self.now)

        real_delete = self.s3.delete_objects
        calls = {"count": 0}

        def fail_on_manifest(**kwargs):
            calls["count"] += 1
            keys = [obj["Key"] for obj in kwargs["Delete"]["Objects"]]
            if keys == ["snapshots/OLD/manifest.json"] and calls["count"] == 2:
                return {"Errors": [{"Key": keys[0], "Code": "InternalError", "Message": "transient"}]}
            return real_delete(**kwargs)

        self.s3.delete_objects = fail_on_manifest
        with self.assertRaisesRegex(RuntimeError, "failed to delete"):
            gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.s3.delete_objects = real_delete

        # meta.tar.zst is gone, manifest.json remains so retry cleans it up without stranding metadata.
        remaining = self.list_keys()
        self.assertNotIn("snapshots/OLD/meta.tar.zst", remaining)
        self.assertIn("snapshots/OLD/manifest.json", remaining)

        gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertNotIn("snapshots/OLD/manifest.json", self.list_keys())

    def test_17_retry_after_pre_flip_failure_preserves_prior_or_deletes_pending(self):
        with tempfile.TemporaryDirectory() as tmp:
            root_a, root_b, root_c = Path(tmp) / "A", Path(tmp) / "B", Path(tmp) / "C"
            fixture(root_a, "SNAPA")
            fixture(root_b, "SNAPB")
            fixture(root_c, "SNAPC")
            publish(self.s3, root_a, "empty", 8000, True, bucket=PROD_BUCKET)

            # First transition SNAPA -> SNAPB fails before root manifest.json flip.
            real_put = self.s3.put_object

            def fail_pointer(**kwargs):
                if kwargs["Key"] == POINTER:
                    raise RuntimeError("simulated pre-flip failure")
                return real_put(**kwargs)

            self.s3.put_object = fail_pointer
            with self.assertRaisesRegex(RuntimeError, "pre-flip"):
                publish(self.s3, root_b, "SNAPA", 8000, True, bucket=PROD_BUCKET)
            self.s3.put_object = real_put

            # Retrying active SNAPA must clear pending_previous and record explicit null previous.
            publish(self.s3, root_a, "SNAPA", 8000, True, bucket=PROD_BUCKET)
            null_prev = json.loads(
                self.s3.get_object(Bucket=PROD_BUCKET, Key=PREVIOUS_POINTER)["Body"].read()
            )
            self.assertEqual(null_prev, {"snapshot_id": None})

            # Complete SNAPA -> SNAPB, then fail SNAPB -> SNAPC before root manifest.json flip.
            publish(self.s3, root_b, "SNAPA", 8000, True, bucket=PROD_BUCKET)
            self.s3.put_object = fail_pointer
            with self.assertRaisesRegex(RuntimeError, "pre-flip"):
                publish(self.s3, root_c, "SNAPB", 8000, True, bucket=PROD_BUCKET)
            self.s3.put_object = real_put

            # Retrying active SNAPB must clear pending_previous and preserve SNAPA (NOT SNAPB).
            publish(self.s3, root_b, "SNAPB", 8000, True, bucket=PROD_BUCKET)
            prev_doc = json.loads(
                self.s3.get_object(Bucket=PROD_BUCKET, Key=PREVIOUS_POINTER)["Body"].read()
            )
            self.assertEqual(prev_doc, {"snapshot_id": "SNAPA"})

            # Ordinary GC now succeeds and pins SNAPA & SNAPB.
            _wrap_last_modified(self.s3, self.times, self.now)
            plan = gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
            self.assertIn("SNAPA", plan["kept_snapshots"])
            self.assertIn("SNAPB", plan["kept_snapshots"])

    def test_18_ambiguous_history_without_previous_pointer_fails_closed(self):
        old_time = self.now - timedelta(days=20)
        mid_time = self.now - timedelta(days=10)
        new_time = self.now - timedelta(days=1)
        self.put_snapshot(
            "OLD", [("value-l0-1.log", b"old-data")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
        )
        self.put_snapshot(
            "PREV", [("value-l0-1.log", b"prev-data")],
            created_at_utc=mid_time.isoformat().replace("+00:00", "Z"),
            last_modified=mid_time,
        )
        self.put_snapshot(
            "ACTIVE", [("value-l0-1.log", b"active-data")],
            created_at_utc=new_time.isoformat().replace("+00:00", "Z"),
            last_modified=new_time,
            make_active=True,
        )
        _wrap_last_modified(self.s3, self.times, self.now)

        before = self.list_keys()
        with self.assertRaisesRegex(ValueError, "ambiguous snapshot history"):
            gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertEqual(self.list_keys(), before)

    def test_19_consecutive_post_flip_then_pre_flip_preserves_b(self):
        with tempfile.TemporaryDirectory() as tmp:
            roots = {name: Path(tmp) / name for name in ("A", "B", "C", "D")}
            for name, root in roots.items():
                fixture(root, f"SNAP{name}")
            publish(self.s3, roots["A"], "empty", 8000, True, bucket=PROD_BUCKET)
            publish(self.s3, roots["B"], "SNAPA", 8000, True, bucket=PROD_BUCKET)

            # B -> C flips root manifest.json, then crashes before clearing pending_previous=SNAPB.
            real_put = self.s3.put_object
            prev_puts = {"count": 0}

            def fail_clear(**kwargs):
                if kwargs["Key"] == PREVIOUS_POINTER:
                    prev_puts["count"] += 1
                    if prev_puts["count"] == 2:
                        raise RuntimeError("post-flip crash")
                return real_put(**kwargs)

            self.s3.put_object = fail_clear
            with self.assertRaisesRegex(RuntimeError, "post-flip crash"):
                publish(self.s3, roots["C"], "SNAPB", 8000, True, bucket=PROD_BUCKET)
            self.s3.put_object = real_put

            # C -> D fails before flipping root manifest.json.
            def fail_pointer(**kwargs):
                if kwargs["Key"] == POINTER:
                    raise RuntimeError("pre-flip crash")
                return real_put(**kwargs)

            self.s3.put_object = fail_pointer
            with self.assertRaisesRegex(RuntimeError, "pre-flip crash"):
                publish(self.s3, roots["D"], "SNAPC", 8000, True, bucket=PROD_BUCKET)
            self.s3.put_object = real_put

            # Retry active SNAPC -> previous_snapshot.json must be SNAPB (not stale SNAPA).
            publish(self.s3, roots["C"], "SNAPC", 8000, True, bucket=PROD_BUCKET)
            prev_doc = json.loads(
                self.s3.get_object(Bucket=PROD_BUCKET, Key=PREVIOUS_POINTER)["Body"].read()
            )
            self.assertEqual(prev_doc, {"snapshot_id": "SNAPB"})

            # Ordinary GC pins SNAPB and SNAPC cleanly.
            _wrap_last_modified(self.s3, self.times, self.now)
            plan = gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
            self.assertIn("SNAPB", plan["kept_snapshots"])
            self.assertIn("SNAPC", plan["kept_snapshots"])

    def test_20_max_bytes_accounts_for_site_overhead(self):
        t_old = self.now - timedelta(days=10)
        t_aged_obj = self.now - timedelta(days=35)
        t_mid = self.now - timedelta(days=2)
        t_new = self.now - timedelta(days=1)
        shared = b"S" * 100
        # Add fixed _site/ overhead that pushes snapshots + _site/ over max_bytes,
        # forcing the droppable third snapshot EXTRA to be evicted so retained_bytes <= max_bytes.
        self.s3.put_object(Bucket=PROD_BUCKET, Key="_site/app.js", Body=b"X" * 300)
        self.times["_site/app.js"] = t_old
        _, _, extra_objs = self.put_snapshot(
            "EXTRA", [("value-l0-1.log", shared), ("value-l0-2.log", b"E" * 100)],
            created_at_utc=t_old.isoformat().replace("+00:00", "Z"),
            last_modified=t_old,
        )
        for key in extra_objs:
            if key.endswith("value-l0-2.log"):
                self.times[key] = t_aged_obj
        self.put_snapshot(
            "PREV", [("value-l0-1.log", shared)],
            created_at_utc=t_mid.isoformat().replace("+00:00", "Z"),
            last_modified=t_mid,
        )
        self.put_snapshot(
            "ACTIVE", [("value-l0-1.log", shared)],
            created_at_utc=t_new.isoformat().replace("+00:00", "Z"),
            last_modified=t_new,
            make_active=True,
        )
        self.put_previous("PREV")
        _wrap_last_modified(self.s3, self.times, self.now)

        listing = {
            x["Key"]: x["Size"]
            for x in self.s3.list_objects_v2(Bucket=PROD_BUCKET)["Contents"]
        }
        # Set max_bytes to fit {ACTIVE, PREV} + root manifest + previous pointer + _site/,
        # but NOT EXTRA. Without _site/ overhead in _projected_size, EXTRA would be kept.
        extra_keys = {
            "snapshots/EXTRA/manifest.json",
            "snapshots/EXTRA/meta.tar.zst",
            *[k for k in listing if k.startswith("objects/") and k.endswith("value-l0-2.log")],
        }
        target_retained = sum(size for key, size in listing.items() if key not in extra_keys)
        plan = gc(self.s3, PROD_BUCKET, grace_days=30, max_bytes=target_retained, apply=True, now=self.now)
        self.assertEqual(plan["kept_snapshots"], ["ACTIVE", "PREV"])
        self.assertEqual(plan["dropped_snapshots"], ["EXTRA"])
        self.assertLessEqual(plan["retained_bytes"], target_retained)

    def test_21_first_publish_null_previous_allows_reclaiming_interrupted_b(self):
        with tempfile.TemporaryDirectory() as tmp:
            root_a = Path(tmp) / "A"
            fixture(root_a, "SNAPA")
            publish(self.s3, root_a, "empty", 8000, True, bucket=PROD_BUCKET)
            prev_doc = json.loads(
                self.s3.get_object(Bucket=PROD_BUCKET, Key=PREVIOUS_POINTER)["Body"].read()
            )
            self.assertEqual(prev_doc, {"snapshot_id": None})

        old_time = self.now - timedelta(days=20)
        # Simulate an interrupted replacement upload SNAPB aged past grace_days.
        _, _, b_objs = self.put_snapshot(
            "SNAPB", [("value-l0-2.log", b"interrupted-b")],
            created_at_utc=old_time.isoformat().replace("+00:00", "Z"),
            last_modified=old_time,
            make_active=False,
        )
        _wrap_last_modified(self.s3, self.times, self.now)

        plan = gc(self.s3, PROD_BUCKET, grace_days=7, apply=True, now=self.now)
        self.assertEqual(plan["kept_snapshots"], ["SNAPA"])
        self.assertEqual(plan["dropped_snapshots"], ["SNAPB"])
        remaining = self.list_keys()
        self.assertIn("snapshots/SNAPA/manifest.json", remaining)
        self.assertNotIn("snapshots/SNAPB/manifest.json", remaining)
        for key in b_objs:
            self.assertNotIn(key, remaining)

    def test_22_pre_pr_bucket_pre_flip_failure_deletes_previous_pointer(self):
        # Pre-PR bucket: SNAPA and SNAPB exist, SNAPB is active, previous_snapshot.json is absent.
        with tempfile.TemporaryDirectory() as tmp:
            root_a, root_b, root_c = Path(tmp) / "A", Path(tmp) / "B", Path(tmp) / "C"
            fixture(root_a, "SNAPA")
            fixture(root_b, "SNAPB")
            fixture(root_c, "SNAPC")
            publish(self.s3, root_a, "empty", 8000, True, bucket=PROD_BUCKET)
            publish(self.s3, root_b, "SNAPA", 8000, True, bucket=PROD_BUCKET)
            self.s3.delete_object(Bucket=PROD_BUCKET, Key=PREVIOUS_POINTER)
            self.assertNotIn(PREVIOUS_POINTER, self.list_keys())

            real_put = self.s3.put_object

            def fail_pointer(**kwargs):
                if kwargs["Key"] == POINTER:
                    raise RuntimeError("pre-flip failure")
                return real_put(**kwargs)

            self.s3.put_object = fail_pointer
            with self.assertRaisesRegex(RuntimeError, "pre-flip"):
                publish(self.s3, root_c, "SNAPB", 8000, True, bucket=PROD_BUCKET)
            self.s3.put_object = real_put

            # Pending doc must omit snapshot_id (unknown prior history, NOT explicit null).
            pending_doc = json.loads(
                self.s3.get_object(Bucket=PROD_BUCKET, Key=PREVIOUS_POINTER)["Body"].read()
            )
            self.assertEqual(pending_doc, {"pending_previous": "SNAPB"})

            # Retrying active SNAPB must delete previous_snapshot.json (returning to unknown state).
            publish(self.s3, root_b, "SNAPB", 8000, True, bucket=PROD_BUCKET)
            self.assertNotIn(PREVIOUS_POINTER, self.list_keys())


if __name__ == "__main__":
    unittest.main()
