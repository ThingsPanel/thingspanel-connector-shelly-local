"""Exact identifier formats of fresh CE v1.4.9 stock synthetic tenant/device."""
import re


def scoped_tenant_id(value):
    # internal/service/sys_user.go:73: strings.Split(uuid.New(), "-")[0]
    # Native admin POST /api/v1/user creates a fresh 8-hex tenant identifier.
    # This lab only accepts that exact path/form; it does not assume a UUID.
    if not isinstance(value, str) or re.fullmatch(r'[0-9a-f]{8}', value) is None:
        raise AssertionError('unexpected fresh stock tenant identifier shape')
    return value


def scoped_device_id(value):
    if not isinstance(value, str) or re.fullmatch(
        r'[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}', value
    ) is None:
        raise AssertionError('unexpected stock device identifier shape')
    return value
