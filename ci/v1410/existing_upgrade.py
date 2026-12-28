#!/usr/bin/env python3
"""One disposable stock v1.4.10 existing-install local reapply test; no production."""
from lab_api import *
from datetime import datetime
import hashlib,re,subprocess,sys
OLD='sha256:a0dd21d872dca3ff633227e9574eddec862bb1e3f69666dea0529016e5e10ca6'
NEW='sha256:b836aae94f2d3f17b1f35ec6aca115bb3ddb73d927fd2b12d8712cd89eb17d5d'
CIDR='172.31.219.240/32'
PROJECT=os.environ['TP819_PROJECT']
assert os.environ.get('GITHUB_ACTIONS')=='true' and os.environ.get('RUNNER_OS')=='Linux' and re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',PROJECT)
assert ROOT==pathlib.Path(os.environ['RUNNER_TEMP'])/PROJECT/'stack'

def candidate_entry(path):
    # Use exact reviewed 1.0.2 source catalog template, same service/network
    # identity. Match stock production operator sync interval; not a signed release.
    template=pathlib.Path(__file__).resolve().parents[2]/'plugin-catalog-entry.example.json'
    e=json.loads(template.read_text());assert e['version']=='1.0.2' and e['id']=='shelly-local'
    e['image_id']=NEW;e['image_platform']='linux/amd64'
    e['env'].append('SERVICE_SYNC_INTERVAL=10s')
    e['platform']['network_alias']='shelly-local'
    pathlib.Path(path).write_text(json.dumps(e))

if sys.argv[1]=='candidate-entry':
    candidate_entry(sys.argv[2]);sys.exit(0)
admin,tenant=init()
STATE='p045-existing-upgrade.private.json'
def wait(label,fn,seconds=180):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        try:
            res=fn()
            if res is not None and res is not False:return res
        except (RuntimeError,TimeoutError,urllib.error.URLError): pass
        time.sleep(2)
    print('FAIL_GATE '+label,flush=True);raise RuntimeError('timeout '+label)
def run(*args):return subprocess.check_output(args,stderr=subprocess.DEVNULL,timeout=30)
def observe():
    r=json.loads(run('docker','exec',PROJECT+'-simulator','wget','-qO-','http://127.0.0.1:18081/__lab/control-observation'))
    assert set(r)=={'output','writes'} and type(r['output']) is bool and type(r['writes']) is int
    return r
def zero():assert observe()=={'output':True,'writes':0},'unexpected synthetic write before deliberate command'
def running(image):
    ledger=json.loads(run('docker','exec','tp-agent-'+PROJECT,'cat','/run/agent/state/state.json.activation'))
    row=ledger['instances']['shelly-local'];cid=row['container_id'];assert re.fullmatch(r'[0-9a-f]{64}',cid)
    x=json.loads(run('docker','inspect','--format','{{json .}}',cid));assert x['Id']==cid and x['State']['Running'] is True and x['Image']==image
    hc=x['HostConfig'];assert x['Config']['User']=='65534:65534' and hc['ReadonlyRootfs'] and 'ALL' in hc['CapDrop']
    assert [a for a in x['Config']['Env'] if a.startswith('SHELLY_ALLOWED_CIDRS=')]==['SHELLY_ALLOWED_CIDRS='+CIDR]
    return cid

def catalog_entry(v):
    rows=api('GET','/api/v1/plugin/catalog',admin);hits=[r for r in rows if r.get('id')=='shelly-local'];assert len(hits)==1 and hits[0].get('version')==v;return hits[0]
def install_view(id,v):
    r=api('GET','/api/v1/plugin/installs/'+id,admin)
    if r.get('state')=='failed':
        code=r.get('error_code','');step=r.get('op_step','')
        print('FAIL_GATE install',v,'failed',step if re.fullmatch(r'[a-z_]{0,50}',step) else 'other',code if re.fullmatch(r'[a-z_]{0,50}',code) else 'other',flush=True);raise AssertionError('actual install failed')
    return r if r.get('state')=='enabled' and r.get('version')==v and r.get('health')=='ok' else None

def service_id():
    p=api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'shelly-local'});assert isinstance(p,dict) and p.get('id');return p['id']
def detail(d):return api('GET','/api/v1/device/detail/'+d,tenant)
def parse_cfg(v):return json.loads(v) if isinstance(v,str) else v
def identity(d):
    x=detail(d);assert x.get('id')==d;out={k:x.get(k) for k in ('id','device_number','device_config_id','service_access_id','tenant_id')};assert all(out.values())
    out['protocol_config']=parse_cfg(x['protocol_config'])
    # No credential copied to state/evidence. Preserve binding credential by hash.
    voucher=x.get('voucher');assert voucher is not None
    out['voucher_sha256']=hashlib.sha256(json.dumps(voucher,sort_keys=True,separators=(',',':')).encode()).hexdigest()
    return out

def stamp(v):
    if type(v) in (int,float):return v/1000 if v>1e12 else v
    return datetime.fromisoformat(v.replace('Z','+00:00')).timestamp()
def current(d,v):
    rows=api('GET','/api/v1/telemetry/datas/current/'+d,tenant)
    expected={'output':int(v),'active_power':0,'energy_abs':1};found={r['key']:r for r in rows if r.get('device_id')==d and r.get('key') in expected}
    if not all(k in found and type(found[k].get('value')) in (float,int) and found[k]['value']==val and found[k].get('ts') is not None for k,val in expected.items()):return None
    return stamp(found['output']['ts'])
def history(d,v,exact_ts=None,after=None):
    now=int(time.time());rows=api('GET','/api/v1/telemetry/datas/history',tenant,query={'device_id':d,'key':'output','start_time':now-1800,'end_time':now+3})
    for row in rows:
        if row.get('device_id')==d and row.get('key')=='output' and type(row.get('value')) in (float,int) and row['value']==int(v) and row.get('ts') is not None:
            ts=stamp(row['ts'])
            if exact_ts is not None and abs(ts-exact_ts)>.001:continue
            if after is not None and ts<=after:continue
            return ts
    return None

def online(d):
    x=api('GET','/api/v1/device/online/status/'+d,tenant);return x.get('is_online')==1 and x.get('device_status')==1

def discover(voucher):
    r=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10});hits=[d for d in r.get('list',[]) if parse_cfg(d['protocol_config']).get('remote_id')=='aabbccddeeff/relay:0'];assert len(hits)==1;return hits[0]

def submit(d,want):
    r=api('POST','/api/v1/command/datas/pub',tenant,{'device_id':d,'identify':'set_power','value':json.dumps({'value':want},separators=(',',':')),'ack_timeout_seconds':30});assert r.get('status')=='accepted' and r.get('message_id');return r['message_id']
def terminal(d,message,success):
    def check():
        r=api('GET','/api/v1/command/datas/status/'+message,tenant);assert r.get('message_id')==message and r.get('device_id')==d
        status=r.get('status');good={'device_reported_success'};deny={'device_reported_failure','failed','expired','fenced'}
        if status in good|deny|{'unknown'}:
            if status not in (good if success else deny):
                print('FAIL_GATE command terminal status',status,flush=True);raise AssertionError('unexpected terminal status')
            return status
        return None
    return wait('native command receipt',check,100)

if sys.argv[1]=='old':
    zero();entry=catalog_entry('1.0.1');assert not entry.get('installation')
    row=api('POST','/api/v1/plugin/installs',admin,{'plugin_id':'shelly-local','config':{'SHELLY_ALLOWED_CIDRS':CIDR}},headers={'Idempotency-Key':'tp819-p045-existing-old'})
    iid=row['id']; r=wait('official-old install',lambda:install_view(iid,'1.0.1'),240)
    old_cid=running(OLD);sid=service_id();zero()
    v=json.dumps({'base_url':'http://172.31.219.240:18081','username':'admin','password':'lab-shelly-password','interval_seconds':10,'timeout_seconds':8},separators=(',',':'))
    aid=api('POST','/api/v1/service/access',tenant,{'name':'TP819-P045-EXISTING-RELAY','service_plugin_id':sid,'voucher':v},headers={'Idempotency-Key':'tp819-p045-existing-one'})['id']
    device=discover(v);proto=parse_cfg(device['protocol_config']);assert set(proto)=={'remote_id','device_number'} and not proto.get('control_enabled')
    t=api('POST','/api/v1/device/template',tenant,{'name':'TP819-P045-EXISTING-RELAY','description':'Synthetic monitoring-only old installed version'})
    if isinstance(t,dict) and t.get('id'):tid=t['id']
    else:
        rows=api('GET','/api/v1/device/template',tenant,query={'name':'TP819-P045-EXISTING-RELAY','page':1,'page_size':10});hits=[d for d in rows['list'] if d.get('name')=='TP819-P045-EXISTING-RELAY'];assert len(hits)==1;tid=hits[0]['id']
    for k,unit in [('output',''),('active_power','W'),('energy_abs','kWh')]:api('POST','/api/v1/device/model/telemetry',tenant,{'data_identifier':k,'data_name':k,'unit':unit,'data_type':'Number','read_write_flag':'R','description':'','device_template_id':tid})
    cfg=api('POST','/api/v1/device_config',tenant,{'name':'TP819-EXISTING-RELAY-config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':tid})['id']
    out=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':aid,'device_list':[{'device_name':'TP819-P045-EXISTING-RELAY','device_number':device['device_number'],'device_config_id':cfg,'protocol_config':json.dumps(proto)}]})
    if isinstance(out,list) and len(out)==1:d=out[0]['id']
    else:
        rows=api('GET','/api/v1/device/list',tenant,query={'name':'TP819-P045-EXISTING-RELAY','page':1,'page_size':10});hits=[d for d in rows['list'] if d.get('name')=='TP819-P045-EXISTING-RELAY'];assert len(hits)==1;d=hits[0]['id']
    ident=identity(d);assert ident['protocol_config']==proto and ident['device_config_id']==cfg and ident['service_access_id']==aid
    save_private(STATE,{'install':iid,'generation':r['generation'],'config':r['config'],'old_container_id':old_cid,'service':sid,'device':d,'template':tid,'identity':ident,'voucher':v})
    zero()
    print('PASS existing old image and same service ID',flush=True)
elif sys.argv[1]=='baseline':
    st=read_private(STATE);d=st['device'];ts=wait('old current',lambda:current(d,True));hist=wait('old history',lambda:history(d,True));wait('old online',lambda:online(d));assert identity(d)==st['identity'];assert service_id()==st['service'];zero();st['baseline_current']=ts;st['baseline_history']=hist;save_private(STATE,st)
    print('PASS existing old binding/current/history/online with zero writes',flush=True)
elif sys.argv[1]=='upgrade':
    st=read_private(STATE);d=st['device'];iid=st['install'];zero()
    wait('candidate catalog 1.0.2',lambda:catalog_entry('1.0.2'),40)
    # Catalog visibility alone must not silently change an existing installation version/generation.
    before=api('GET','/api/v1/plugin/installs/'+iid,admin)
    assert before.get('version')=='1.0.1' and before.get('generation')==st['generation'] and before.get('id')==iid
    assert identity(d)==st['identity'] and service_id()==st['service'];zero();print('PASS existing new catalog alone does not auto-upgrade',flush=True)
    # Explicit normal stock configuration reapply. POST identical config is a no-op.
    r=api('PUT','/api/v1/plugin/installs/'+iid+'/config',admin,{'config':st['config']});assert r.get('id')==iid and r.get('version')=='1.0.2'
    r=wait('explicit reapply enabled',lambda:install_view(iid,'1.0.2'),240)
    new_cid=running(NEW);assert r['generation']>st['generation'] and r['config']==st['config'] and new_cid!=st['old_container_id']
    assert identity(d)==st['identity'] and service_id()==st['service'];zero()
    print('PASS existing explicit same config reapply exact new image same install/service/device/config/credentials',flush=True)
    # Normal stock scope sync, no database edit or manual registration.
    subprocess.run(['python3','tools/scope_sync.py','once','--stack-dir',str(ROOT)],check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=45)
    newts=wait('new current',lambda:(v if (v:=current(d,True)) and v>st['baseline_current'] else None));wait('retained old history',lambda:history(d,True,exact_ts=st['baseline_history']));wait('new history',lambda:history(d,True,after=st['baseline_current']));wait('new online',lambda:online(d));assert identity(d)==st['identity'];zero()
    print('PASS existing fresh monitor and prior history preserved zero unsolicited writes',flush=True)
    # Only now add control model and explicit per-asset opt-in; no write before this.
    params=json.dumps([{'data_identifier':'value','data_name':'Power','param_type':'Boolean','data_type':'Boolean'}])
    api('POST','/api/v1/device/model/commands',tenant,{'device_template_id':st['template'],'data_name':'Set power','data_identifier':'set_power','params':params,'description':'Synthetic opt-in explicit command'})
    conf={**st['identity']['protocol_config'],'control_enabled':True};api('PUT','/api/v1/device',tenant,{'id':d,'protocol_config':json.dumps(conf,separators=(',',':'))});assert identity(d)['protocol_config']==conf
    def subscribed():
        # Fixed non-secret runtime diagnostic only, real MQTT SUBACK readiness.
        proc=subprocess.run(['docker','logs',new_cid],stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,timeout=15)
        return proc.returncode==0 and 'control scoped subscription granted' in proc.stdout
    wait('explicit opt-in real subscription',subscribed,150);zero()
    message=submit(d,False);terminal(d,message,True);assert observe()=={'output':False,'writes':1}
    wait('fresh off current',lambda:(v if (v:=current(d,False)) and v>newts else None));wait('fresh off history',lambda:history(d,False,after=newts));print('PASS existing fresh authorized native command independent fixture and actual fresh current/history',flush=True)
    conf['control_enabled']=False;api('PUT','/api/v1/device',tenant,{'id':d,'protocol_config':json.dumps(conf,separators=(',',':'))});assert identity(d)['protocol_config']==conf
    try:denied=submit(d,True)
    except RuntimeError as exc:assert 'HTTP ' in str(exc) or 'returned code ' in str(exc)
    else:terminal(d,denied,False)
    assert observe()=={'output':False,'writes':1};print('PASS existing revoked per-device command denied no extra writes',flush=True)
    api('DELETE','/api/v1/device/'+d,tenant);wait('existing device unbind',lambda:not discover(st['voucher']).get('is_bind',False),90)
    api('DELETE','/api/v1/plugin/installs/'+iid,admin);wait('local plugin uninstall',lambda:api('GET','/api/v1/plugin/installs/'+iid,admin).get('state')=='uninstalled',120)
    assert observe()=={'output':False,'writes':1};print('PASS existing old binding unbound and local plugin uninstall complete',flush=True)
else:raise ValueError('unknown phase')
