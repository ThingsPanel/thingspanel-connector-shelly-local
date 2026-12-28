import unittest
from temperature_command_gates import deny_sensor_command

DEV='aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa';MID='bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb'
class Fake:
    def __init__(self,receipts=(),err=None,mutation=False):self.receipts=list(receipts);self.err=err;self.mutation=mutation;self.now=0;self.posts=0;self.polls=0
    def clock(self):return self.now
    def sleep(self,s):self.now+=s
    def observe(self):return {'plus1':0,'plus1pm':int(self.mutation and self.polls>0),'plus2pm':0}
    def api(self,method,path,tenant,body=None):
        assert tenant=='synthetic-token'
        if method=='POST':
            assert path=='/api/v1/command/datas/pub' and body=={'device_id':DEV,'identify':'set_power','value':'{"value":true}','ack_timeout_seconds':30};self.posts+=1
            if self.err:raise RuntimeError(self.err)
            return {'status':'accepted','message_id':MID}
        assert method=='GET' and path=='/api/v1/command/datas/status/'+MID
        self.polls+=1;return self.receipts.pop(0) if self.receipts else row('broker_acknowledged')
    def run(self):return deny_sensor_command(self.api,'synthetic-token',DEV,self.observe,clock=self.clock,sleep=self.sleep,limit=8)

def row(status,error=None,**other):return {'status':status,'error_message':error,'message_id':MID,'device_id':DEV,**other}
class TestTemperatureCommandGate(unittest.TestCase):
    def test_explicit_immediate_only(self):
        f=Fake(err='POST /api/v1/command/datas/pub: returned code 201001');self.assertEqual(f.run(),('immediate','permission_denied'));self.assertEqual(f.posts,1)
        with self.assertRaises(AssertionError):Fake(err='POST /api/v1/command/datas/pub: HTTP 500, code 100000').run()
    def test_real_terminal_negative_states(self):
        for state,reason,category in [('failed','device acknowledgement timed out','device_ack_timeout'),('expired',None,'accepted_expired'),('fenced','command configuration changed before dispatch','config_changed'),('device_reported_failure',None,'device_explicit_rejection')]:
            f=Fake([row('accepted'),row('broker_acknowledged'),row(state,reason)]);self.assertEqual(f.run(),(state,category));self.assertEqual(f.posts,1)
    def test_success_unknown_timeout_and_mismatch_rejected(self):
        for rows in ([row('device_reported_success')],[row('unknown')],[row('failed','unexpected')],[row('timeout')],[],[{**row('failed','device acknowledgement timed out'),'device_id':'wrong'}],[{**row('failed','device acknowledgement timed out'),'message_id':'wrong'}]):
            with self.subTest(rows=rows):
                f=Fake(rows);self.assertRaises(AssertionError,f.run);self.assertEqual(f.posts,1)
    def test_mutation_rejected_even_with_explicit_failure(self):
        f=Fake([row('failed','device acknowledgement timed out')],mutation=True);self.assertRaises(AssertionError,f.run);self.assertEqual(f.posts,1)
if __name__=='__main__':unittest.main()
