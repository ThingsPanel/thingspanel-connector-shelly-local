"""Pure multi-access SDK list diagnostics; only fixed booleans may leave fixture."""
import json
import pathlib
import subprocess
import unittest

SCRIPT=pathlib.Path(__file__).with_name('input_sdk_filter.awk')
FIELDS=('sdk_list','one_binding','device_identity','active','credential_present','origin_match','protocol_identity','optin_expected')
DID='aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa'
TENANT='abcdef12'
BASE='http://172.31.219.240:18091'
REMOTE='aabbccddee01/input:0'

def row():
    return {'id':DID,'device_number':'actual-number','tenant_id':TENANT,'device_config_id':'config-a','service_access_id':'access-a','is_enabled':'enabled','activate_flag':'active','voucher':json.dumps({'username':'secret-fixture-bearer'}),'protocol_config':json.dumps({'remote_id':REMOTE,'device_number':'ext-number','input_events_enabled':True})}

def access(devices):
    return {'voucher':json.dumps({'base_url':BASE,'username':'admin','password':'secret-fixture-password'}),'devices':devices}

def inspect(devices, expect=True):
    obj={'code':200,'data':[access([{'id':'other-device'}]),access(devices),access([{'id':'another-device'}])]}
    values={'label':'gen1i3-optin','did':DID,'number':'actual-number','tenant':TENANT,'cfg':'config-a','access':'access-a','remote':REMOTE,'discovery':'ext-number','expect':'true' if expect else 'false','expected_origin':BASE}
    args=['awk']
    for k,v in values.items():args.extend(['-v',k+'='+v])
    args.extend(['-f',str(SCRIPT)])
    r=subprocess.run(args,input=json.dumps(obj),capture_output=True,text=True,check=True)
    prefix='DIAG input-sdk gen1i3-optin '
    assert r.stdout.startswith(prefix) and not r.stderr
    assert all(secret not in r.stdout for secret in ('secret-fixture',DID,TENANT,BASE,REMOTE,'ext-number'))
    out=dict(x.split('=') for x in r.stdout[len(prefix):].split())
    assert set(out)==set(FIELDS) and set(out.values())<={'true','false'}
    return out

class TestSDKFilter(unittest.TestCase):
    def test_exact_target_in_many_accesses(self):
        self.assertEqual(inspect([row()]),dict.fromkeys(FIELDS,'true'))

    def test_duplicate_and_wrong_target_fail(self):
        self.assertEqual(inspect([row(),row()])['one_binding'],'false')
        r=row();r['tenant_id']='aaaaaaaa'
        self.assertEqual(inspect([r])['device_identity'],'false')
        r=row();r['is_enabled']='disabled'
        self.assertEqual(inspect([r])['active'],'false')
        self.assertEqual(inspect([row()],False)['optin_expected'],'false')
        r=row();r['protocol_config']=json.dumps({'remote_id':REMOTE,'device_number':'ext-number','input_events_enabled':False})
        self.assertEqual(inspect([r],False),dict.fromkeys(FIELDS,'true'))

if __name__=='__main__':unittest.main()
