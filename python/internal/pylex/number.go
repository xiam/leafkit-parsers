package pylex

func digit(b byte) bool { return '0' <= b && b <= '9' }

func digitValue(b byte) int {
	b |= 0x20
	if digit(b) {
		return int(b - '0')
	}
	if 'a' <= b && b <= 'f' {
		return int(b-'a') + 10
	}
	return 16
}

func checkDigits(raw string, i int, base int, allowSeparator bool, msg *string, relStart, relEnd *int) (next int, count int, nonzero bool) {
	for i < len(raw) {
		b := raw[i]
		if b == '_' {
			var nextByte byte
			if i+1 < len(raw) {
				nextByte = raw[i+1]
			}
			if !allowSeparator || digitValue(nextByte) >= base {
				if *msg == "" {
					*msg = "underscore must separate digits or follow a base prefix"
					*relStart = i
					*relEnd = i + 1
				}
			}
			allowSeparator = false
		} else {
			value := digitValue(b)
			if value >= base {
				return i, count, nonzero
			}
			count++
			nonzero = nonzero || value != 0
			allowSeparator = true
		}
		i++
	}
	return i, count, nonzero
}

// ValidateNumber checks a token matched by ProsaNumber against Python 3's
// numeric literal rules (base digits, underscore placement, decimal leading
// zeros, and exponent digits). When invalid, ok is false and relStart/relEnd
// give the failing byte span relative to raw.
func ValidateNumber(raw string) (msg string, relStart, relEnd int, ok bool) {
	if len(raw) == 0 {
		return "empty number literal", 0, 0, false
	}
	if len(raw) >= 2 && raw[0] == '0' {
		base := 0
		switch raw[1] | 0x20 {
		case 'b':
			base = 2
		case 'o':
			base = 8
		case 'x':
			base = 16
		}
		if base != 0 {
			_, count, _ := checkDigits(raw, 2, base, true, &msg, &relStart, &relEnd)
			if count == 0 && msg == "" {
				return "base prefix must be followed by a digit", 0, len(raw), false
			}
			return msg, relStart, relEnd, msg == ""
		}
	}

	leadingZero := raw[0] == '0'
	i := 0
	var nonzero bool
	if digit(raw[0]) {
		i, _, nonzero = checkDigits(raw, 0, 10, false, &msg, &relStart, &relEnd)
	}
	integer := true
	if i < len(raw) && raw[i] == '.' {
		integer = false
		i++
		if i < len(raw) && digit(raw[i]) {
			i, _, _ = checkDigits(raw, i, 10, false, &msg, &relStart, &relEnd)
		}
	}
	if i < len(raw) && raw[i]|0x20 == 'e' {
		integer = false
		i++
		if i < len(raw) && (raw[i] == '+' || raw[i] == '-') {
			i++
		}
		var count int
		i, count, _ = checkDigits(raw, i, 10, false, &msg, &relStart, &relEnd)
		if count == 0 && msg == "" {
			return "exponent must contain a digit", 0, i, false
		}
	}
	if i < len(raw) && raw[i]|0x20 == 'j' {
		integer = false
	}
	if integer && leadingZero && nonzero && msg == "" {
		return "nonzero decimal integer may not start with zero", 0, len(raw), false
	}
	return msg, relStart, relEnd, msg == ""
}
