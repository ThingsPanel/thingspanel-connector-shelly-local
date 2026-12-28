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
note "P045 existing-install local reapply acceptance: Linux x86_64 GitHub-hosted Docker Engine, no registry/market publication, synthetic relay only"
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
# Existing current official signed v1.0.1 first, no candidate GHCR pull yet.
OLD_IMAGE='sha256:a0dd21d872dca3ff633227e9574eddec862bb1e3f69666dea0529016e5e10ca6'
NEW_REF='ghcr.io/thingspanel/thingspanel-connector-shelly-local@sha256:a95b9ff9bfcc353bd734140dc3965975473a06ed79b2728d65a0f7e9f8bbc253'
NEW_IMAGE='sha256:b836aae94f2d3f17b1f35ec6aca115bb3ddb73d927fd2b12d8712cd89eb17d5d'
step exact-clean-official-old-image python3 "$CI/official_old_bundle.py" clean
note 'PASS official v104 target image initially absent'
step build-simulator bash -c 'cd "$1" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$2" ./cmd/mock-service' _ "$REPO" "$BASE/private/simulator"
chmod 755 "$BASE/private/simulator"
step start-simulator docker run -d --name "$TP819_PROJECT-simulator" --network "${TP819_PROJECT}_thingspanel_network" --ip 172.31.219.240 --user 65534:65534 --read-only --cap-drop ALL --security-opt no-new-privileges --mount "type=bind,source=$BASE/private/simulator,target=/app,readonly" -e MOCK_HOST=0.0.0.0 -e MOCK_CONTROL_LAB=1 --entrypoint /app alpine@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab
step start-official-v104-agent python3 "$CI/official_old_bundle.py" activate pages "$BASE/private"
note 'PASS actual official default Pages v104 catalog/Agent, original trust and on-demand 1.0.1 target absent before install'
step exact-archive-official-old python3 "$CI/official_old_bundle.py" archive
note 'PASS actual public official v104 1.0.1 AMD64 archive SHA256 bd113626bb15000b544175bc1ff15cc576b2734dba1b329dd00ca34e5fff3c8e size 6717440'
step old-install-monitor python3 "$CI/existing_upgrade.py" old
note "PASS actual official 1.0.1 enabled exact image $OLD_IMAGE and one existing bound relay"
step refresh-old-broker-scope python3 tools/scope_sync.py once --stack-dir "$PWD"
STAGE=old-monitor-history
set +e
python3 "$CI/existing_upgrade.py" baseline > "$BASE/private/baseline.log" 2>&1
baseline_rc=$?
set -e
grep -E '^PASS existing (old image and same service ID|old binding/current/history/online with zero writes)$' "$BASE/private/baseline.log" >> "$E" || true
if ((baseline_rc)); then exit "$baseline_rc"; fi
# Candidate content is exact already-published immutable image; local isolated
# signed operator catalog is NOT official public catalog publication. Use the
# same supported Agent host CLI and same state directory, no backend/DB changes.
step pull-exact-v102 docker pull --platform linux/amd64 "$NEW_REF"
[[ "$(docker image inspect "$NEW_REF" --format '{{.Id}}')" == "$NEW_IMAGE" ]]
note "PASS immutable exact 1.0.2 candidate $NEW_REF config $NEW_IMAGE; not public signed release"
mkdir -m700 "$BASE/private/local-trust" "$BASE/private/local-catalog"
step local-operator-signing-key openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$BASE/private/local-trust/test-key.pem"
step local-operator-public-root openssl pkey -in "$BASE/private/local-trust/test-key.pem" -pubout -out "$BASE/private/local-trust/test-root.pem"
python3 "$CI/existing_upgrade.py" candidate-entry "$BASE/private/local-catalog-entry.json"
step local-operator-sign-catalog python3 tools/plugin_catalog.py publish --key "$BASE/private/local-trust/test-key.pem" --out "$BASE/private/local-catalog" --version "$TP819_PROJECT" --plugin-file "$BASE/private/local-catalog-entry.json"
step local-operator-verify-catalog python3 tools/plugin_catalog.py verify --trust-root "$BASE/private/local-trust/test-root.pem" --catalog "$BASE/private/local-catalog/plugin-catalog.json"
# Official v104 active bundle already verified; get exact official Agent binary from release install.
python3 - <<'PYUP'
import pathlib,sys,hashlib,shutil,os
sys.path.insert(0,str(pathlib.Path('config/native').resolve()))
import update
root=pathlib.Path.cwd();b=update.active_plugin_directory(root);assert b is not None
src=b/'bin/tp-agent';assert hashlib.sha256(src.read_bytes()).hexdigest()=='baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656'
out=pathlib.Path('../private/tp-agent-linux-amd64').resolve();shutil.copyfile(src,out);out.chmod(0o700)
PYUP
step restart-agent-with-local-candidate python3 tools/agent_host.py up --stack-dir "$PWD" --agent-dir "$PWD/.tp-agent" --agent-bin "$BASE/private/tp-agent-linux-amd64" --catalog "$BASE/private/local-catalog/plugin-catalog.json" --trust-root "$BASE/private/local-trust/test-root.pem" --agent-image 'registry.cn-hangzhou.aliyuncs.com/thingspanel/thingspanel-go@sha256:eb1409e8804845420f634a74c314ffc6debd580e52c19d4e6ce8cb8d8e7b0281' --network "${TP819_PROJECT}_thingspanel_network" --defer-scope-watcher
note 'PASS same unmodified stock Agent with explicit disposable local operator trust/catalog; NOT a public signed release'
STAGE=existing-reapply-control
set +e
python3 "$CI/existing_upgrade.py" upgrade > "$BASE/private/upgrade.log" 2>&1
upgrade_rc=$?
set -e
grep -E '^PASS existing (new catalog alone does not auto-upgrade|explicit same config reapply exact new image same install/service/device/config/credentials|fresh monitor and prior history preserved zero unsolicited writes|fresh authorized native command independent fixture and actual fresh current/history|revoked per-device command denied no extra writes|old binding unbound and local plugin uninstall complete)$' "$BASE/private/upgrade.log" >> "$E" || true
# Allowlisted filtered Boolean diagnostics and fixed marker counts only; no raw managed list or token leaves container.
grep -E '^DIAG sdk-view (before-optin|after-optin) sdk_list=(true|false) one_binding=(true|false) device_identity=(true|false) active=(true|false) credential_present=(true|false) origin_match=(true|false) protocol_identity=(true|false) optin_expected=(true|false)$|^DIAG event-count (before-optin|after-optin|failure) (control-entitlement-ready|control-scoped-subscription-granted|control-scoped-subscription-denied|control-scoped-subscription-unavailable|control-scoped-message-received|control-scoped-binding-mismatch|control-fresh-entitlement-rejected|control-fresh-entitlement-verified|control-upstream-readback-confirmed|control-upstream-readback-unconfirmed|control-cancelled-before-acknowledgement|control-acknowledgement-MQTT-publish-accepted|control-acknowledgement-MQTT-publish-unavailable|MQTT-telemetry/status-publish-failed|binding-reconciliation-failed|could-not-apply-binding|reconciliation-stopped-managed-runtime-identity-rejected) [0-9]{1,8}$|^DIAG reapply-actual-agent-generation [0-9]{1,8}$|^DIAG fresh-monitor-after-optin (true|false)$|^DIAG stock-log-driver (none|other)$|^DIAG stock-log-read (unsupported|ok|error)$|^DIAG stock-platform-command-scope verified$|^DIAG no-log-gate normal-convergence-window-35s$|^DIAG opt-in-revoked-config-readback true$|^DIAG single-native-terminal device_reported_success$' "$BASE/private/upgrade.log" >> "$E" || true
if ((upgrade_rc)); then
 grep -E '^FAIL_GATE (install 1\.0\.2 failed [a-z_]+ [a-z_]+|command terminal status (accepted|device_reported_success|device_reported_failure|failed|expired|fenced|unknown)|candidate catalog 1\.0\.2|explicit reapply enabled|new current|retained old history|new history|new online|explicit opt-in real subscription|native command receipt|fresh off current|fresh off history|fresh monitor after opt-in|existing device unbind|local plugin uninstall)$' "$BASE/private/upgrade.log" >> "$E" || true
 exit "$upgrade_rc"
fi
note 'PASS existing-install upgrade via explicit supported local reapply from actual signed v104 old image to exact 1.0.2 candidate; synthetic only, NOT public signed upgrade or automatic upgrade'
