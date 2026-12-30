#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
# Do not run on a workstation. This job uses a disposable GitHub-hosted runner.
[[ "${GITHUB_ACTIONS:-}" == true && "${RUNNER_OS:-}" == Linux && "${RUNNER_ARCH:-}" == X64 ]]
[[ "$(id -u)" == 0 ]]
[[ "$TP819_PROJECT" =~ ^tp819-ci-[0-9]+-[0-9]+$ ]]
[[ "$TP819_LAB_DIR" == "$RUNNER_TEMP/$TP819_PROJECT/stack" && "$TP819_EVIDENCE" == "$RUNNER_TEMP/$TP819_PROJECT/evidence" ]]
REPO=$(pwd -P)
CI="$REPO/ci/v1410"
BASE=$(dirname "$TP819_LAB_DIR")
mkdir -m 700 -p "$TP819_LAB_DIR" "$TP819_EVIDENCE" "$BASE/private"
# Only fixed stage statements and validated identifiers reach the uploaded artifact.
E="$TP819_EVIDENCE/acceptance.txt"
: > "$E"
STAGE=initialization
note(){ printf '%s\n' "$*" | tee -a "$E"; }
step(){ STAGE="$1"; shift; note "START $STAGE"; "$@" > "$BASE/private/$STAGE.log" 2>&1; note "PASS $STAGE"; }
finish(){
  rc=$?; set +e
  if ((rc)); then note "FAIL $STAGE exit=$rc (private logs withheld; no later acceptance gates claimed)"; fi
  if [[ -f "$TP819_LAB_DIR/docker-compose.yml" && -f "$TP819_LAB_DIR/.env" ]]; then
    if [[ "$STAGE" == start-official-stack ]]; then
      (cd "$TP819_LAB_DIR" && python3 - <<'PYDIAG'
import subprocess,re
# Classify only fixed error categories. Do not echo log lines or payloads.
for service in ('broker-owner','notification-core','notification-smtp','notification-gateway','encore-api','backend','mosquitto','thingsvis-studio'):
 p=subprocess.run(['docker','compose','logs','--no-color','--tail','100',service],stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,text=True,timeout=12)
 for category,pattern in [('file-permission-denied',r'permission denied|operation not permitted'),('file-missing',r'no such file or directory'),('db-auth-failure',r'password authentication failed'),('connection-refused',r'connection refused'),('tls-error',r'x509:|tls:')]:
  if re.search(pattern,p.stdout,re.I): print(f'DIAG {service} {category}')
PYDIAG
      ) 2>/dev/null >> "$E" || true
    fi
    (cd "$TP819_LAB_DIR" && docker compose ps --format '{{.Service}} {{.State}} {{.Health}}') 2>/dev/null >> "$E"
  fi
  # Runner is ephemeral; stopping only this uniquely named disposable stack.
  docker rm -f "$TP819_PROJECT-simulator" > /dev/null 2>&1 || true
  docker rm -f "tp-agent-$TP819_PROJECT" > /dev/null 2>&1 || true
  if [[ -f "$TP819_LAB_DIR/docker-compose.yml" && -f "$TP819_LAB_DIR/.env" ]]; then
    (cd "$TP819_LAB_DIR" && docker compose down --volumes --remove-orphans) > /dev/null 2>&1 || true
  fi
  rm -rf -- "$BASE/private" "$TP819_LAB_DIR"
  exit "$rc"
}
trap finish EXIT
note "P045/T030 candidate real platform acceptance: Linux x86_64 GitHub-hosted Docker Engine, no registry/market publication, synthetic fixtures only"
note "source $(git rev-parse HEAD)"
note "installer v1.4.10 commit a2c8b50b8caea78b704056494ee2a0445151c03b (frontend 1.4.10; backend/encore/broker 1.4.9)"
# codeload gzip bytes can differ across regions; verify the actual immutable Git
# object and release tag, then archive just the verified tree.
STAGE=release-source
git init -q "$BASE/private/installer-source"
git -C "$BASE/private/installer-source" remote add origin https://github.com/ThingsPanel/thingspanel-installer.git
step fetch-official-release git -C "$BASE/private/installer-source" fetch --depth=1 origin refs/tags/v1.4.10
STAGE=release-commit
actual=$(git -C "$BASE/private/installer-source" rev-parse 'FETCH_HEAD^{commit}')
[[ "$actual" == 'a2c8b50b8caea78b704056494ee2a0445151c03b' ]]
git -C "$BASE/private/installer-source" archive --format=tar "$actual" | tar -xf - -C "$TP819_LAB_DIR"
note "PASS pinned release tag/commit $actual"
cd "$TP819_LAB_DIR"
step prepare-isolated-stack python3 "$CI/prepare_stack.py" "$PWD"
step native-prepare python3 config/native/prepare.py
# Rendered Compose includes credentials, never write it into evidence.
STAGE=compose-isolation
python3 - <<'PY' > "$BASE/private/compose-isolation.log" 2>&1
import json,subprocess
x=json.loads(subprocess.check_output(['docker','compose','config','--format','json']))
assert not x['services']['postgres'].get('ports') and not x['services']['redis'].get('ports')
for service in x['services'].values():
 for p in service.get('ports',[]): assert p.get('host_ip')=='127.0.0.1'
assert x['networks']['thingspanel_network']['ipam']['config'][0]['subnet']=='172.31.219.0/24'
PY
note 'PASS Compose isolation (loopback only; private DB/Redis/network)'
STAGE=native-private-file-ownership
python3 - <<'PYOWN' > "$BASE/private/native-private-file-ownership.log" 2>&1
import pathlib, stat
root=pathlib.Path('config/native')
b=root/'broker'
s=b.stat()
assert s.st_uid==0 and s.st_gid==1883 and stat.S_IMODE(s.st_mode)==0o750
for name in ('owner.pem','plugin-token','services.json','owner-tokens.json'):
 s=(b/name).stat()
 assert (s.st_uid,s.st_gid,stat.S_IMODE(s.st_mode))==(1883,1883,0o440), name
for p in [*root.glob('notification-*.pem'),root/'internal.key']:
 s=p.stat()
 assert s.st_uid==0 and stat.S_IMODE(s.st_mode)==0o600,p.name
PYOWN
note 'PASS native Linux private file ownership (broker 1883:1883; root-only notification identities)'
step pull-official-images docker compose pull
step native-bootstrap python3 config/native/prepare.py --bootstrap
step start-official-stack docker compose up -d --pull never --wait --wait-timeout 360
step verify-official-platform python3 config/native/prepare.py --verify
STAGE=platform-version
python3 - <<'PY' > "$BASE/private/platform-version.log" 2>&1
import json,urllib.request
p='http://127.0.0.1:58140'
op=urllib.request.build_opener(urllib.request.ProxyHandler({}))
with op.open(p+'/api/v1/sys_version',timeout=15) as r: v=json.load(r)
assert v.get('data',v).get('version')=='v1.4.9'
with op.open(p+'/automation-core/v1/health',timeout=15) as r: h=json.load(r)
assert h['status']=='ok' and h['database']=='ok'
PY
note 'PASS actual platform Web/native APIs, scheduler, notification authentication, backend API v1.4.9'
# Validate the exact official AMD64 Agent binary against the signed release catalog, not a patched candidate.
mkdir -m 700 "$BASE/private/trust" "$BASE/private/catalog"
STAGE=official-agent-verification
python3 - <<'PY' > "$BASE/private/trust-material.log" 2>&1
import pathlib,sys
sys.path.insert(0,str(pathlib.Path('config/native').resolve()))
import update
p=pathlib.Path('../private/trust/official.pem').resolve(); p.write_bytes(update.PLUGIN_TRUST_PEM)
PY
OFFICIAL_CATALOG="$PWD/plugins/connectors/catalog-linux-amd64.json"
step official-signed-catalog python3 tools/plugin_catalog.py verify --trust-root "$BASE/private/trust/official.pem" --catalog "$OFFICIAL_CATALOG"
STAGE=official-catalog-pin
python3 - "$OFFICIAL_CATALOG" <<'PY' > "$BASE/private/catalog-pin.log" 2>&1
import json,sys
c=json.load(open(sys.argv[1])); assert c['release_tag']=='plugin-connectors-v1.0.2' and c['target_platform']=='linux/amd64'
assert c['agent_sha256']=='baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656'
PY
step official-agent-download curl --proto '=https' --tlsv1.2 -fLsS --retry 3 --max-time 180 'https://github.com/ThingsPanel/thingspanel-installer/releases/download/plugin-connectors-v1.0.2/tp-agent-linux-amd64' -o "$BASE/private/tp-agent-linux-amd64"
STAGE=official-agent-checksum
printf '%s  %s\n' 'baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656' "$BASE/private/tp-agent-linux-amd64" | sha256sum -c --status
chmod 700 "$BASE/private/tp-agent-linux-amd64"
note 'PASS official unmodified linux/amd64 Agent SHA256 baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656 (release plugin-connectors-v1.0.2; architecture-specific binary, no embedded VCS revision)'
# Test either locally built exact checked-out candidate or an already pushed immutable
# AMD64 candidate ref verified by the separate packaging run. No image/market publication.
if [[ -n "${TP819_CANDIDATE_REF:-}" || -n "${TP819_CANDIDATE_CONFIG:-}" ]]; then
  [[ "$TP819_CANDIDATE_REF" =~ ^ghcr\.io/thingspanel/thingspanel-connector-shelly-local@sha256:[0-9a-f]{64}$ && "$TP819_CANDIDATE_CONFIG" =~ ^sha256:[0-9a-f]{64}$ ]]
  step pull-exact-control-candidate docker pull --platform linux/amd64 "$TP819_CANDIDATE_REF"
  STAGE=image-policy
  IMAGE=$(docker image inspect "$TP819_CANDIDATE_REF" --format '{{.Id}}')
  [[ "$IMAGE" == "$TP819_CANDIDATE_CONFIG" ]]
  note "PASS immutable published control candidate $TP819_CANDIDATE_REF exact config $IMAGE (test-only)"
else
  step build-local-image docker build --platform linux/amd64 -t "$TP819_PROJECT-p045:local" "$REPO"
  STAGE=image-policy
  IMAGE=$(docker image inspect "$TP819_PROJECT-p045:local" --format '{{.Id}}')
fi
[[ "$IMAGE" =~ ^sha256:[0-9a-f]{64}$ ]]
python3 - "$IMAGE" <<'PY' > "$BASE/private/image-policy.log" 2>&1
import json,subprocess,sys
x=json.loads(subprocess.check_output(['docker','image','inspect',sys.argv[1]]))[0]; assert x['Os']=='linux' and x['Architecture']=='amd64'
c=x['Config']; assert c['User']=='65534:65534' and not c.get('Labels') and not c.get('Volumes') and not c.get('OnBuild')
PY
note "PASS tested image $IMAGE linux/amd64 UID:GID 65534:65534; no labels/volumes/onbuild"
# Signed operator catalog with a unique key for this disposable runner only.
step lab-signing-key openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$BASE/private/trust/lab-only-key.pem"
step lab-public-root openssl pkey -in "$BASE/private/trust/lab-only-key.pem" -pubout -out "$BASE/private/trust/lab-only-root.pem"
python3 - "$CI/catalog-entry.json" "$BASE/private/catalog-entry.json" "$IMAGE" <<'PY'
import json,sys
p=json.load(open(sys.argv[1])); p['image_id']=sys.argv[3]; json.dump(p,open(sys.argv[2],'w'))
PY
step lab-sign-catalog python3 tools/plugin_catalog.py publish --key "$BASE/private/trust/lab-only-key.pem" --out "$BASE/private/catalog" --version "$TP819_PROJECT" --plugin-file "$BASE/private/catalog-entry.json"
step lab-verify-catalog python3 tools/plugin_catalog.py verify --trust-root "$BASE/private/trust/lab-only-root.pem" --catalog "$BASE/private/catalog/plugin-catalog.json"
# Simulator has no exposed port; P045 egress allowlist is this one /32 fixture.
step build-simulator bash -c 'cd "$1" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$2" ./cmd/mock-service' _ "$REPO" "$BASE/private/simulator"
# Container runs nonroot, so make only binary readable. Mount the binary itself, not private root.
chmod 755 "$BASE/private/simulator"
step start-simulator docker run -d --name "$TP819_PROJECT-simulator" --network "${TP819_PROJECT}_thingspanel_network" --ip 172.31.219.240 --user 65534:65534 --read-only --cap-drop ALL --security-opt no-new-privileges --mount "type=bind,source=$BASE/private/simulator,target=/app,readonly" -e MOCK_HOST=0.0.0.0 -e MOCK_CONTROL_LAB=1 -e MOCK_INPUT_LAB=1 -e MOCK_TEMPERATURE_LAB=1 --entrypoint /app alpine@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab
step start-official-agent python3 tools/agent_host.py up --stack-dir "$PWD" --agent-dir "$PWD/.tp-agent" --agent-bin "$BASE/private/tp-agent-linux-amd64" --catalog "$BASE/private/catalog/plugin-catalog.json" --trust-root "$BASE/private/trust/lab-only-root.pem" --agent-image 'registry.cn-hangzhou.aliyuncs.com/thingspanel/thingspanel-go@sha256:eb1409e8804845420f634a74c314ffc6debd580e52c19d4e6ce8cb8d8e7b0281' --network "${TP819_PROJECT}_thingspanel_network" --defer-scope-watcher
STAGE=actual-install
# Capture only fixed, non-secret install fields even on a failing activation.
set +e
python3 "$CI/lab_install_p045.py" > "$BASE/private/install.log" 2>&1
install_rc=$?
set -e
python3 "$CI/install_evidence.py" "$BASE/private/install.log" >> "$E"
python3 "$CI/activation_evidence.py" >> "$E"
if ((install_rc)); then exit "$install_rc"; fi
note 'PASS official API install state enabled; not merely a health probe'
step running-stock-image-policy python3 "$CI/verify_running_policy.py" "$IMAGE"
note 'PASS actual Agent activated exact tested candidate image, UID/GID, read-only rootfs, caps, explicit CIDR, official 10s binding reconciliation environment'
step actual-tenant-discovery-bind python3 "$CI/p045_bind.py"
step refresh-broker-scope python3 tools/scope_sync.py once --stack-dir "$PWD"
STAGE=actual-readback-baseline
set +e
python3 "$CI/readback.py" --baseline-only > "$BASE/private/readback.log" 2>&1
readback_rc=$?
set -e
# Accept only the exact, fixed test-gate lines; no raw API payloads or tracebacks.
grep -E '^(PASS|FAIL_GATE) (gen1pm|gen1em|switch|pm1|em1|em|multi|multi0|gen1i3|plusi4|plusi4dc|i4g3) (bound device discovery|exact current values through tenant API|exact history data through tenant API|online through tenant API|unbound device discovery)$' "$BASE/private/readback.log" >> "$E" || true
if ((readback_rc)); then exit "$readback_rc"; fi
note 'PASS actual-readback-baseline'
STAGE=actual-native-command-control
set +e
python3 "$CI/control_readback.py" > "$BASE/private/control.log" 2>&1
control_rc=$?
set -e
# Exact fixed evidence lines only, not command payloads, tokens, or private API logs.
grep -E '^PASS (gen1pm|switch|multi) (off|on) native command receipt independent synthetic status and fresh platform current/history$|^PASS (wrong opted-out binding|cross-tenant native API denies foreign binding|revoked per-device authorization) denied without any synthetic mutation$|^PASS cross-tenant native API denies foreign binding without any synthetic mutation$|^PASS Pro4PM same-device channel0 denied and channels0-2 unchanged$|^PASS actual native synthetic command-control acceptance gates$|^FAIL_GATE (gen1pm|switch|multi|multi0) (initial current|terminal command result( (device_reported_success|device_reported_failure|expired|failed|fenced|unknown)( reason=(device_ack_timeout|dispatch_authorization_rejected|expired_before_dispatch|route_changed|config_changed|ancestry_changed|broker_publication_unknown|other))?)?|fresh current (on|off)|fresh history (on|off))$' "$BASE/private/control.log" >> "$E" || true
if ((control_rc)); then
  grep -E '^DIAG (gen1pm|switch|multi|multi0) synthetic writes=[0-9]{1,5} output=(on|off)$' "$BASE/private/control.log" >> "$E" || true
  # Only predefined fixed markers and counts, never raw container logs or identifying fields.
  python3 "$CI/control_evidence.py" >> "$E" 2>/dev/null || true
  exit "$control_rc"
fi
note 'PASS actual-native-command-control'
STAGE=actual-native-input-events
set +e
python3 "$CI/input_event_readback.py" > "$BASE/private/input-events.log" 2>&1
event_rc=$?
set -e
grep -E '^PASS (actual tenant event model definitions|button null disabled input and online without false state|default opt-out no event persistence|Gen1 distinct observed repeat events and stored durable receipt|Gen2 distinct device events and duplicate exact tuple suppressed in storage|wrong channel disabled physical input and default opt-out denied|foreign tenant device/model access denied|revoked input authorization no further persisted event|input fixtures zero vendor writes|tenant event history API unavailable source verified read-only persistence only)$' "$BASE/private/input-events.log" >> "$E" || true
# Fixed allowlisted booleans and bounded counter values only; no raw access list, credentials or DB rows.
grep -E '^DIAG input-sdk-read (gen1i3|plusi4)-(optin|optout) (parsed|container-unavailable|runtime-env-unavailable|runtime-identity-unavailable|http-read-unavailable|response-size-invalid|parser-rejected|exec-timeout|exec-unavailable|malformed-filter-output)$|^DIAG input-sdk (gen1i3|plusi4)-(optin|optout) sdk_list=(true|false) one_binding=(true|false) device_identity=(true|false) active=(true|false) credential_present=(true|false) origin_match=(true|false) protocol_identity=(true|false) optin_expected=(true|false)$|^DIAG input-post-optin (gen1i3|plusi4) waited-two-reconcile-intervals-two-polls$|^DIAG input-live-code verified$|^DIAG input-counts (gen1i3|plusi4) (unavailable|business=[0-9]{1,4} receipts=[0-9]{1,4} processed=[0-9]{1,4} pending=[0-9]{1,4} dead=[0-9]{1,4} fenced=[0-9]{1,4} quarantine=[0-9]{1,4})$' "$BASE/private/input-events.log" >> "$E" || true
if ((event_rc)); then
  grep -E '^FAIL_STAGE (setup|tenant-login|binding-scope|event-model-readback|initial-persistence-readonly|button-null-readback|default-opt-out|gen1-observation|gen2-observation|wrong-channel-disabled|foreign-tenant|revocation|zero-vendor-writes)$' "$BASE/private/input-events.log" >> "$E" || true
  grep -E '^FAIL_GATE (Gen1 actual fresh poll|Gen1 poll after independent press|Gen1 independently served live code|Gen1 fresh counter current|SDK exact authenticated entitlement|post-optin independent two polls|post-optin fresh monitor|Gen1 durable event|Gen2 actual fixture authenticated WS|Gen2 first stored event|Gen2 second stored event|revoked WS closed)$' "$BASE/private/input-events.log" >> "$E" || true
  exit "$event_rc"
fi
note 'PASS actual-native-input-events'
STAGE=actual-readback-unbind
set +e
python3 "$CI/readback.py" --unbind-only > "$BASE/private/unbind.log" 2>&1
unbind_rc=$?
set -e
grep -E '^(PASS|FAIL_GATE) (gen1pm|gen1em|switch|pm1|em1|em|multi|multi0|gen1i3|plusi4|plusi4dc|i4g3) unbound device discovery$' "$BASE/private/unbind.log" >> "$E" || true
if ((unbind_rc)); then exit "$unbind_rc"; fi
note 'PASS actual-readback-unbind'
note 'PASS twelve fixture bindings (eight base including two Pro4PM channels + four T030 representative model fixtures): real tenant discovery and device binding, current & history data, online status, unbind verified'
STAGE=actual-t220-temperature
set +e
python3 "$CI/temperature_readback.py" > "$BASE/private/temperature.log" 2>&1
temp_rc=$?
set -e
grep -E '^(PASS|FAIL_GATE) T220 (plus1|plus1pm|plus2pm) (unpersisted access denied without upstream request|wrong Digest access exact persisted readback|actual wrong Digest challenged and rejected without read or mutation|ordinary access exact persisted readback|temperature access exact persisted readback|default mode excludes external sensors|exact external discovery|access owner readback|batch API returned six rows|batch six unique exact identities|paged six exact access identities|detail six exact identities|actual independent binding identities|all bound discovery|10[01] (exact current|exact history|online)|two independent polls|null error 85C unit and id mismatch no telemetry|sensor command explicit denial|sensor command denied (immediate|failed|expired|fenced|device_reported_failure) (invalid_command|permission_denied|operation_denied|http_forbidden|device_ack_timeout|dispatch_authorization_rejected|admission_rejected|expired_before_dispatch|accepted_expired|route_changed|route_fenced|config_changed|ancestry_changed|ancestry_rejected|device_explicit_rejection)|foreign access denied|all unbound discovery|zero upstream mutation or attempt)$|^PASS T220 all three exact host native telemetry acceptance gates$' "$BASE/private/temperature.log" >> "$E" || true
if ((temp_rc)); then exit "$temp_rc"; fi
note 'PASS actual-t220-temperature'
note 'PASS PLATFORM ACCEPTANCE (synthetic-device monitoring and scoped switch control; T030 passive input states/events durable real persistence only; T220 all three exact synthetic temperature hosts); physical hardware and formal release NOT tested'
