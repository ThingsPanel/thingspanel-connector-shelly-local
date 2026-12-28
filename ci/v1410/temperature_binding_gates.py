"""Actual stock batch + paged device + detail contract, test-only and nonsecret gates."""
import hashlib,json
from input_event_scope import scoped_tenant_id, scoped_device_id


def actual_number(tenant_id,access_id,external):
    return 'svc-'+hashlib.sha256((tenant_id+':'+access_id+':'+external).encode()).hexdigest()[:32]


def bind_exact_six(api,tenant,plugin,access,config,task,known,gate):
    # `known` is the six discovered rows from the actual tenant service list.
    assert set(known)==set(range(100,106))
    expected={}
    devices=[]
    for slot,row in known.items():
        protocol=json.loads(row['protocol_config'])
        assert set(protocol)=={'remote_id','device_number'} and protocol['device_number']==row['device_number']
        name=f'TP819-LAB-T220-{task}-{slot}'
        expected[slot]={'name':name,'protocol':protocol}
        devices.append({'device_name':name,'device_number':row['device_number'],'device_config_id':config,'protocol_config':row['protocol_config']})
    # Authenticate the exact owner using normal tenant-scoped access list.
    def owner():
        got=api('GET','/api/v1/service/access/list',tenant,query={'service_plugin_id':plugin,'page':1,'page_size':100})
        hits=[row for row in got['list'] if row.get('id')==access]
        assert len(hits)==1 and hits[0].get('service_plugin_id')==plugin
        return scoped_tenant_id(hits[0]['tenant_id'])
    owner_id=gate('access owner readback',owner)
    def create():
        rows=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':access,'device_list':devices})
        assert isinstance(rows,list) and len(rows)==6
        return rows
    created=gate('batch API returned six rows',create)
    def map_created():
        bound={}
        for row in created:
            dev=scoped_device_id(row['id']);pr=json.loads(row['protocol_config']);slot=int(pr['remote_id'].rsplit(':',1)[1])
            assert slot in expected and slot not in bound and pr==expected[slot]['protocol']
            number=actual_number(owner_id,access,pr['device_number'])
            assert row['name']==expected[slot]['name'] and row['device_number']==number and number!=pr['device_number']
            assert row['tenant_id']==owner_id and row['service_access_id']==access and row['device_config_id']==config
            assert row['activate_flag']=='active' and row['is_enabled']=='enabled'
            bound[slot]=dev
        assert set(bound)==set(expected) and len(set(bound.values()))==6
        return bound
    bound=gate('batch six unique exact identities',map_created)
    # Actual CE `/api/v1/device` page API, NOT `/api/v1/device/list` selector.
    def paged():
        page=api('GET','/api/v1/device',tenant,query={'service_access_id':access,'page':1,'page_size':100})
        assert isinstance(page,dict) and type(page.get('total')) is int and page['total']==6 and isinstance(page.get('list'),list) and len(page['list'])==6
        by_id={row['id']:row for row in page['list']}
        assert set(by_id)==set(bound.values())
        for slot,dev in bound.items():
            row=by_id[dev];e=expected[slot]
            assert row['name']==e['name'] and row['device_number']==actual_number(owner_id,access,e['protocol']['device_number']) and row['device_config_id']==config and row['activate_flag']=='active'
        return by_id
    gate('paged six exact access identities',paged)
    def detail():
        for slot,dev in bound.items():
            row=api('GET','/api/v1/device/detail/'+dev,tenant);e=expected[slot]
            assert row['id']==dev and row['name']==e['name'] and row['tenant_id']==owner_id and row['service_access_id']==access and row['device_config_id']==config
            assert row['device_number']==actual_number(owner_id,access,e['protocol']['device_number']) and json.loads(row['protocol_config'])==e['protocol']
            assert row['activate_flag']=='active' and row['is_enabled']=='enabled'
        return True
    gate('detail six exact identities',detail)
    return bound
