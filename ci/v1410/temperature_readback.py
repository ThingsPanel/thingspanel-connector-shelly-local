#!/usr/bin/env python3
"""Disposable official-stock tenant API: host identity, external temperature and no writes."""
from lab_api import *
from temperature_access_gates import persist_access, missing_access_denied, wrong_digest_denied
import re, subprocess, math
assert os.environ.get('GITHUB_ACTIONS')=='true' and os.environ.get('RUNNER_OS')=='Linux'
project=os.environ['TP819_PROJECT']
assert re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',project)
assert ROOT==pathlib.Path(os.environ['RUNNER_TEMP'])/project/'stack'
admin,tenant=init()
profiles={'plus1':(18095,'aabbccddee05'),'plus1pm':(18096,'aabbccddee06'),'plus2pm':(18097,'aabbccddee07')}
keys={'temperature_c','temperature_f'}
slots=set(range(100,106)); valid={100:(-7.5,18.5),101:(0,32)}

def observer(task):
    port,_=profiles[task]
    r=json.loads(subprocess.check_output(['docker','exec',project+'-simulator','wget','-qO-',f'http://127.0.0.1:{port}/__lab/temperature-observation'],stderr=subprocess.DEVNULL,timeout=10))
    assert set(r)=={'reads','writes','challenges','rejected'} and all(type(v) is int and v>=0 for v in r.values())
    return r

def wait(task,gate,fn,seconds=150):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        try:
            if fn():print('PASS T220',task,gate,flush=True);return
        except (RuntimeError,TimeoutError,urllib.error.URLError):pass
        time.sleep(3)
    print('FAIL_GATE T220',task,gate,flush=True);raise RuntimeError('temperature gate timeout')

def records(v,token=tenant):
    res=api('GET','/api/v1/service/access/device/list',token,query={'voucher':v,'page':1,'page_size':100})
    assert isinstance(res,dict) and isinstance(res.get('list'),list)
    return res['list']

def refuse(fn):
    try: result=fn()
    except RuntimeError as e:assert 'HTTP ' in str(e) or 'returned code ' in str(e);return
    assert not result, 'request unexpectedly allowed'

def matched(rows,mac):
    got={}
    for row in rows:
        p=json.loads(row['protocol_config']);assert set(p)=={'remote_id','device_number'}
        assert p['device_number']==row['device_number'] and p['remote_id'].startswith(mac+'/temperature:')
        slot=int(p['remote_id'].split(':')[1]);assert slot not in got;got[slot]=row
    assert set(got)==slots and len({r['device_number'] for r in got.values()})==len(slots)
    return got

def current(dev):
    rows=api('GET','/api/v1/telemetry/datas/current/'+dev,tenant)
    assert isinstance(rows,list)
    return {r['key']:r['value'] for r in rows if r.get('device_id')==dev and r.get('key') in keys and r.get('ts') is not None}

def hist(dev,key):
    now=int(time.time());rows=api('GET','/api/v1/telemetry/datas/history',tenant,query={'device_id':dev,'key':key,'start_time':now-900,'end_time':now+2})
    assert isinstance(rows,list)
    return [r['value'] for r in rows if r.get('device_id')==dev and r.get('key')==key and r.get('ts') is not None]

def equal(x,y):return type(x) in (int,float) and math.isclose(x,y,rel_tol=0,abs_tol=1e-8)
def good_current(dev,expected):
    r=current(dev);return set(r)==keys and all(equal(r[k],v) for k,v in zip(('temperature_c','temperature_f'),expected))
def good_hist(dev,expected):return all(any(equal(i,v) for i in hist(dev,k)) for k,v in zip(('temperature_c','temperature_f'),expected))
def online(dev):
    r=api('GET','/api/v1/device/online/status/'+dev,tenant);return r.get('is_online')==1 and r.get('device_status')==1

def getid(r):assert isinstance(r,dict) and r.get('id');return r['id']
# Actual tenant model is created through ordinary API; no DB or provider registration.
plugin=getid(api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'shelly-local'}))
t=api('POST','/api/v1/device/template',tenant,{'name':'TP819-LAB-T220','description':'Synthetic external temperature telemetry only'})
if isinstance(t,dict) and t.get('id'):tid=t['id']
else:
    rr=api('GET','/api/v1/device/template',tenant,query={'name':'TP819-LAB-T220','page':1,'page_size':10})['list'];tid=getid(next(r for r in rr if r['name']=='TP819-LAB-T220'))
for k,u in [('temperature_c','°C'),('temperature_f','°F')]:api('POST','/api/v1/device/model/telemetry',tenant,{'data_identifier':k,'data_name':k,'unit':u,'data_type':'Number','read_write_flag':'R','description':'','device_template_id':tid})
config=getid(api('POST','/api/v1/device_config',tenant,{'name':'TP819-LAB-T220-config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':tid}))
state={}; baseline={}
for task,(port,mac) in profiles.items():
    baseline[task]=observer(task);assert baseline[task]['writes']==0
    cfg={'base_url':f'http://172.31.219.240:{port}','username':'admin','password':'lab-shelly-password','interval_seconds':10,'timeout_seconds':8,'temperature_addon':True}
    v=json.dumps(cfg,separators=(',',':'))
    bad=json.dumps({**cfg,'password':'fixture-wrong-password'},separators=(',',':'))
    missing_access_denied(refuse,lambda:records(bad),lambda:observer(task))
    print('PASS T220',task,'unpersisted access denied without upstream request',flush=True)
    persist_access(api,tenant,plugin,'TP819-LAB-T220-'+task+'-bad','tp819-lab-t220-'+task+'-bad-access',bad)
    print('PASS T220',task,'wrong Digest access exact persisted readback',flush=True)
    wrong_digest_denied(refuse,lambda:records(bad),lambda:observer(task))
    print('PASS T220',task,'actual wrong Digest challenged and rejected without read or mutation',flush=True)
    ordinary=json.dumps({**cfg,'temperature_addon':False},separators=(',',':'))
    persist_access(api,tenant,plugin,'TP819-LAB-T220-'+task+'-ordinary','tp819-lab-t220-'+task+'-ordinary-access',ordinary)
    print('PASS T220',task,'ordinary access exact persisted readback',flush=True)
    old=records(ordinary);assert len(old)==1 and json.loads(old[0]['protocol_config'])['remote_id']==mac+'/switch:0'
    print('PASS T220',task,'default mode excludes external sensors',flush=True)
    aid=persist_access(api,tenant,plugin,'TP819-LAB-T220-'+task,'tp819-lab-t220-'+task+'-access',v)
    print('PASS T220',task,'temperature access exact persisted readback',flush=True)
    got=matched(records(v),mac);print('PASS T220',task,'exact external discovery',flush=True)
    devices=[]
    for slot,row in got.items():devices.append({'device_name':f'TP819-LAB-T220-{task}-{slot}','device_number':row['device_number'],'device_config_id':config,'protocol_config':row['protocol_config']})
    result=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':aid,'device_list':devices})
    rows=result if isinstance(result,list) else []
    bound={}
    for slot,row in got.items():
        # Use named actual tenant API lookup (batch response may not include readable names).
        name=f'TP819-LAB-T220-{task}-{slot}'
        rr=api('GET','/api/v1/device/list',tenant,query={'name':name,'page':1,'page_size':10})['list']
        dev=getid(next(r for r in rr if r.get('name')==name))
        detail=api('GET','/api/v1/device/detail/'+dev,tenant);assert detail.get('device_number') and detail['device_number']!=row['device_number'] and json.loads(detail['protocol_config'])==json.loads(row['protocol_config'])
        bound[slot]=dev
    state[task]=(v,bound);assert len(set(bound.values()))==len(slots)
    print('PASS T220',task,'actual independent binding identities',flush=True)
# Normal stock scope synchronization, no manual ACL or database change.
subprocess.run(['python3','tools/scope_sync.py','once','--stack-dir',str(ROOT)],check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=90)
for task,(v,bound) in state.items():
    _,mac=profiles[task]
    wait(task,'all bound discovery',lambda:all(r.get('is_bind') is True for r in matched(records(v),mac).values()))
    for slot,expected in valid.items():
        dev=bound[slot];wait(task,f'{slot} exact current',lambda:good_current(dev,expected));wait(task,f'{slot} exact history',lambda:good_hist(dev,expected));wait(task,f'{slot} online',lambda:online(dev))
    after=observer(task)['reads'];wait(task,'two independent polls',lambda:observer(task)['reads']>=after+2)
    for slot in (102,103,104,105):
        dev=bound[slot];assert current(dev)=={} and all(hist(dev,k)==[] for k in keys), 'invalid sample leaked'
        assert not online(dev), 'invalid sensor falsely online'
    print('PASS T220',task,'null error 85C unit and id mismatch no telemetry',flush=True)
    refuse(lambda:api('POST','/api/v1/command/datas/pub',tenant,{'device_id':bound[100],'identify':'set_power','value':'{"value":true}','ack_timeout_seconds':30}))
    print('PASS T220',task,'sensor command denied',flush=True)
# Other tenant exists from unchanged native control regression; create unique separate probe tenant.
other={'email':'tp819-lab-t220-other@example.invalid','password':'Aa9!'+secrets.token_hex(9)}
api('POST','/api/v1/user',admin,{**other,'name':'TP819 Lab T220 Other','phone_number':'2025550103','remark':'isolated authorization probe'})
foreign=login(other)
for task,(v,bound) in state.items():
    refuse(lambda:api('GET','/api/v1/device/detail/'+bound[100],foreign));refuse(lambda:api('POST','/api/v1/command/datas/pub',foreign,{'device_id':bound[100],'identify':'set_power','value':'{"value":true}'}));print('PASS T220',task,'foreign access denied',flush=True)
    for dev in bound.values():api('DELETE','/api/v1/device/'+dev,tenant)
    _,mac=profiles[task]
    wait(task,'all unbound discovery',lambda:all(not r.get('is_bind',False) for r in matched(records(v),mac).values()))
    assert observer(task)['writes']==0;print('PASS T220',task,'zero upstream mutation or attempt',flush=True)
print('PASS T220 all three exact host native telemetry acceptance gates',flush=True)
