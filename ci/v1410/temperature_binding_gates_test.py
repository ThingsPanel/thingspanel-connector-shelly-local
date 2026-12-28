import unittest,copy,hashlib,json
from temperature_binding_gates import bind_exact_six

class SyntheticTenantAPI:
    owner='aabbccdd'; access='aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa';config='bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb'
    def __init__(self):
        self.known={};self.rows=[];self.calls=[];self.gates=[];self.bad=None
        for slot in range(100,106):
            remote=f'aabbccddee05/temperature:{slot}'
            number='shelly-'+hashlib.sha256(('shelly-local\0'+remote).encode()).hexdigest()[:24]
            self.known[slot]={'device_number':number,'protocol_config':json.dumps({'remote_id':remote,'device_number':number})}
    def gate(self,name,fn):self.gates.append(name);return fn()
    def api(self,method,path,tenant,body=None,query=None):
        assert tenant=='synthetic-token';self.calls.append((method,path))
        if (method,path)==('GET','/api/v1/service/access/list'):
            assert query=={'service_plugin_id':'plugin','page':1,'page_size':100}
            return {'total':1,'list':[{'id':self.access,'tenant_id':self.owner,'service_plugin_id':'plugin'}]}
        if (method,path)==('POST','/api/v1/device/service/access/batch'):
            assert body['service_access_id']==self.access and len(body['device_list'])==6
            for i,v in enumerate(body['device_list']):
                external=v['device_number'];n='svc-'+hashlib.sha256(f'{self.owner}:{self.access}:{external}'.encode()).hexdigest()[:32]
                self.rows.append({'id':f'00000000-0000-0000-0000-{i:012x}','name':v['device_name'],'device_number':n,'tenant_id':self.owner,'service_access_id':self.access,'device_config_id':self.config,'protocol_config':v['protocol_config'],'activate_flag':'active','is_enabled':'enabled'})
            out=copy.deepcopy(self.rows)
            if self.bad=='batch-shape':return {'list':out}
            if self.bad=='batch-dupe':out[1]['id']=out[0]['id']
            if self.bad=='batch-protocol':out[0]['protocol_config']=out[1]['protocol_config']
            if self.bad=='batch-number':out[0]['device_number']=self.known[100]['device_number']
            return out
        if (method,path)==('GET','/api/v1/device'):
            assert query=={'service_access_id':self.access,'page':1,'page_size':100}
            rows=[{k:v for k,v in row.items() if k in ('id','name','device_number','device_config_id','activate_flag')} for row in self.rows]
            if self.bad=='page-other-id':rows[0]['id']='other'
            if self.bad=='page-short':rows.pop()
            return {'total':6,'list':rows}
        if (method,path)==('GET','/api/v1/device/list'):
            raise AssertionError('wrong selector route (array API)')
        if method=='GET' and path.startswith('/api/v1/device/detail/'):
            row=copy.deepcopy(next(r for r in self.rows if r['id']==path.rsplit('/',1)[1]))
            if self.bad=='detail-tenant':row['tenant_id']='ffffffff'
            if self.bad=='detail-access':row['service_access_id']='other'
            if self.bad=='detail-config':row['device_config_id']='other'
            if self.bad=='detail-input':row['protocol_config']='{}'
            return row
        raise AssertionError('unexpected call')
    def run(self):return bind_exact_six(self.api,'synthetic-token','plugin',self.access,self.config,'plus1',self.known,self.gate)

class TestTemperatureBindingGates(unittest.TestCase):
    def test_exact_all_six(self):
        f=SyntheticTenantAPI();r=f.run();self.assertEqual(set(r),set(range(100,106)));self.assertEqual(len(f.calls),9)
        self.assertEqual(f.gates,['access owner readback','batch API returned six rows','batch six unique exact identities','paged six exact access identities','detail six exact identities']);self.assertNotIn(('GET','/api/v1/device/list'),f.calls)
    def test_bad_shapes_ids_external_mapping_and_owner(self):
        for bad in ('batch-shape','batch-dupe','batch-protocol','batch-number','page-other-id','page-short','detail-tenant','detail-access','detail-config','detail-input'):
            with self.subTest(bad=bad):
                f=SyntheticTenantAPI();f.bad=bad
                with self.assertRaises(AssertionError):f.run()

if __name__=='__main__':unittest.main()
