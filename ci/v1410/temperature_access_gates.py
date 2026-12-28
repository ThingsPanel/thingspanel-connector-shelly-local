"""Test-only helpers: distinguish local CE lookup refusal from real upstream denial."""

def persist_access(api,tenant,plugin,name,key,voucher):
    r=api('POST','/api/v1/service/access',tenant,{'name':name,'service_plugin_id':plugin,'voucher':voucher},headers={'Idempotency-Key':key})
    assert isinstance(r,dict) and r.get('id'),'access create absent ID'
    aid=r['id']
    # Exact stock API lists only the current tenant and requested service plugin.
    # Compare within the process, never emit credential, access row or voucher.
    rr=api('GET','/api/v1/service/access/list',tenant,query={'service_plugin_id':plugin,'page':1,'page_size':100})
    assert isinstance(rr,dict) and isinstance(rr.get('list'),list),'access list unavailable'
    hits=[x for x in rr['list'] if x.get('id')==aid]
    assert len(hits)==1 and hits[0].get('name')==name and hits[0].get('service_plugin_id')==plugin and hits[0].get('voucher')==voucher,'access exact readback mismatch'
    return aid

def missing_access_denied(refuse,query,observe):
    before=observe()
    refuse(query)
    assert observe()==before,'unpersisted access unexpectedly reached fixture'

def wrong_digest_denied(refuse,query,observe):
    before=observe()
    refuse(query)
    after=observe()
    assert after['challenges']==before['challenges']+1 and after['rejected']==before['rejected']+1,'expected actual upstream Digest challenge and refused auth response'
    assert after['reads']==before['reads'] and after['writes']==before['writes'],'bad Digest yielded read or mutation'
