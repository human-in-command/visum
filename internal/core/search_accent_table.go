// The accent fold table of the search text rules (`sans_accent` of the Python implementation, which applies
// NFD decomposition and drops the combining marks U+0300 to U+036F): for every lower-case letter above ASCII
// whose decomposition, marks dropped, is a plain ASCII letter run, what that fold gives. Generated from
// Python's unicodedata by the same rule the Python code applies, never edited by hand: a letter the table
// does not hold folds to itself, as in Python when the decomposition keeps a non-ASCII letter.

package core

// searchAccentFold maps a lower-case accented letter to the ASCII letters its decomposition keeps.
var searchAccentFold = map[rune]string{
	'\u00e0': "a", '\u00e1': "a", '\u00e2': "a", '\u00e3': "a", '\u00e4': "a", '\u00e5': "a",
	'\u00e7': "c", '\u00e8': "e", '\u00e9': "e", '\u00ea': "e", '\u00eb': "e", '\u00ec': "i",
	'\u00ed': "i", '\u00ee': "i", '\u00ef': "i", '\u00f1': "n", '\u00f2': "o", '\u00f3': "o",
	'\u00f4': "o", '\u00f5': "o", '\u00f6': "o", '\u00f9': "u", '\u00fa': "u", '\u00fb': "u",
	'\u00fc': "u", '\u00fd': "y", '\u00ff': "y", '\u0101': "a", '\u0103': "a", '\u0105': "a",
	'\u0107': "c", '\u0109': "c", '\u010b': "c", '\u010d': "c", '\u010f': "d", '\u0113': "e",
	'\u0115': "e", '\u0117': "e", '\u0119': "e", '\u011b': "e", '\u011d': "g", '\u011f': "g",
	'\u0121': "g", '\u0123': "g", '\u0125': "h", '\u0129': "i", '\u012b': "i", '\u012d': "i",
	'\u012f': "i", '\u0135': "j", '\u0137': "k", '\u013a': "l", '\u013c': "l", '\u013e': "l",
	'\u0144': "n", '\u0146': "n", '\u0148': "n", '\u014d': "o", '\u014f': "o", '\u0151': "o",
	'\u0155': "r", '\u0157': "r", '\u0159': "r", '\u015b': "s", '\u015d': "s", '\u015f': "s",
	'\u0161': "s", '\u0163': "t", '\u0165': "t", '\u0169': "u", '\u016b': "u", '\u016d': "u",
	'\u016f': "u", '\u0171': "u", '\u0173': "u", '\u0175': "w", '\u0177': "y", '\u017a': "z",
	'\u017c': "z", '\u017e': "z", '\u01a1': "o", '\u01b0': "u", '\u01ce': "a", '\u01d0': "i",
	'\u01d2': "o", '\u01d4': "u", '\u01d6': "u", '\u01d8': "u", '\u01da': "u", '\u01dc': "u",
	'\u01df': "a", '\u01e1': "a", '\u01e7': "g", '\u01e9': "k", '\u01eb': "o", '\u01ed': "o",
	'\u01f0': "j", '\u01f5': "g", '\u01f9': "n", '\u01fb': "a", '\u0201': "a", '\u0203': "a",
	'\u0205': "e", '\u0207': "e", '\u0209': "i", '\u020b': "i", '\u020d': "o", '\u020f': "o",
	'\u0211': "r", '\u0213': "r", '\u0215': "u", '\u0217': "u", '\u0219': "s", '\u021b': "t",
	'\u021f': "h", '\u0227': "a", '\u0229': "e", '\u022b': "o", '\u022d': "o", '\u022f': "o",
	'\u0231': "o", '\u0233': "y", '\u037e': ";", '\u1e01': "a", '\u1e03': "b", '\u1e05': "b",
	'\u1e07': "b", '\u1e09': "c", '\u1e0b': "d", '\u1e0d': "d", '\u1e0f': "d", '\u1e11': "d",
	'\u1e13': "d", '\u1e15': "e", '\u1e17': "e", '\u1e19': "e", '\u1e1b': "e", '\u1e1d': "e",
	'\u1e1f': "f", '\u1e21': "g", '\u1e23': "h", '\u1e25': "h", '\u1e27': "h", '\u1e29': "h",
	'\u1e2b': "h", '\u1e2d': "i", '\u1e2f': "i", '\u1e31': "k", '\u1e33': "k", '\u1e35': "k",
	'\u1e37': "l", '\u1e39': "l", '\u1e3b': "l", '\u1e3d': "l", '\u1e3f': "m", '\u1e41': "m",
	'\u1e43': "m", '\u1e45': "n", '\u1e47': "n", '\u1e49': "n", '\u1e4b': "n", '\u1e4d': "o",
	'\u1e4f': "o", '\u1e51': "o", '\u1e53': "o", '\u1e55': "p", '\u1e57': "p", '\u1e59': "r",
	'\u1e5b': "r", '\u1e5d': "r", '\u1e5f': "r", '\u1e61': "s", '\u1e63': "s", '\u1e65': "s",
	'\u1e67': "s", '\u1e69': "s", '\u1e6b': "t", '\u1e6d': "t", '\u1e6f': "t", '\u1e71': "t",
	'\u1e73': "u", '\u1e75': "u", '\u1e77': "u", '\u1e79': "u", '\u1e7b': "u", '\u1e7d': "v",
	'\u1e7f': "v", '\u1e81': "w", '\u1e83': "w", '\u1e85': "w", '\u1e87': "w", '\u1e89': "w",
	'\u1e8b': "x", '\u1e8d': "x", '\u1e8f': "y", '\u1e91': "z", '\u1e93': "z", '\u1e95': "z",
	'\u1e96': "h", '\u1e97': "t", '\u1e98': "w", '\u1e99': "y", '\u1ea1': "a", '\u1ea3': "a",
	'\u1ea5': "a", '\u1ea7': "a", '\u1ea9': "a", '\u1eab': "a", '\u1ead': "a", '\u1eaf': "a",
	'\u1eb1': "a", '\u1eb3': "a", '\u1eb5': "a", '\u1eb7': "a", '\u1eb9': "e", '\u1ebb': "e",
	'\u1ebd': "e", '\u1ebf': "e", '\u1ec1': "e", '\u1ec3': "e", '\u1ec5': "e", '\u1ec7': "e",
	'\u1ec9': "i", '\u1ecb': "i", '\u1ecd': "o", '\u1ecf': "o", '\u1ed1': "o", '\u1ed3': "o",
	'\u1ed5': "o", '\u1ed7': "o", '\u1ed9': "o", '\u1edb': "o", '\u1edd': "o", '\u1edf': "o",
	'\u1ee1': "o", '\u1ee3': "o", '\u1ee5': "u", '\u1ee7': "u", '\u1ee9': "u", '\u1eeb': "u",
	'\u1eed': "u", '\u1eef': "u", '\u1ef1': "u", '\u1ef3': "y", '\u1ef5': "y", '\u1ef7': "y",
	'\u1ef9': "y", '\u1fef': "`", '\u2260': "=", '\u226e': "<", '\u226f': ">",
}
