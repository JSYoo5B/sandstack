# HTTP date source vectors

`source_vectors.json` was generated independently by compiling and executing
the exact public CPython **v3.14.10** `_parsedate_tz` and
`parsedate_to_datetime` function ASTs and oslo.utils **10.3.0** `normalize_time`.
The CPython function ASTs were verified identical to the installed CPython
3.14.10 functions. The public annotated tag object is
`9b739d95093ad87304a1db8a38745a0d2bbd8fb1`.

- [CPython date grammar](https://github.com/python/cpython/blob/v3.14.10/Lib/email/_parseaddr.py),
  Git blob `e311948cb09a7d6ff32098ced1e420edb0047a3b`.
- [CPython datetime construction](https://github.com/python/cpython/blob/v3.14.10/Lib/email/utils.py),
  Git blob `07249ddf91a07818d7096015d14a7a458ceededf`.
- [UTC normalization](https://github.com/openstack/oslo.utils/blob/10.3.0/oslo_utils/timeutils.py),
  Git blob `f05fc633813d918a3853988eb06320a133a4353a`.

The 300 ordinary cases cover RFC1123, RFC850, ctime, optional and ignored
weekdays, field swapping, full month names, colon/dot clocks, invalid fractional
seconds, two-digit years, known and unknown zones, numeric timezone conversion,
Unicode integer components, whitespace, case mappings, and UTC overflow.
Every Unicode 16 non-decimal Digit character is covered in the special
year-prefix branch. Six additional compressed cases cover CPython's default
4300-digit integer conversion limit. Oversized zone text becomes an unknown
zone when int conversion fails; a shorter enormous integer instead produces an
invalid timezone. The default limit is part of this profile.

The private non-decimal Digit table derives from the Unicode 16
[UnicodeData.txt](https://www.unicode.org/Public/16.0.0/ucd/UnicodeData.txt)
Digit fields. Its attribution and permission notice are in the shared
[Unicode License V3](../../integers/UNICODE-LICENSE.txt).

The parser is derived from Python Software Foundation source; the complete
[CPython license](../PSF-LICENSE.txt) accompanies it. Timestamp TTL enforcement
is an application responsibility; recorded TTL-overflow fields are provenance
for that separate stage.
