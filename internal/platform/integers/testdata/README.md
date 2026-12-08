# Unicode decimal conversion source vectors

The numeric repertoire is pinned to **Unicode 16.0.0**, matching
**CPython 3.14.10**, rather than the Unicode tables bundled with the Go compiler.
It contains 760 decimal (`Nd`) characters in 71 contiguous ranges. Each range
starts with decimal zero and repeats groups of ten. The Myanmar range contains
two groups and the Mathematical range contains five.

`unicode16_vectors.json` was independently generated with CPython's `int`,
`str.isdigit`, `str.isdecimal`, and `unicodedata.decimal`. All 760 decimal values
were compared with the Unicode Consortium's versioned UnicodeData entries:

- [Unicode 16 character data](https://www.unicode.org/Public/16.0.0/ucd/UnicodeData.txt)
- [Unicode Consortium mirror](https://github.com/unicode-org/unicodetools/blob/main/unicodetools/data/ucd/16.0.0/UnicodeData.txt),
  Git blob `64258a37395359c2f8875fdf3432817c1c459c31`.

The 958 cases cover every decimal character, every digit group as a longer
number and with leading zeros, mixed scripts, Python integer grammar, Unicode
whitespace, non-decimal Digit characters, and characters added after Unicode 16.
The fixture records `isdigit` for comparison; the strict normalizer follows
`isdecimal`. Superscript digits such as `²` pass `isdigit` but are rejected by
`int`, so they are not decimal input.

Go 1.25's Unicode 15 data lacks 80 of these decimal characters. Unicode 17 adds
the ten Tolong Siki digits at U+11DE0–U+11DE9, which this profile rejects even
when the Go compiler recognizes them:

- [Unicode 17 character data](https://www.unicode.org/Public/17.0.0/ucd/UnicodeData.txt)
- [Unicode Consortium mirror](https://github.com/unicode-org/unicodetools/blob/main/unicodetools/data/ucd/17.0.0/UnicodeData.txt),
  Git blob `fca68e3e154e62e49727ecf69f1df442582bfa96`.

The Unicode-derived table is distributed under the
[Unicode License V3](../UNICODE-LICENSE.txt). General integer parsing retains
its existing sign, underscore, whitespace, and canonical-number behavior.
The decimal-only normalizer does not trim input or remove leading zeros.
