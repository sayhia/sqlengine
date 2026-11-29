package sqlengine

import (
	"strconv"
	"strings"
	"unicode"
)

// Helpers that reproduce Python str semantics used by sqlglot.

func itoa(i int) string { return strconv.Itoa(i) }

// pyUpper mirrors str.upper().
// pyUpperEq reports whether pyUpper(s) == upper, without allocating for ASCII s.
func pyUpperEq(s, upper string) bool {
	if len(s) != len(upper) {
		// An ASCII s uppercases to the same length; only non-ASCII input can change length.
		for i := range len(s) {
			if s[i] >= 0x80 {
				return pyUpper(s) == upper
			}
		}
		return false
	}
	for i := range len(s) {
		c := s[i]
		if c >= 0x80 {
			return pyUpper(s) == upper
		}
		if 'a' <= c && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c != upper[i] {
			// The rest may still hold non-ASCII text whose uppercase differs in length, but the
			// prefix already differs and uppercasing never changes ASCII bytes.
			return false
		}
	}
	return true
}

// upperASCII writes pyUpper(s) into buf when s is ASCII and fits, for allocation-free map lookups
// (m[string(b)] does not allocate).
func upperASCII(buf []byte, s string) ([]byte, bool) {
	if len(s) > len(buf) {
		return nil, false
	}
	for i := range len(s) {
		c := s[i]
		if c >= 0x80 {
			return nil, false
		}
		if 'a' <= c && c <= 'z' {
			c -= 'a' - 'A'
		}
		buf[i] = c
	}
	return buf[:len(s)], true
}

func pyUpper(s string) string {
	ascii := true
	for i := range len(s) {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToUpper(s)
	}
	var b strings.Builder
	for _, r := range s {
		if u, ok := pyUpperMap[r]; ok {
			b.WriteString(u)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// pyLower mirrors str.lower().
func pyLower(s string) string {
	ascii := true
	for i := range len(s) {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToLower(s)
	}
	var b strings.Builder
	for _, r := range s {
		if l, ok := pyLowerMap[r]; ok {
			b.WriteString(l)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// pyIsSpaceRune mirrors str.isspace() for a single character.
func pyIsSpaceRune(r rune) bool {
	switch r {
	case '\t', '\n', '\x0b', '\x0c', '\r', '\x1c', '\x1d', '\x1e', '\x1f', ' ', '\x85', '\xa0',
		' ', ' ', ' ', ' ', ' ', '　':
		return true
	}
	return r >= ' ' && r <= ' '
}

// pyStrip mirrors str.strip() with no arguments.
func pyStrip(s string) string {
	return strings.TrimFunc(s, pyIsSpaceRune)
}

func pyIsAlnumRune(r rune) bool {
	if r < 0x80 {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

func pyIsAlphaRune(r rune) bool {
	if r < 0x80 {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
	}
	return unicode.IsLetter(r)
}

// pyIsIdentifierRune mirrors str.isidentifier() for a single character.
func pyIsIdentifierRune(r rune) bool {
	if r < 0x80 {
		return r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
	}
	return unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) || unicode.Is(unicode.Other_ID_Start, r)
}

// pyIsDigit mirrors str.isdigit() (false for the empty string).
func pyIsDigit(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) && !unicode.Is(unicode.No, r) {
			return false
		}
	}
	return true
}

// pyIsASCII reports whether s contains only ASCII bytes.
func pyIsASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// utf8ToLatin1 encodes s as UTF-8 bytes and decodes each byte as a Latin-1 rune.
func utf8ToLatin1(s string) string {
	if pyIsASCII(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) * 2)
	for i := range len(s) {
		b.WriteRune(rune(s[i]))
	}
	return b.String()
}

// decodeUnicodeEscapes mirrors sqlglot.helper.decode_unicode_escapes.
func decodeUnicodeEscapes(text, escape string, strict bool) (string, error) {
	escRunes := []rune(escape)
	if len(escRunes) != 1 {
		return "", &ValueError{Msg: "Invalid Unicode escape"}
	}
	esc := escRunes[0]
	runes := []rune(text)
	var units []uint16
	isHex := func(r rune) bool {
		return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
	}
	parseHex := func(rs []rune) (uint32, bool) {
		var v uint32
		for _, r := range rs {
			if !isHex(r) {
				return 0, false
			}
			var d uint32
			switch {
			case r >= '0' && r <= '9':
				d = uint32(r - '0')
			case r >= 'a' && r <= 'f':
				d = uint32(r-'a') + 10
			default:
				d = uint32(r-'A') + 10
			}
			v = (v << 4) | d
		}
		return v, true
	}
	appendRune := func(r rune) {
		if r <= 0xFFFF {
			units = append(units, uint16(r))
		} else {
			r -= 0x10000
			units = append(units, uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)))
		}
	}
	for i := 0; i < len(runes); {
		if runes[i] != esc {
			appendRune(runes[i])
			i++
			continue
		}
		if i+1 < len(runes) && runes[i+1] == '+' && i+7 < len(runes) {
			if cp, ok := parseHex(runes[i+2 : i+8]); ok {
				if cp > 0x10FFFF {
					return "", &ValueError{Msg: "Invalid Unicode escape"}
				}
				appendRune(rune(cp))
				i += 8
				continue
			}
		}
		if i+4 < len(runes) {
			if cp, ok := parseHex(runes[i+1 : i+5]); ok {
				appendRune(rune(cp))
				i += 5
				continue
			}
		}
		if i+1 < len(runes) && runes[i+1] == esc {
			appendRune(esc)
			i += 2
			continue
		}
		if strict {
			return "", &ValueError{Msg: "Invalid Unicode escape"}
		}
		appendRune(esc)
		i++
	}
	// Decode UTF-16 units strictly (rejecting unpaired surrogates, matching Python .decode("utf-16")).
	var out strings.Builder
	for i := 0; i < len(units); i++ {
		u := units[i]
		if u >= 0xD800 && u <= 0xDBFF {
			if i+1 >= len(units) || units[i+1] < 0xDC00 || units[i+1] > 0xDFFF {
				return "", &ValueError{Msg: "Invalid Unicode surrogate"}
			}
			cp := 0x10000 + ((rune(u) - 0xD800) << 10) + (rune(units[i+1]) - 0xDC00)
			out.WriteRune(cp)
			i++
		} else if u >= 0xDC00 && u <= 0xDFFF {
			return "", &ValueError{Msg: "Invalid Unicode surrogate"}
		} else {
			out.WriteRune(rune(u))
		}
	}
	return out.String(), nil
}

// pyRepr mirrors repr() of a Python str.
func pyRepr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range s {
		switch {
		case r == rune(quote) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString("\\n")
		case r == '\r':
			b.WriteString("\\r")
		case r == '\t':
			b.WriteString("\\t")
		case r < 0x20 || r == 0x7f:
			b.WriteString("\\x")
			b.WriteString(strconv.FormatInt(int64(r)|0x100, 16)[1:])
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}
