"""Native durable negative command receipt only; no hardware or synthetic ACK."""
import re,time
from input_event_scope import scoped_device_id
# Fixed categories derived from exact CE brokercommands state/dispatch/store.
PENDING={'accepted','dispatching','broker_acknowledged'}
NEGATIVE={
 ('failed','device acknowledgement timed out'):'device_ack_timeout',
 ('failed','caller or command configuration no longer authorized'):'dispatch_authorization_rejected',
 ('failed','brokercommands: request rejected'):'admission_rejected',
 ('expired','expired before dispatch'):'expired_before_dispatch',
 ('expired',''):'accepted_expired', # store marks un-dispatched expired intents terminal, no LastError
 ('fenced','route changed before dispatch'):'route_changed',
 ('fenced','brokercommands: command route is fenced'):'route_fenced',
 ('fenced','command configuration changed before dispatch'):'config_changed',
 ('fenced','command configuration changed after acceptance'):'config_changed',
 ('fenced','device ancestry changed before dispatch'):'ancestry_changed',
 ('fenced','brokercommands: request rejected'):'ancestry_rejected',
 ('device_reported_failure',''):'device_explicit_rejection', # explicit result=1 represented by terminal state
}


def immediate_reason(exc):
    # lab_api returns only fixed path/status/code, never private API body.
    s=str(exc)
    if not s.startswith('POST /api/v1/command/datas/pub: '):return None
    m=re.search(r'(?:returned code |, code )(100002|201001|201002)$',s)
    if m:return {'100002':'invalid_command','201001':'permission_denied','201002':'operation_denied'}[m[1]]
    if re.fullmatch(r'POST /api/v1/command/datas/pub: HTTP 403, code None',s):return 'http_forbidden'
    return None


def deny_sensor_command(api,tenant,device,observe_mutations,*,clock=time.monotonic,sleep=time.sleep,limit=90):
    scoped_device_id(device)
    before=observe_mutations();assert before and all(type(x) is int and x==0 for x in before.values()),'upstream mutation already detected'
    def unchanged():assert observe_mutations()==before,'unexpected upstream mutation attempt'
    # Exactly one real platform command attempt; never retry/ack/mutate.
    try:
        r=api('POST','/api/v1/command/datas/pub',tenant,{'device_id':device,'identify':'set_power','value':'{"value":true}','ack_timeout_seconds':30})
    except RuntimeError as e:
        reason=immediate_reason(e)
        assert reason is not None,'non-explicit submit rejection'
        unchanged();sleep(3);unchanged()
        return 'immediate',reason
    assert isinstance(r,dict) and r.get('status')=='accepted','unexpected command admission result'
    message=scoped_device_id(r.get('message_id'))
    deadline=clock()+limit
    while clock()<deadline:
        unchanged()
        receipt=api('GET','/api/v1/command/datas/status/'+message,tenant)
        assert isinstance(receipt,dict) and receipt.get('message_id')==message and receipt.get('device_id')==device,'receipt identity mismatch'
        state=receipt.get('status');reason=receipt.get('error_message') or ''
        if state not in PENDING:
            category=NEGATIVE.get((state,reason))
            assert category is not None,'non-explicit or successful sensor command outcome'
            unchanged();sleep(3);unchanged()
            return state,category
        sleep(2)
    raise AssertionError('no explicit terminal negative command receipt')
