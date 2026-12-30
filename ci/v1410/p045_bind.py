#!/usr/bin/env python3
from lab_api import *
import pathlib
admin,tenant=init()
catalog=api('GET','/api/v1/plugin/catalog',admin)
installation=next(e['installation'] for e in catalog if e['id']=='shelly-local')
if installation['state']!='enabled':raise RuntimeError('Plugin is not enabled; do not create bindings')
plugin=api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'shelly-local'})
print('Service plugin info keys',list(plugin) if isinstance(plugin,dict) else type(plugin).__name__)
plugin_id=plugin.get('id') if isinstance(plugin,dict) else None
if not plugin_id:raise RuntimeError('No installed service-plugin ID')
form=api('GET','/api/v1/service/access/voucher/form',tenant,query={'service_plugin_id':plugin_id})
assert 'base_url' in json.dumps(form) and 'password' in json.dumps(form), 'actual platform voucher form missing required fields'
print('Platform service plugin registry & voucher form OK')
control_profiles={'gen1pm','switch','multi'}
command_profiles=control_profiles|{'multi0'}
input_profiles={'gen1i3','plusi4','plusi4dc','i4g3'}
root=pathlib.Path(__file__).resolve().parent
statefile='p045-bound-ids.json'
try: state=read_private(statefile)
except FileNotFoundError: state={}
def persist(task,values):
    state.setdefault(task,{}).update(values);save_private(statefile,state)
profiles={
  'gen1i3':(18091,'input:0',3,{'input_state':0,'input_event_count':10}),
  'plusi4':(18092,'input:0',4,{'input_enabled':True,'input_mode_button':True}),
  'plusi4dc':(18093,'input:0',4,{'input_enabled':False,'input_mode_button':True}),
  'i4g3':(18094,'input:3',4,{'input_state':1,'input_enabled':True,'input_mode_button':False}),
  'gen1pm':(18081,'relay:0',1,{'output':1,'active_power':0,'energy_abs':1}),
  'gen1em':(18082,'emeter:0',2,{'active_power':-80,'energy_import':1.234,'energy_returned':.5,'voltage':231}),
  'switch':(18083,'switch:0',1,{'output':1,'active_power':0,'energy_abs':1,'energy_returned':.25,'voltage':230,'current':1.2}),
  'pm1':(18084,'pm1:0',1,{'active_power':-50,'energy_abs':1,'energy_returned':.25,'voltage':230,'current':1.2}),
  'em1':(18085,'em1:0',1,{'active_power':-320,'energy_import':1.25,'energy_returned':.35,'voltage':235}),
  'em':(18086,'em:0',1,{'active_power':80,'a_active_power':-120,'b_active_power':100,'c_active_power':100,'a_energy_import':1,'a_energy_returned':2,'b_energy_import':3,'b_energy_returned':4,'c_energy_import':5,'c_energy_returned':6}),
  'multi':(18088,'switch:3',4,{'output':1,'active_power':3,'energy_abs':1,'energy_returned':.25,'voltage':230,'current':1.2}),
  'multi0':(18088,'switch:0',4,{'output':1,'active_power':0,'energy_abs':1,'energy_returned':.25,'voltage':230,'current':1.2}),
}
def unit(key):
    if key in ('output','input_state','input_event_count','input_enabled','input_mode_button'): return ''
    if key.endswith('active_power'): return 'W'
    if 'energy' in key: return 'kWh'
    if key.endswith('voltage'): return 'V'
    if key.endswith('current'): return 'A'
    raise AssertionError('unknown model field')
for task,(port,component,count,expected) in profiles.items():
    profile_name=task
    cfg={'base_url':f'http://172.31.219.240:{port}','username':'admin','password':'lab-shelly-password','interval_seconds':10,'timeout_seconds':8}
    voucher=json.dumps(cfg,separators=(',',':'))
    persist(task,{'voucher':voucher})  # private runner-only state; never logged/uploaded
    current=state.get(task,{})
    if task=='multi0':
        # The two devices are distinct components of the exact same authorized
        # physical fixture and service access, not artificial separate origin.
        assert state['multi']['voucher']==voucher and state['multi']['access_id']
        persist(task,{'access_id':state['multi']['access_id']})
    elif not current.get('access_id'):
        a=api('POST','/api/v1/service/access',tenant,{'name':'TP819-LAB-'+task,'service_plugin_id':plugin_id,'voucher':voucher},headers={'Idempotency-Key':'tp819-lab-p045-'+task+'-access'})
        persist(task,{'access_id':a['id']});print(task,'Created tenant service access',a['id'])
    current=state[task]
    discovered=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10})
    records=discovered.get('list',[]) if isinstance(discovered,dict) else []
    assert len(records)==count,(task,'actual device discovery count mismatch')
    expected_remote={'gen1i3':'aabbccddee01','plusi4':'aabbccddee02','plusi4dc':'aabbccddee03','i4g3':'aabbccddee04','multi':'aabbccddee40','multi0':'aabbccddee40'}.get(task,'aabbccddeeff')+'/'+component
    hits=[r for r in records if json.loads(r['protocol_config']).get('remote_id')==expected_remote]
    assert len(hits)==1 and len(set(r.get('device_number') for r in records))==count
    device=hits[0]
    identity=json.loads(device['protocol_config'])
    assert device.get('device_number') and identity.get('device_number')==device['device_number']
    assert set(identity)=={'device_number','remote_id'} and 'lab-shelly-password' not in device['protocol_config']
    print(task,'Actual platform discovered external ID',device['device_number'],'remote ID',json.loads(device['protocol_config']).get('remote_id'))
    if not current.get('template_id'):
        t=api('POST','/api/v1/device/template',tenant,{'name':'TP819-LAB-'+task+'-'+profile_name,'description':'Synthetic lab fixture; no real equipment; explicit opt-in required for control'})
        if isinstance(t,dict) and t.get('id'):tid=t['id']
        else:
            items=api('GET','/api/v1/device/template',tenant,query={'name':'TP819-LAB-'+task+'-'+profile_name,'page':1,'page_size':10})
            hits=[x for x in items['list'] if x.get('name')=='TP819-LAB-'+task+'-'+profile_name]
            assert len(hits)==1
            tid=hits[0]['id']
        persist(task,{'template_id':tid})
        for key in expected:
            field={'data_identifier':key,'data_name':key,'unit':unit(key),'data_type':'Boolean' if isinstance(expected[key],bool) else 'Number','read_write_flag':'R','description':''}
            api('POST','/api/v1/device/model/telemetry',tenant,{**field,'device_template_id':tid})
        if task in input_profiles:
            names=('single_push','double_push','triple_push','long_push','short_long_push','long_short_push') if task=='gen1i3' else ('btn_down','btn_up','single_push','double_push','triple_push','long_push')
            definitions=[('channel','Number'),('observed_at','String')]
            definitions+= [('counter','Number'),('event_code','String'),('unobserved_before','Number')] if task=='gen1i3' else [('source_timestamp','Number')]
            for name in names:
                params=json.dumps([{'data_identifier':k,'data_name':k,'param_type':typ,'data_type':typ} for k,typ in definitions],separators=(',',':'))
                api('POST','/api/v1/device/model/events',tenant,{'device_template_id':tid,'data_name':'Input '+name,'data_identifier':'input_'+name,'params':params,'description':'Actual synthetic device observation; not command'})
            entries=api('GET','/api/v1/device/model/events',tenant,query={'device_template_id':tid,'page':1,'page_size':50})
            records=entries.get('list',[]) if isinstance(entries,dict) else entries
            assert {r['data_identifier'] for r in records}=={'input_'+name for name in names}
            print('PASS',task,'actual tenant model event definitions',flush=True)
        if task in command_profiles:
            params=json.dumps([{'data_identifier':'value','data_name':'Power','param_type':'Boolean','data_type':'Boolean'}],separators=(',',':'))
            api('POST','/api/v1/device/model/commands',tenant,{'device_template_id':tid,'data_name':'Set power','data_identifier':'set_power','params':params,'description':'Synthetic authorized switch fixture only'})
        print(task,'Created actual Thing Model with',len(expected),'observation fields',tid)
    current=state[task]
    if not current.get('config_id'):
        new=api('POST','/api/v1/device_config',tenant,{'name':'TP819-LAB-'+task+'-config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':current['template_id']})
        assert isinstance(new,dict) and new.get('id'),'config create did not give ID'
        persist(task,{'config_id':new['id']});print(task,'Created device template/config',new['id'])
    current=state[task]
    if not current.get('device_id'):
        binding_protocol=dict(identity)
        if task in command_profiles:binding_protocol['control_enabled']=task in control_profiles
        if task in input_profiles:binding_protocol['input_events_enabled']=False
        result=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':current['access_id'],'device_list':[{'device_name':'TP819-LAB-'+task,'device_number':device['device_number'],'device_config_id':current['config_id'],'protocol_config':json.dumps(binding_protocol,separators=(',',':'))}]})
        # API returns device rows; save only IDs, never vouchers.
        if isinstance(result,list) and len(result)==1:d=result[0]
        else:
            rows=api('GET','/api/v1/device/list',tenant,query={'name':'TP819-LAB-'+task,'page':1,'page_size':10})
            hits=[r for r in rows['list'] if r.get('name')=='TP819-LAB-'+task]
            assert len(hits)==1
            d=hits[0]
        assert d.get('id')
        detail=api('GET','/api/v1/device/detail/'+d['id'],tenant)
        assert detail.get('device_number')!=device['device_number'], 'must use actual platform number distinct from discovery'
        assert detail.get('device_number') and json.loads(detail['protocol_config'])==binding_protocol
        persist(task,{'device_id':d['id'],'device_number':device['device_number'],'actual_device_number':detail['device_number'],'protocol':binding_protocol,'expected':expected});print(task,'Actual platform bound device',d['id'])
assert state['multi']['access_id']==state['multi0']['access_id']
assert state['multi']['actual_device_number']!=state['multi0']['actual_device_number']
assert state['multi']['protocol']['remote_id']=='aabbccddee40/switch:3'
assert state['multi0']['protocol']['remote_id']=='aabbccddee40/switch:0'
print('BIND COMPLETE')
