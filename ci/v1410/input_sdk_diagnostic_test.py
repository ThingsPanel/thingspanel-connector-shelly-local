import ast,json,os,pathlib,subprocess,unittest
from input_sdk_filter_test import row,access,DID,TENANT,BASE,REMOTE

from input_sdk_diagnostic import classify_result,FIELDS


class TestSDKDiagnostic(unittest.TestCase):
    label='gen1i3-optin'

    def line(self,values):
        return ('DIAG input-sdk '+self.label+' '+' '.join(k+'='+v for k,v in zip(FIELDS,values))).encode()

    def test_actual_flags_remain_distinct(self):
        for values in (['true']*8,['false']*8,['true']*7+['false']):
            expected=self.line(values)
            self.assertEqual(classify_result(self.label,0,expected),('parsed',expected.decode()))

    def test_failure_classifications_cannot_fake_flags(self):
        for rc,status in ((10,'runtime-env-unavailable'),(11,'runtime-identity-unavailable'),
                          (12,'http-read-unavailable'),(13,'response-size-invalid'),
                          (14,'parser-rejected'),(1,'exec-unavailable')):
            self.assertEqual(classify_result(self.label,rc,self.line(['true']*8)),(status,None))

    def test_malformed_or_secret_output_not_returned(self):
        for secret in (b'',b'secret-fixture-token',b'\xff',self.line(['true']*8)+b'\nsecret'):
            self.assertEqual(classify_result(self.label,0,secret),('malformed-filter-output',None))


class TestShellFixture(unittest.TestCase):
    """Actual shell snippet, isolated fake HTTP transport function; no network."""
    def run_fixture(self,scenario,env_changes=None):
        root=pathlib.Path(__file__).parent
        tree=ast.parse((root/'input_event_readback.py').read_text())
        fn=next(n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name=='sdk_flags')
        node=next(n for n in fn.body if isinstance(n,ast.Assign) and any(isinstance(k,ast.Name) and k.id=='shell' for k in n.targets))
        shell=ast.literal_eval(node.value)
        # Explicit local pure test transport; production snippet remains real wget.
        prefix='wget() {\n          case "$SDK_TEST" in\n            transport) return 7 ;;\n            parser) printf \'%s\' \'malformed pure fixture\' ;;\n            empty) return 0 ;;\n            oversize) awk \'BEGIN{for(i=0;i<1048577;i++)printf "x"}\' ;;\n            *) printf \'%s\' "$SDK_RESPONSE" ;;\n          esac\n        }\n        '
        env={**os.environ,'THINGSPANEL_BACKEND_URL':'http://backend:9999',
             'SERVICE_SYNC_INTERVAL':'10s','TP_PLUGIN_RUNTIME_TOKEN':'secret-fixture-bearer',
             'SDK_TEST':scenario,'SDK_RESPONSE':json.dumps({'code':200,'data':[access([row()])]})}
        env.pop('TP_PLUGIN_RUNTIME_TOKEN_FILE',None)
        if env_changes:env.update(env_changes)
        args=['bash','-c',prefix+shell,'diagnostic',(root/'input_sdk_filter.awk').read_text(),
              'gen1i3-optin',DID,'actual-number',TENANT,'config-a','access-a',REMOTE,'ext-number','true',BASE]
        r=subprocess.run(args,env=env,stdout=subprocess.PIPE,stderr=subprocess.PIPE,timeout=5)
        for secret in (b'secret-fixture',DID.encode(),TENANT.encode(),BASE.encode(),REMOTE.encode()):
            self.assertNotIn(secret,r.stdout)
        return classify_result('gen1i3-optin',r.returncode,r.stdout)

    def test_read_success_and_distinct_transport_parser_categories(self):
        status,line=self.run_fixture('ok')
        self.assertEqual(status,'parsed')
        self.assertEqual(line.count('=true'),8)
        self.assertEqual(self.run_fixture('transport'),('http-read-unavailable',None))
        self.assertEqual(self.run_fixture('parser'),('parser-rejected',None))
        self.assertEqual(self.run_fixture('empty'),('response-size-invalid',None))
        self.assertIn(self.run_fixture('oversize'),(('response-size-invalid',None),('http-read-unavailable',None)))
        self.assertEqual(self.run_fixture('ok',{'SERVICE_SYNC_INTERVAL':'60s'}),('runtime-env-unavailable',None))
        self.assertEqual(self.run_fixture('ok',{'TP_PLUGIN_RUNTIME_TOKEN':''}),('runtime-identity-unavailable',None))


if __name__=='__main__':unittest.main()
