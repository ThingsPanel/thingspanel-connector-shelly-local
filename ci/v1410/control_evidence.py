#!/usr/bin/env python3
"""Failure-path fixed control event counts; not acceptance or raw logs."""
import json,os,re,subprocess
p=os.environ['TP819_PROJECT']
assert re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',p)
def run(*args):return subprocess.check_output(args,stderr=subprocess.DEVNULL,text=True,timeout=30)
ledger=json.loads(run('docker','exec','tp-agent-'+p,'cat','/run/agent/state/state.json.activation'))
cid=ledger['instances']['shelly-local']['container_id']
assert re.fullmatch(r'[0-9a-f]{64}',cid)
# Capture stdout/stderr privately and count exact allowlisted phrases. No raw logs printed.
r=subprocess.run(['docker','logs',cid],stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,timeout=30)
markers=('control entitlement ready','control scoped subscription granted','control scoped subscription denied','control scoped subscription unavailable','control scoped message received','control scoped binding mismatch','control fresh entitlement rejected','control fresh entitlement verified','control upstream readback confirmed','control upstream readback unconfirmed','control poll busy or unavailable','control unsupported command payload','control cancelled before acknowledgement','control binding changed before acknowledgement','control acknowledgement MQTT publish accepted','control acknowledgement MQTT publish unavailable')
for marker in markers:print('DIAG control-event',marker.replace(' ','-'),sum(marker in line for line in r.stdout.splitlines()))
