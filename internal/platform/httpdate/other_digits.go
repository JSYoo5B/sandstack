// Copyright © 2001-2024 Unicode, Inc.
// SPDX-License-Identifier: Unicode-3.0
// See ../integers/UNICODE-LICENSE.txt for the Unicode data permission notice.

package httpdate

// These Unicode 16 Digit characters are not decimal Nd characters. Native
// _parsedate_tz leaves a year starting with one in place, then int rejects it.
// https://www.unicode.org/Public/16.0.0/ucd/UnicodeData.txt
var otherDigitRanges = [...][2]rune{
	{0xB2, 0xB3},
	{0xB9, 0xB9},
	{0x1369, 0x1371},
	{0x19DA, 0x19DA},
	{0x2070, 0x2070},
	{0x2074, 0x2079},
	{0x2080, 0x2089},
	{0x2460, 0x2468},
	{0x2474, 0x247C},
	{0x2488, 0x2490},
	{0x24EA, 0x24EA},
	{0x24F5, 0x24FD},
	{0x24FF, 0x24FF},
	{0x2776, 0x277E},
	{0x2780, 0x2788},
	{0x278A, 0x2792},
	{0x10A40, 0x10A43},
	{0x10E60, 0x10E68},
	{0x11052, 0x1105A},
	{0x1F100, 0x1F10A},
}

func isOtherDigit(character rune) bool {
	for _, interval := range otherDigitRanges {
		if character < interval[0] {
			return false
		}
		if character <= interval[1] {
			return true
		}
	}
	return false
}
