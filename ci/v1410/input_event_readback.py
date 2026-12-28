#!/usr/bin/env python3
"""Real native event persistence, disposable CI PostgreSQL READ ONLY; no tenant history API.
Only fixed fixture IDs from tenant API, no DB writes, raw rows never logged/artifacted.
"""
from lab_api import *
import re,subprocess,uuid,sys
from input_event_scope import scoped_tenant_id, scoped_device_id
from input_sdk_diagnostic import classify_result
from datetime import datetime
# Stage labels are static and allowlisted by run.sh; never include raw DB/API details.
stage='setup'
def fixed_stage_failure(kind, value, traceback):
    print('FAIL_STAGE '+stage,flush=True)
    sys.__excepthook__(kind,value,traceback)  # private runner-only log
sys.excepthook=fixed_stage_failure
assert os.environ.get('GITHUB_ACTIONS')=='true' and os.environ.get('RUNNER_OS')=='Linux'
project=os.environ['TP819_PROJECT']
assert re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',project)
assert ROOT==pathlib.Path(os.environ['RUNNER_TEMP'])/project/'stack'
stage='tenant-login'
admin,tenant=init()
stage='binding-scope'
bound=read_private('p045-bound-ids.json')
tasks=('gen1i3','plusi4','plusi4dc','i4g3')
ports={'gen1i3':18091,'plusi4':18092,'plusi4dc':18093,'i4g3':18094}
assert set(tasks)<=set(bound)
# Pinned CE generates 8 lowercase hex tenant IDs for fresh tenant users;
# device IDs remain full UUID. Both are from real authenticated API bindings,
# never arbitrary DB inputs.
fixture={}
for task in tasks:
    p=bound[task]
    d=api('GET','/api/v1/device/detail/'+scoped_device_id(p['device_id']),tenant)
    assert d['id']==p['device_id'] and d['device_number']==p['actual_device_number']
    assert json.loads(d['protocol_config'])==p['protocol'] and p['protocol']['input_events_enabled'] is False
    assert d['device_config_id']==p['config_id'] and d['service_access_id']==p['access_id']
    fixture[task]=(scoped_tenant_id(d['tenant_id']),scoped_device_id(d['id']))
assert len({x[0] for x in fixture.values()})==1 and len({x[1] for x in fixture.values()})==4
# psql uses local disposable host/container secret without exposing it, readonly
# transaction plus exact tenant+device predicate, one aggregate result only.
SQL="""BEGIN READ ONLY;
SET LOCAL statement_timeout = '5s';
SELECT json_build_object(
 'events', coalesce((SELECT json_agg(json_build_object('id',id,'identify',identify,'data',data,'ts',extract(epoch from ts)) ORDER BY ts,id) FROM public.event_datas WHERE tenant_id=:'tenant' AND device_id=:'device'),'[]'::json),
 'receipts', coalesce((SELECT json_agg(json_build_object('id',id,'source_event_id',source_event_id,'state',state,'payload',convert_from(payload,'UTF8')::json,'processed',processed_at IS NOT NULL) ORDER BY created_at,id) FROM public.broker_ingress_receipts WHERE tenant_id=:'tenant' AND device_id=:'device' AND stream='event'),'[]'::json)
);
ROLLBACK;
"""
COUNT_SQL="""BEGIN READ ONLY;
SET LOCAL statement_timeout = '5s';
SELECT json_build_object(
 'business',(SELECT count(*) FROM public.event_datas WHERE tenant_id=:'tenant' AND device_id=:'device'),
 'receipts',(SELECT count(*) FROM public.broker_ingress_receipts WHERE tenant_id=:'tenant' AND device_id=:'device' AND stream='event'),
 'processed',(SELECT count(*) FROM public.broker_ingress_receipts WHERE tenant_id=:'tenant' AND device_id=:'device' AND stream='event' AND state='processed'),
 'pending',(SELECT count(*) FROM public.broker_ingress_receipts WHERE tenant_id=:'tenant' AND device_id=:'device' AND stream='event' AND state='pending'),
 'dead',(SELECT count(*) FROM public.broker_ingress_receipts WHERE tenant_id=:'tenant' AND device_id=:'device' AND stream='event' AND state='dead'),
 'fenced',(SELECT count(*) FROM public.broker_ingress_receipts WHERE tenant_id=:'tenant' AND device_id=:'device' AND stream='event' AND state='fenced'),
 'quarantine',(SELECT count(*) FROM public.broker_ingress_quarantine WHERE tenant_id=:'tenant' AND device_id=:'device' AND (topic LIKE 'devices/event/%' OR topic LIKE 'plugin/shelly-local/devices/event/%'))
);
ROLLBACK;
"""
def read_scoped(task,sql):
    t,d=fixture[task]
    cmd=['docker','compose','exec','-T','postgres','sh','-ec','PGPASSWORD="$POSTGRES_PASSWORD" exec psql -X -qAt -h 127.0.0.1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1 "$@"','psql','-v','tenant='+t,'-v','device='+d]
    r=subprocess.run(cmd,cwd=ROOT,input=sql,text=True,stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,timeout=12)
    if r.returncode:raise RuntimeError('read-only stored-event query failed')
    return json.loads(r.stdout.strip())
def stored(task):
    result=read_scoped(task,SQL);assert set(result)=={'events','receipts'}
    return result
def diagnose_counts(task):
    fields=('business','receipts','processed','pending','dead','fenced','quarantine')
    try:
        result=read_scoped(task,COUNT_SQL)
        assert set(result)==set(fields) and all(type(result[k]) is int and 0<=result[k]<=9999 for k in fields)
        print('DIAG input-counts '+task+' '+' '.join(k+'='+str(result[k]) for k in fields),flush=True)
    except Exception:
        print('DIAG input-counts '+task+' unavailable',flush=True)
def wait(label,fn,seconds=100):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        try:
            result=fn()
            if result is not None and result is not False:return result
        except (RuntimeError,TimeoutError,urllib.error.URLError,subprocess.TimeoutExpired):pass
        time.sleep(1)
    print('FAIL_GATE '+label,flush=True);raise RuntimeError('timeout')
def verify_count(task,count):
    r=stored(task);rows=r['events'];receipts=r['receipts']
    if len(rows)<count or len(receipts)<count or any(x['state']=='pending' for x in receipts):return None
    assert len(rows)==len(receipts)==count and all(x['state']=='processed' and x['processed'] is True for x in receipts)
    source_ids=set();events_by_id={x['id']:x for x in rows}
    for x in receipts:
        payload=x['payload'];sid=x['source_event_id']
        assert re.fullmatch(r'[0-9a-f]{64}',sid) and payload['source_event_id']==sid and sid not in source_ids
        source_ids.add(sid)
        # Pinned reliable processor uses uuid.NewSHA1(uuid.NameSpaceOID,
        # receipt.ID+"/"+device.ID+"/event"). Independently correlate storage.
        eid=str(uuid.uuid5(uuid.NAMESPACE_OID,x['id']+'/'+fixture[task][1]+'/event'))
        row=events_by_id[eid];assert row['identify']==payload['method'] and row['data']==payload['params']
        assert row['identify']=='input_single_push' and row['data']['channel']==0
        assert isinstance(row['data']['observed_at'],str) and isinstance(row['ts'],(float,int))
    assert len(source_ids)==count
    return rows
def quiet(task,count,seconds=3):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        r=stored(task)
        assert len(r['events'])==len(r['receipts'])==count,'unexpected native persisted event'
        time.sleep(.5)
def observe(task):
    raw=subprocess.check_output(['docker','exec',project+'-simulator','wget','-qO-',f'http://127.0.0.1:{ports[task]}/__lab/input-observation'],stderr=subprocess.DEVNULL,timeout=8)
    r=json.loads(raw)
    assert set(r)=={'generated','delivered','auth_count','sessions','status_reads','last_status_ms','counter','writes','reported_counter','live_status_reads'} and all(type(x) is int for x in r.values())
    return r
def press(task,channel=0,replay=False):
    method='S' if task=='gen1i3' else 'single_push'
    raw=subprocess.check_output(['docker','exec',project+'-simulator','wget','-qO-','--header','Content-Type: application/json','--post-data',json.dumps({'channel':channel,'event':method,'replay':replay},separators=(',',':')),f'http://127.0.0.1:{ports[task]}/__lab/input-press'],stderr=subprocess.DEVNULL,timeout=8)
    row=json.loads(raw);assert set(row)=={'generated','delivered'} and all(type(x) is int for x in row.values())
    return row
def press_gen1_live():
    g='gen1i3'
    def recent():
        x=observe(g);age=time.time()-x['last_status_ms']/1000
        return x if 0<=age<=2 and x['status_reads']>0 else None
    before=wait('Gen1 actual fresh poll',recent,25)
    delay=before['last_status_ms']/1000+7-time.time()
    if delay>0:time.sleep(delay)
    assert observe(g)['status_reads']==before['status_reads'],'unexpected intervening poll'
    pressed=press(g);assert pressed['generated']==before['generated']+1
    counter=before['counter']+1
    wait('Gen1 poll after independent press',lambda:observe(g)['status_reads']>before['status_reads'],20)
    # An independently served authenticated status response must actually carry the
    # live five-second event code and the new counter, not merely an expired count.
    wait('Gen1 independently served live code',lambda:(x if (x:=observe(g))['reported_counter']==counter and x['live_status_reads']>before['live_status_reads'] else None),3)
    print('DIAG input-live-code verified',flush=True)
    # Actual count readback proves the poll reached the fixture, independent of event storage.
    wait('Gen1 fresh counter current',lambda:current(g).get('input_event_count',{}).get('value')==counter,35)
    return counter
def current(task):
    device=fixture[task][1]
    rows=api('GET','/api/v1/telemetry/datas/current/'+device,tenant)
    return {r['key']:r for r in rows if r.get('device_id')==device and r.get('ts') is not None}
def stamp(v):
    if isinstance(v,(float,int)): return v/1000 if v>1e12 else v
    if isinstance(v,str):return datetime.fromisoformat(v.replace('Z','+00:00')).timestamp()
    raise AssertionError('bad timestamp')
def fresh(task,key,after):
    r=current(task).get(key)
    return r if r and stamp(r['ts'])>after else None
def update(task,enabled):
    p=bound[task];cfg={**p['protocol'],'input_events_enabled':enabled}
    api('PUT','/api/v1/device',tenant,{'id':p['device_id'],'protocol_config':json.dumps(cfg,separators=(',',':'))})
    d=api('GET','/api/v1/device/detail/'+p['device_id'],tenant);assert json.loads(d['protocol_config'])==cfg
def sdk_flags(task,enabled):
    # Normal managed runtime bearer and API response stay inside already
    # installed disposable connector. Export fixed results or failure category.
    label=task+('-optin' if enabled else '-optout')
    try:
        ledger=json.loads(subprocess.check_output(['docker','exec','tp-agent-'+project,'cat','/run/agent/state/state.json.activation'],stderr=subprocess.DEVNULL,timeout=10))
        cid=ledger['instances']['shelly-local']['container_id']
        assert re.fullmatch(r'[0-9a-f]{64}',cid)
    except Exception:
        print('DIAG input-sdk-read '+label+' container-unavailable',flush=True)
        return False
    p=bound[task];t,d=fixture[task];cfg=p['protocol']
    shell="""set -eu
        test "$THINGSPANEL_BACKEND_URL" = http://backend:9999 && test "$SERVICE_SYNC_INTERVAL" = 10s || exit 10
        token="${TP_PLUGIN_RUNTIME_TOKEN:-}"
        if [ -z "$token" ] && [ -n "${TP_PLUGIN_RUNTIME_TOKEN_FILE:-}" ]; then token="$(cat "$TP_PLUGIN_RUNTIME_TOKEN_FILE")" || exit 11; fi
        test -n "$token" || exit 11
        # BusyBox ash supports pipefail. Bound in-container read to <=1MiB,
        # distinguish unsuccessful HTTP/transport from parsed entitlement flags.
        set -o pipefail || exit 10
        body="$(wget -T 12 -qO- --header "Authorization: Bearer $token" --header 'Content-Type: application/json' --post-data '{"service_identifier":"shelly-local"}' http://backend:9999/api/v1/plugin/service/access/list | head -c 1048577)" || exit 12
        test "${#body}" -gt 0 && test "${#body}" -le 1048576 || exit 13
        printf '%s
' "$body" | awk -v label="$2" -v did="$3" -v number="$4" -v tenant="$5" -v cfg="$6" -v access="$7" -v remote="$8" -v discovery="$9" -v expect="${10}" -v expected_origin="${11}" "$1" || exit 14
    """
    script=pathlib.Path(__file__).with_name('input_sdk_filter.awk').read_text()
    line=None
    try:
        args=['docker','exec',cid,'sh','-c',shell,'diagnostic',script,label,d,p['actual_device_number'],t,p['config_id'],p['access_id'],cfg['remote_id'],cfg['device_number'],'true' if enabled else 'false',f'http://172.31.219.240:{ports[task]}']
        result=subprocess.run(args,stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,timeout=20)
        status,line=classify_result(label,result.returncode,result.stdout)
    except subprocess.TimeoutExpired:
        status='exec-timeout'
    except Exception:
        status='exec-unavailable'
    print('DIAG input-sdk-read '+label+' '+status,flush=True)
    if line is None:
        return False
    print(line,flush=True)
    return line.count('=true')==8

def wait_sdk_flags(task,enabled):
    # Retrying this ordinary authenticated READ only is safe. An unavailable
    # read or parsed false/mismatched grant will never authorize an event.
    # No device write, config retry, mocked response, or weakened 8-true gate.
    return wait('SDK exact authenticated entitlement',lambda:sdk_flags(task,enabled),60)

def ready_after_optin(task,key):
    update(task,True)
    wait_sdk_flags(task,True)
    before=observe(task)['status_reads']
    # Exact actual running catalog is 10s (verified separately). Give at least
    # two reconcile intervals and two new independent observed polls; merely
    # reading a fresh current sample is not proof of new runtime generation.
    time.sleep(25)
    wait('post-optin independent two polls',lambda:observe(task)['status_reads']>=before+2,25)
    wait_sdk_flags(task,True)
    wall=time.time()
    wait('post-optin fresh monitor',lambda:fresh(task,key,wall),20)
    print('DIAG input-post-optin '+task+' waited-two-reconcile-intervals-two-polls',flush=True)
def model_events(task,token=tenant):
    p=bound[task];out=api('GET','/api/v1/device/model/events',token,query={'device_template_id':p['template_id'],'page':1,'page_size':50})
    return out.get('list',[]) if isinstance(out,dict) else out
for task in tasks:
    stage='event-model-readback'
    actual=model_events(task)
    expect=('single_push','double_push','triple_push','long_push','short_long_push','long_short_push') if task=='gen1i3' else ('btn_down','btn_up','single_push','double_push','triple_push','long_push')
    assert {r['data_identifier'] for r in actual}=={'input_'+e for e in expect}
    assert all(r.get('device_template_id')==bound[task]['template_id'] for r in actual)
    assert all(r.get('tenant_id')==fixture[task][0] for r in actual)
    stage='initial-persistence-readonly'
    assert verify_count(task,0) is not None
print('PASS actual tenant event model definitions',flush=True)
stage='button-null-readback'
for t,enabled in [('plusi4',True),('plusi4dc',False)]:
    rows=current(t);assert rows['input_enabled']['value'] is enabled and rows['input_mode_button']['value'] is True and 'input_state' not in rows
    p=api('GET','/api/v1/device/online/status/'+fixture[t][1],tenant);assert p['is_online']==1 and p['device_status']==1
print('PASS button null disabled input and online without false state',flush=True)
# Default off: genuine fixture stimuli generate independently, connector has
# no authorized session, no event history fabricated.
stage='default-opt-out'
wait_sdk_flags('gen1i3',False);wait_sdk_flags('plusi4',False)
i0=observe('gen1i3');b0=observe('plusi4')
press_gen1_live();press('plusi4')
assert observe('gen1i3')['generated']==i0['generated']+1 and observe('plusi4')['generated']==b0['generated']+1 and observe('plusi4')['sessions']==0
for t in tasks:quiet(t,0,1)
print('PASS default opt-out no event persistence',flush=True)
# Gen1: wait beyond activation, baseline then inject in the valid five-second
# event lifetime immediately before an independently observed 10s poll.
stage='gen1-observation'
g='gen1i3';ready_after_optin(g,'input_event_count')
quiet(g,0,2)
def gen1_press_expected(n):
    counter=press_gen1_live()
    try:
        rows=wait('Gen1 durable event',lambda:verify_count(g,n),65)
    except Exception:
        diagnose_counts(g)
        raise
    assert rows[-1]['data']['counter']==counter and rows[-1]['data']['event_code']=='S'
    return counter
first=gen1_press_expected(1)
second=gen1_press_expected(2);assert second==first+1
# Ordinary additional polls same event counter cannot duplicate it.
time.sleep(12);quiet(g,2,2)
print('PASS Gen1 distinct observed repeat events and stored durable receipt',flush=True)
# Gen2: authenticated stock connector WS after explicit per-asset authorization.
stage='gen2-observation'
b='plusi4';ready_after_optin(b,'input_enabled')
session=wait('Gen2 actual fixture authenticated WS',lambda:(o if (o:=observe(b))['sessions']==1 and o['auth_count']>0 else None),70)
time.sleep(2);quiet(b,0,2)
p1=press(b);assert p1['generated']==b0['generated']+2 and p1['delivered']==session['delivered']+1
try:
    rows=wait('Gen2 first stored event',lambda:verify_count(b,1),60)
except Exception:
    diagnose_counts(b)
    raise
ts1=rows[0]['data']['source_timestamp']
p2=press(b);assert p2['generated']==p1['generated']+1
try:
    rows=wait('Gen2 second stored event',lambda:verify_count(b,2),60)
except Exception:
    diagnose_counts(b)
    raise
assert rows[1]['data']['source_timestamp']>ts1
rep=press(b,replay=True);assert rep['generated']==p2['generated'] and rep['delivered']==p2['delivered']+1
quiet(b,2,5)
print('PASS Gen2 distinct device events and duplicate exact tuple suppressed in storage',flush=True)
# Wrong channel envelope is independently injected; no cross-channel persistence.
stage='wrong-channel-disabled'
wrong=press(b,channel=1);assert wrong['generated']==p2['generated']+1
quiet(b,2,3)
disabled='plusi4dc';update(disabled,True);time.sleep(24)
assert observe(disabled)['sessions']==0
press(disabled);quiet(disabled,0,5);quiet('i4g3',0,2)
print('PASS wrong channel disabled physical input and default opt-out denied',flush=True)
# Normal actual tenant API denies foreign fixture access and event model records.
stage='foreign-tenant'
other={'email':'tp819-lab-t030-other@example.invalid','password':'Aa9!'+secrets.token_hex(9)}
api('POST','/api/v1/user',admin,{**other,'name':'TP819 T030 Other Tenant','phone_number':'2025550111','remark':'isolated test only'})
ot=login(other)
for t in (g,b):
    try:api('GET','/api/v1/device/detail/'+fixture[t][1],ot)
    except RuntimeError as exc:assert 'HTTP ' in str(exc) or 'returned code ' in str(exc)
    else:raise AssertionError('foreign device access accepted')
    try:foreign=model_events(t,ot)
    except RuntimeError as exc:assert 'HTTP ' in str(exc) or 'returned code ' in str(exc)
    else:assert not foreign
    try:api('PUT','/api/v1/device',ot,{'id':fixture[t][1],'protocol_config':json.dumps({**bound[t]['protocol'],'input_events_enabled':False})})
    except RuntimeError as exc:assert 'HTTP ' in str(exc) or 'returned code ' in str(exc)
    else:raise AssertionError('foreign device opt-in change accepted')
    actual=api('GET','/api/v1/device/detail/'+fixture[t][1],tenant)
    assert json.loads(actual['protocol_config'])['input_events_enabled'] is True
print('PASS foreign tenant device/model access denied',flush=True)
# Revoke via normal API, wait for ordinary binding reconciliation and WS close.
stage='revocation'
update(g,False);update(b,False)
wait('revoked WS closed',lambda:observe(b)['sessions']==0,60)
time.sleep(21)
press_gen1_live();press(b)
time.sleep(12)
quiet(g,2,3);quiet(b,2,3);quiet(disabled,0,2);quiet('i4g3',0,2)
print('PASS revoked input authorization no further persisted event',flush=True)
stage='zero-vendor-writes'
assert all(observe(t)['writes']==0 for t in tasks)
print('PASS input fixtures zero vendor writes',flush=True)
print('PASS tenant event history API unavailable source verified read-only persistence only',flush=True)
