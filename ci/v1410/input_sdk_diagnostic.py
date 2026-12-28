"""Only fixed classification labels and exact boolean results for isolated SDK reads."""
import re

FIELDS=('sdk_list','one_binding','device_identity','active','credential_present',
        'origin_match','protocol_identity','optin_expected')
LABELS=('gen1i3-optout','gen1i3-optin','plusi4-optout','plusi4-optin')
EXIT_STATUS={10:'runtime-env-unavailable',11:'runtime-identity-unavailable',
             12:'http-read-unavailable',13:'response-size-invalid',14:'parser-rejected'}


def classify_result(label,returncode,stdout):
    """Unreadable output is NOT a negative entitlement result; never echo raw output."""
    assert label in LABELS
    if returncode!=0:
        return EXIT_STATUS.get(returncode,'exec-unavailable'),None
    try:
        got=stdout.decode('ascii').strip()
    except (AttributeError,UnicodeDecodeError):
        return 'malformed-filter-output',None
    pattern='DIAG input-sdk '+label+' '+' '.join(k+r'=(?:true|false)' for k in FIELDS)
    if re.fullmatch(pattern,got) is None:
        return 'malformed-filter-output',None
    return 'parsed',got
