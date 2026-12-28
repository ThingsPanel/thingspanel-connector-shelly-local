"""Pure harness identifier tests (no platform or database I/O)."""
import unittest
from input_event_scope import scoped_device_id, scoped_tenant_id


class ScopeTests(unittest.TestCase):
    def test_pinned_ce_generated_tenant(self):
        self.assertEqual(scoped_tenant_id('abcdef12'), 'abcdef12')
        for bad in ('abcdef12-1234-1234-1234-abcdefabcdef', 'ABCDEF12', '1234567',
                    '123456789', "1234';--", ' 12345678', '12345678\n', None, 12345678):
            with self.subTest(bad=bad), self.assertRaises(AssertionError):
                scoped_tenant_id(bad)

    def test_pinned_device_uuid(self):
        self.assertEqual(scoped_device_id('abcdef12-1234-1234-1234-abcdefabcdef'),
                         'abcdef12-1234-1234-1234-abcdefabcdef')
        for bad in ('abcdef12', 'not-a-device', 'abcdef12-1234-1234-1234-abcdefabcdeF',
                    'abcdef12-1234-1234-1234-abcdefabcdef\n', None):
            with self.subTest(bad=bad), self.assertRaises(AssertionError):
                scoped_device_id(bad)


if __name__ == '__main__':
    unittest.main()
