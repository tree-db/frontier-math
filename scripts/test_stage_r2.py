import hashlib
import json
from pathlib import Path
import tempfile
import unittest

import boto3
from botocore.exceptions import ClientError
from moto import mock_aws

from stage_retained import stage
from stage_r2 import BUCKET, POINTER, PREVIOUS_POINTER, PROD_BUCKET, publish


def fixture(root, sid):
    meta = b"metadata" + sid.encode()
    data = b"common-segment"
    sha = hashlib.sha256(data).hexdigest()
    key = f"objects/{sha[:2]}/{sha}/value-l0-1.log"
    meta_key = f"snapshots/{sid}/meta.tar.zst"
    manifest = json.dumps({
        "schema_version": 1, "snapshot_id": sid, "meta_file": meta_key,
        "meta_bytes": len(meta), "meta_sha256": hashlib.sha256(meta).hexdigest(),
        "remote_segments": [{"sha256": sha, "bytes": len(data), "path": "value-l0-1.log",
                             "object_key": key}],
    }).encode()
    for path, body in [(key, data), (meta_key, meta), (POINTER, manifest),
                       (f"snapshots/{sid}/manifest.json", manifest)]:
        (root / path).parent.mkdir(exist_ok=True, parents=True)
        (root / path).write_bytes(body)


class Retained(unittest.TestCase):
    def test_fresh_rehearsal(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            a, b = root / "A", root / "B"
            fixture(a, "A")
            fixture(b, "B")
            for name, active, old in [("forward", b, a), ("rollback", a, b)]:
                out = root / name / "release"
                stage(active, [old], out, 8000)
                self.assertEqual((out / POINTER).read_bytes(), (active / POINTER).read_bytes())
                for source in (a, b):
                    path = Path("snapshots") / source.name / POINTER
                    self.assertEqual((out / path).read_bytes(), (source / POINTER).read_bytes())
                with self.assertRaisesRegex(ValueError, "destination must be new"):
                    stage(old, [active], out, 8000)


@mock_aws
class Staging(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.a, self.b = Path(tmp.name) / "A", Path(tmp.name) / "B"
        fixture(self.a, "A")
        fixture(self.b, "B")
        self.s3 = boto3.client("s3", region_name="us-east-1")
        self.s3.create_bucket(Bucket=BUCKET)

    def active(self):
        return self.s3.get_object(Bucket=BUCKET, Key=POINTER)["Body"].read()

    def test_rollback(self):
        publish(self.s3, self.a, "empty", 8000)
        self.assertEqual(self.s3.list_objects_v2(Bucket=BUCKET)["KeyCount"], 0)
        for root, expected in [(self.a, "empty"), (self.b, "A"), (self.a, "B")]:
            publish(self.s3, root, expected, 8000, True)
            self.assertEqual(self.active(), (root / POINTER).read_bytes())
        self.assertEqual(self.s3.list_objects_v2(Bucket=BUCKET)["KeyCount"], 7)
        prev = json.loads(self.s3.get_object(Bucket=BUCKET, Key=PREVIOUS_POINTER)["Body"].read())
        self.assertEqual(prev, {"snapshot_id": "B"})

    def test_failure_preserves_active(self):
        publish(self.s3, self.a, "empty", 8000, True)
        for expected, budget in [("empty", 8000), ("A", 8)]:
            with self.assertRaises(ValueError):
                publish(self.s3, self.b, expected, budget, True)
        self.s3.put_object(Bucket=BUCKET, Key="snapshots/B/meta.tar.zst", Body=b"broken")
        with self.assertRaisesRegex(ValueError, "remote mismatch"):
            publish(self.s3, self.b, "A", 8000, True)
        self.assertEqual(self.active(), (self.a / POINTER).read_bytes())

    def test_concurrent_pointer_change(self):
        publish(self.s3, self.a, "empty", 8000, True)
        put = self.s3.put_object

        def conflict(**kwargs):
            if kwargs["Key"] == POINTER:
                put(Bucket=BUCKET, Key=POINTER, Body=b"newer")
            return put(**kwargs)

        self.s3.put_object = conflict
        with self.assertRaises(ClientError) as caught:
            publish(self.s3, self.b, "A", 8000, True)
        self.assertEqual(caught.exception.response["ResponseMetadata"]["HTTPStatusCode"], 412)
        self.assertEqual(self.active(), b"newer")

    def test_custom_bucket_and_limit(self):
        self.s3.create_bucket(Bucket=PROD_BUCKET)
        publish(self.s3, self.a, "empty", 8000, True, bucket=PROD_BUCKET, limit=9000)
        self.assertEqual(
            self.s3.get_object(Bucket=PROD_BUCKET, Key=POINTER)["Body"].read(),
            (self.a / POINTER).read_bytes(),
        )
        self.assertEqual(self.s3.list_objects_v2(Bucket=BUCKET)["KeyCount"], 0)
        with self.assertRaisesRegex(ValueError, "bucket limit"):
            publish(self.s3, self.b, "A", 8000, True, bucket=PROD_BUCKET, limit=7000)
        with self.assertRaisesRegex(ValueError, "unsupported bucket"):
            publish(self.s3, self.b, "A", 8000, True, bucket="frontier-math-snapshots-other")


if __name__ == "__main__":
    unittest.main()
