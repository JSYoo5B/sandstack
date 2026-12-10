# Python lowercase source profile

`Lower` follows CPython 3.14.10 `str.lower`, using Unicode 16.0.0 independently
of the Go toolchain. It applies UnicodeData simple lowercase mappings,
unconditional SpecialCasing mappings, and the language-independent Final_Sigma
condition. Locale-specific Turkish and Lithuanian conditions are not used by
Python's `str.lower`. U+0130 is the sole multi-character lowercase expansion.

The generated table contains 1,459 single-character mappings, 159 merged Cased
ranges, and 452 merged Case_Ignorable ranges. Final sigma skips Case_Ignorable
characters before testing Cased, including characters with both properties.

Versioned Unicode data and mirror Git blobs:

| Source | Unicode Consortium file | Mirror blob | SHA-256 |
| --- | --- | --- | --- |
| UnicodeData | [Unicode 16](https://www.unicode.org/Public/16.0.0/ucd/UnicodeData.txt) | `64258a37395359c2f8875fdf3432817c1c459c31` | `ff58e5823bd095166564a006e47d111130813dcf8bf234ef79fa51a870edb48f` |
| SpecialCasing | [Unicode 16](https://www.unicode.org/Public/16.0.0/ucd/SpecialCasing.txt) | `e83aba432f43ced82db088f18fa22b77da7d68e8` | `4c519c03a796f87efd98114754f188d04d3c405f96fb1251d39cb1d41a6d9a69` |
| DerivedCoreProperties | [Unicode 16](https://www.unicode.org/Public/16.0.0/ucd/DerivedCoreProperties.txt) | `1075638f1a654e8f656228562f3951089b119d0c` | `39d35161f2954497f69e08bdb9e701493f476a3d30222de20028feda36c1dabd` |

The mirror blobs belong to the Unicode Consortium's
[Unicode tools repository](https://github.com/unicode-org/unicodetools).
The Unicode-derived data uses the existing [Unicode License V3](../UNICODE-LICENSE.txt).

An independent CPython 3.14.10 oracle generated the 41 examples and two complete
scalar-range digests. For each scalar U+0000 through U+10FFFF, excluding
surrogates, the single-character digest records `chr(cp).lower()`. The context
digest records `(chr(cp) + "Σ").lower()` followed by `("AΣ" + chr(cp)).lower()`.
Each result is encoded as one byte of UTF-8 byte length followed by its UTF-8
bytes. The digests and input-data hashes are retained in the generated header.
Generation verified every single-character UCD mapping against that oracle.

The examples cover dotted I, final sigma with intervening combining marks and
format characters, overlapping Cased/Case_Ignorable properties, ASCII, and
Unicode-version boundaries. Unicode 16 adds mappings such as U+A7CB to U+0264;
Unicode 17 adds U+A7CE to U+A7CF, which this profile deliberately leaves unchanged.
The latter is verified against [Unicode 17 data](https://www.unicode.org/Public/17.0.0/ucd/UnicodeData.txt),
mirror blob `fca68e3e154e62e49727ecf69f1df442582bfa96`.

CPython's implementation describes the same context in
[`handle_capital_sigma` and `lower_ucs4`](https://github.com/python/cpython/blob/v3.14.10/Objects/unicodeobject.c).
There is no runtime Python dependency.
