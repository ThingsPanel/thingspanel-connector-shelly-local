import unittest
from temperature_access_gates import persist_access, missing_access_denied, wrong_digest_denied

class FakeTenant:
    def __init__(self): self.rows={}; self.counts=dict(reads=0,writes=0,challenges=0,rejected=0); self.forward=True
    def api(self,method,path,tenant,body=None,headers=None,query=None):
        assert tenant=='test-tenant'
        if (method,path)==('POST','/api/v1/service/access'):
            aid=f'id-{len(self.rows)}';self.rows[aid]={'id':aid,**body};return {'id':aid}
        if (method,path)==('GET','/api/v1/service/access/list'):
            return {'list':list(self.rows.values())}
        raise AssertionError('unexpected path')
    def query(self,v):
        if not any(row['voucher']==v for row in self.rows.values()) or not self.forward: raise RuntimeError('denied')
        self.counts['challenges']+=1;self.counts['rejected']+=1
        raise RuntimeError('denied by fixture')
    def observe(self): return dict(self.counts)

def refusal(fn):
    try:fn()
    except RuntimeError:return
    raise AssertionError('not denied')

class TestAccessGates(unittest.TestCase):
    def test_missing_vs_upstream(self):
        f=FakeTenant();v='synthetic-private-voucher'
        missing_access_denied(refusal,lambda:f.query(v),f.observe)
        with self.assertRaises(AssertionError):wrong_digest_denied(refusal,lambda:f.query(v),f.observe)
        persist_access(f.api,'test-tenant','p045','bad','key',v)
        wrong_digest_denied(refusal,lambda:f.query(v),f.observe)
        with self.assertRaises(AssertionError):missing_access_denied(refusal,lambda:f.query(v),f.observe)
    def test_persisted_but_not_forwarded_not_digest_proof(self):
        f=FakeTenant();v='synthetic-private-voucher';persist_access(f.api,'test-tenant','p045','bad','key',v);f.forward=False
        with self.assertRaises(AssertionError):wrong_digest_denied(refusal,lambda:f.query(v),f.observe)
    def test_readback_mismatch_denied(self):
        f=FakeTenant()
        def bad_api(*args,**kwargs):
            res=f.api(*args,**kwargs)
            if args[0]=='GET':res['list'][0]['voucher']='other'
            return res
        with self.assertRaises(AssertionError):persist_access(bad_api,'test-tenant','p045','bad','key','expected')

if __name__=='__main__':unittest.main()
