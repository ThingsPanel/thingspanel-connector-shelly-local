#!/usr/bin/env python3
"""Real ThingsPanel manual device command API with isolated synthetic fixtures only."""
from lab_api import *
from datetime import datetime
import re, subprocess

assert os.environ.get('GITHUB_ACTIONS') == 'true' and os.environ.get('RUNNER_OS')=='Linux'
project=os.environ['TP819_PROJECT']
assert re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',project)
assert ROOT==pathlib.Path(os.environ['RUNNER_TEMP'])/project/'stack'
admin,tenant=init()
state=read_private('p045-bound-ids.json')
ports={'gen1pm':18081,'switch':18083}
channel_names={'0':'multi0','1':'multi1','2':'multi2','3':'multi'}
accepted={'device_reported_success'}
negative={'device_reported_failure','expired','failed','fenced'}
all_terminal=accepted|negative|{'unknown'}

# Independent observation on the isolated synthetic container only. This is
# read-only test instrumentation, not a fake command acknowledgement.
def observer(task):
    assert task in ports
    raw=subprocess.check_output(['docker','exec',project+'-simulator','wget','-qO-',f'http://127.0.0.1:{ports[task]}/__lab/control-observation'],stderr=subprocess.DEVNULL,timeout=10)
    r=json.loads(raw)
    assert set(r)=={'output','writes'} and type(r['output']) is bool and type(r['writes']) is int and r['writes']>=0
    return r

def snapshots():
    out={task:observer(task) for task in ('gen1pm','switch')}
    raw=subprocess.check_output(['docker','exec',project+'-simulator','wget','-qO-','http://127.0.0.1:18088/__lab/pro4pm-observation'],stderr=subprocess.DEVNULL,timeout=10)
    channels=json.loads(raw)
    assert set(channels)==set(channel_names)
    for k,r in channels.items():
        assert set(r)=={'output','writes'} and type(r['output']) is bool and type(r['writes']) is int and r['writes']>=0
        out[channel_names[k]]=r
    return out

def check_no_mutation(before,seconds=3):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        assert snapshots()==before, 'unexpected cross-binding/unauthorized synthetic mutation'
        time.sleep(.3)

def wait(label,fn,seconds=90):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        try:
            result=fn()
            if result is not None and result is not False:return result
        except (TimeoutError,urllib.error.URLError,RuntimeError):pass
        time.sleep(2)
    print('FAIL_GATE '+label,flush=True)
    raise RuntimeError('timeout '+label)

def stamp(v):
    if isinstance(v,(float,int)) and not isinstance(v,bool):return v/1000 if v>1e12 else v
    if isinstance(v,str):return datetime.fromisoformat(v.replace('Z','+00:00')).timestamp()
    raise AssertionError('unrecognized platform sample timestamp')

def current(task,value):
    dev=state[task]['device_id']
    rows=api('GET','/api/v1/telemetry/datas/current/'+dev,tenant)
    hits=[r for r in rows if r.get('device_id')==dev and r.get('key')=='output' and r.get('ts') is not None and type(r.get('value')) in (int,float) and r['value']==int(value)]
    return stamp(hits[0]['ts']) if len(hits)==1 else None

def newer_current(task,value,prev):
    ts=current(task,value)
    return ts if ts is not None and ts>prev else None

def history(task,value,prev):
    dev=state[task]['device_id'];now=int(time.time())
    rows=api('GET','/api/v1/telemetry/datas/history',tenant,query={'device_id':dev,'key':'output','start_time':now-600,'end_time':now+2})
    return any(r.get('device_id')==dev and r.get('key')=='output' and type(r.get('value')) in (float,int) and r['value']==int(value) and r.get('ts') is not None and stamp(r['ts'])>prev for r in rows)

def submit(task,want,token=tenant):
    info=state[task]
    assert type(want) is bool
    # Official CE v1.4.9 manual device command API; value must be a JSON string.
    r=api('POST','/api/v1/command/datas/pub',token,{'device_id':info['device_id'],'identify':'set_power','value':json.dumps({'value':want},separators=(',',':')),'ack_timeout_seconds':30})
    assert r.get('status')=='accepted' and re.fullmatch(r'[A-Za-z0-9-]{16,128}',r.get('message_id',''))
    return r['message_id']

def terminal(task,message,expect):
    def check():
        r=api('GET','/api/v1/command/datas/status/'+message,tenant)
        assert r.get('message_id')==message and r.get('device_id')==state[task]['device_id'],'receipt identity mismatch'
        status=r.get('status')
        if status in all_terminal:
            if status not in expect:
                err=r.get('error_message','');known={
                    'device acknowledgement timed out':'device_ack_timeout',
                    'caller or command configuration no longer authorized':'dispatch_authorization_rejected',
                    'expired before dispatch':'expired_before_dispatch',
                    'route changed before dispatch':'route_changed',
                    'command configuration changed before dispatch':'config_changed',
                    'device ancestry changed before dispatch':'ancestry_changed',
                    'broker publication outcome unknown':'broker_publication_unknown',
                }
                category=known.get(err,'other')
                o=snapshots()[task]
                print(f'FAIL_GATE {task} terminal command result {status} reason={category}',flush=True)
                print(f'DIAG {task} synthetic writes={o["writes"]} output={"on" if o["output"] else "off"}',flush=True)
                raise AssertionError('unexpected terminal command result')
            return status
        return None
    return wait(task+' terminal command result', check,90)

baseline=snapshots()
assert all(r=={'output':True,'writes':0} for r in baseline.values())
assert state['gen1pm']['protocol']['control_enabled'] is True and state['switch']['protocol']['control_enabled'] is True and state['multi']['protocol']['control_enabled'] is True and state['multi0']['protocol']['control_enabled'] is False
assert state['multi']['access_id']==state['multi0']['access_id']
assert len(set(s['actual_device_number'] for s in state.values()))==len(state)
for task in ('gen1pm','switch','multi'):
    prior=wait(task+' initial current',lambda:current(task,True))
    for want,label in ((False,'off'),(True,'on')):
        before=snapshots()
        sibling_prior=wait('multi0 initial current',lambda:current('multi0',True)) if task=='multi' else None
        message=submit(task,want)
        terminal(task,message,accepted)
        actual=snapshots()
        expected={**before,task:{'output':want,'writes':before[task]['writes']+1}}
        assert actual==expected, 'actual synthetic device/channel readback differs or another binding changed'
        prior_new=wait(task+' fresh current '+label,lambda:newer_current(task,want,prior))
        wait(task+' fresh history '+label,lambda:history(task,want,prior))
        prior=prior_new
        if task=='multi':
            wait('multi0 fresh current on',lambda:newer_current('multi0',True,sibling_prior))
            wait('multi0 fresh history on',lambda:history('multi0',True,sibling_prior))
            assert snapshots()==expected, 'unexpected delayed sibling mutation'
        print(f'PASS {task} {label} native command receipt independent synthetic status and fresh platform current/history',flush=True)

# Same tenant and same Pro4PM device/access, channel 0 explicitly opted out; fixture
# would accept a relay mutation if incorrectly addressed, so count must not rise.
before=snapshots()
try: message=submit('multi0',False)
except RuntimeError as exc:
    assert 'HTTP ' in str(exc) or 'returned code ' in str(exc)
else: terminal('multi0',message,negative)
check_no_mutation(before)
print('PASS wrong opted-out binding denied without any synthetic mutation',flush=True)
print('PASS Pro4PM same-device channel0 denied and channels0-2 unchanged',flush=True)

# A separate freshly created test tenant cannot command or query the other
# tenant's devices. Only the disposable isolated CI stack is involved.
other={'email':'tp819-lab-other@example.invalid','password':'Aa9!'+secrets.token_hex(9)}
api('POST','/api/v1/user',admin,{**other,'name':'TP819 Lab Other Tenant','phone_number':'2025550101','remark':'isolated test-only authorization probe'})
other_token=login(other)
for target in ('gen1pm','multi'):
    try:api('GET','/api/v1/device/detail/'+state[target]['device_id'],other_token)
    except RuntimeError as exc:assert 'HTTP ' in str(exc) or 'returned code ' in str(exc)
    else:raise AssertionError('test tenant isolation failed')
    try:submit(target,False,other_token)
    except RuntimeError as exc:assert 'HTTP ' in str(exc) or 'returned code ' in str(exc)
    else:raise AssertionError('foreign tenant command accepted')
check_no_mutation(before)
print('PASS cross-tenant native API denies foreign binding without any synthetic mutation',flush=True)

# Revoke the explicit per-device authorization by the actual tenant update API.
# Send immediately after persisted readback; the connector has to revalidate
# fresh configuration rather than rely on an old successful binding snapshot.
for target in ('gen1pm','multi'):
    revoked=state[target];cfg={**revoked['protocol'],'control_enabled':False}
    api('PUT','/api/v1/device',tenant,{'id':revoked['device_id'],'protocol_config':json.dumps(cfg,separators=(',',':'))})
    detail=api('GET','/api/v1/device/detail/'+revoked['device_id'],tenant)
    assert json.loads(detail['protocol_config'])==cfg
    try: message=submit(target,False)
    except RuntimeError as exc:assert 'HTTP ' in str(exc) or 'returned code ' in str(exc)
    else:terminal(target,message,negative)
    check_no_mutation(before)
print('PASS revoked per-device authorization denied without any synthetic mutation',flush=True)
print('PASS actual native synthetic command-control acceptance gates',flush=True)
