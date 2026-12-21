# Atlas snapshot staging

Staging uses `treedb.dev v0.1.24` as pinned in `tools/go.mod`. No local
checkout is required. Run these checks from the repository root.

Production (`math.treedb.dev`) serves the browser app and WASM bundle from
Cloudflare Workers Static Assets (`cloudflare/site`, staged without `release/`,
`test/`, or `CNAME`) and serves canonical snapshot data from R2
(`frontier-math-snapshots-prod`) under `/release/v1/*`. Automated `main`
publishes run `scripts/stage_r2.py` followed by grace-window cleanup via
`scripts/gc_r2.py` (protecting `cloudflare/legacy-protect-keys.json`).

```sh
export GOWORK=off
(cd tools && go mod download treedb.dev && go mod verify && go mod tidy -diff)
sh cloudflare/stage.sh
```

Build the CLI, WASM worker and edge adapter from the same module.
Do not hand-edit the generated remote_http.mjs.

Build-index stages the site and an offline CLI pack. Its release/v1 directory
contains a canonical TreeDB export. frontier.json carries domain statistics
for scripts/render_skill_md.py. Deploy-web builds only app assets unless
given a specific trusted index workflow run ID. It then checks the archived
export and renders the skill using the accompanying domain manifest.
Neither workflow writes a rolling release or changes Pages. The staged browser uses
/release/v1/manifest.json. Pass that URL explicitly with --remote for
native staging checks. The native default and public CLI examples stay on
/release/manifest.json until the new endpoint is live. The previous experimental ?pack= URL override is
retired. Use the CLI --pack option for an offline archive.

## Rehearsal

Use Python 3.11 or later. A and B are unpacked canonical release directories
from two independently checked artifacts. Budget only the bytes left after
app assets, old URLs and operational headroom. Use new output paths.

```sh
python3 scripts/stage_retained.py B A forward/release --budget "$REMAINING"
python3 scripts/stage_retained.py A B rollback/release --budget "$REMAINING"
```

Both artifacts keep both generations. Include any other retained snapshots
as additional arguments before the output directory. Preserve each matching
app, domain manifest and rendered skill. Verify total site sizes separately.
Use the staged site as DIST for the browser test and check native CLI and MCP
algebra results against the same data. To replay the interrupted-read test,
install Playwright, build the TreeDB remote_snapshot example as SITE and
export a second fixture with the same 4096-byte key value and a second key
before closing the writer. Run `node scripts/test_retained.mjs "$SITE" "$B"`.

## R2 staging

The dedicated bucket is private at Cloudflare. Treat every stored key as
public data because the Worker serves the entire mount. The staging config
has no public routes, workers.dev address or preview URLs. Production
wrangler.jsonc remains unchanged. Use the qualified SDK containing TreeDB
PR #548. Never deploy a Worker built against a synthetic module.

Keep the previous Pages release directory intact, including its manifest,
metadata, checksums and segments, for direct URLs and old clients. Only
the new /release/v1/ mount maps to the R2 root. For the verified legacy
revision, requests with matching v parameters use the same content-addressed
objects. Other revisions and unversioned legacy requests still use Pages.
Seed the original export before switching to an updated one. Check aliases
against a retained copy of the original export, never a new active build.

Install test dependencies in an isolated checkout. A must contain the
original 29 verified segments. B must have a different snapshot ID. DIST
contains the staged browser app with the same SDK version. The browser
test proxies release requests through the local Worker. Omit DIST for
just the binding and rollback tests.

```sh
python3 -m venv .venv
. .venv/bin/activate
pip install boto3==1.45.5 'moto[s3]==5.2.7'
python3 -B scripts/test_stage_r2.py
python3 -B scripts/legacy_routes.py LEGACY A > expected.mjs
cmp expected.mjs cloudflare/legacy.mjs
npm install --no-save --no-package-lock miniflare@4.20260730.0 esbuild@0.28.2 playwright@1.66.1
npx playwright install chromium
cloudflare/stage.sh
node cloudflare/r2.test.mjs A B "$DIST"
npx wrangler@4.176.0 deploy --dry-run --config cloudflare/wrangler.staging.jsonc
```

### Hosted rehearsal

Requires R2 enabled and a dedicated Standard bucket named
frontier-math-snapshots-staging. Leave public access disabled. Use a
bucket-scoped object read/write credential in R2_ACCESS_KEY_ID and
R2_SECRET_ACCESS_KEY, with R2_ACCOUNT_ID. Keep credentials outside the repo.
Use a single publisher. Reserve space for other account usage before
setting BUDGET in bytes. The script counts existing bucket objects and
caps this staging bucket plan at 8 GB. This cannot enforce a billing cap
on account-wide storage, operations or concurrent writes.

```sh
python3 -B scripts/stage_r2.py A --expected empty --budget "$BUDGET"
python3 -B scripts/stage_r2.py A --expected empty --budget "$BUDGET" --apply
python3 -B scripts/stage_r2.py B --expected "$ID_A" --budget "$BUDGET" --apply
python3 -B scripts/stage_r2.py A --expected "$ID_B" --budget "$BUDGET" --apply
```

The default is a read-only plan. Apply verifies local files, creates
missing objects conditionally, streams them back for SHA-256 checks, then
uses the prior ETag to replace the pointer. No object is deleted. After
an interruption inspect the current pointer before retrying. Unreferenced
uploads count toward the next budget.

Keep live publication disabled until the qualified release, two distinct
index builds, a hosted mid-read switch, rollback and legacy URL checks
pass. Verify the app, CLI and MCP against the same generation. Preserve
the previous app and deployment ID. A future serialized promotion must
verify the selected artifact and old paths before moving the live pointer.
