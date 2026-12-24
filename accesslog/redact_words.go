package accesslog

import "bytes"

// A key is also sensitive when one of these is any part of its name, such as
// password_new or secret_key.
var sensitiveParts = [][]byte{[]byte("password"), []byte("passwd"), []byte("secret"), []byte("token")}

// hasSensitivePart expects a key without "-" and "_" and in lower case.
func hasSensitivePart(normalized []byte) bool {
	for _, part := range sensitiveParts {
		if bytes.Contains(normalized, part) {
			return true
		}
	}
	return false
}

// hasSensitiveWord reports whether "otp" or "pin" is a whole word of key, as in
// code_otp or newPin but not mapping. Words end at other characters and at
// camelCase boundaries.
func hasSensitiveWord[T string | []byte](key T) bool {
	var word [5]byte // longer words cannot match
	n := 0
	matched := func() bool {
		switch string(word[:min(n, len(word))]) {
		case "otp", "otps", "pin", "pins":
			return true
		}
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if !isLower(c) && !isUpper(c) && !isDigit(c) {
			if matched() {
				return true
			}
			n = 0
			continue
		}
		if i > 0 && isUpper(c) {
			prev := key[i-1]
			// newPin, or the "C" in PINCode.
			if isLower(prev) || isDigit(prev) || (isUpper(prev) && i+1 < len(key) && isLower(key[i+1])) {
				if matched() {
					return true
				}
				n = 0
			}
		}
		if isUpper(c) {
			c += 'a' - 'A'
		}
		if n < len(word) {
			word[n] = c
		}
		n++
	}
	return matched()
}

func isLower(c byte) bool { return c >= 'a' && c <= 'z' }
func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }
