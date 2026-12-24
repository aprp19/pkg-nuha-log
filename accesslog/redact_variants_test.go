package accesslog

import (
	"strings"
	"testing"
)

var sensitiveVariants = []string{
	"password_new", "password_old", "oldpassword", "userPasswd", "pin_confirmation",
	"payroll_pin_setup_token", "token_reset_password", "code_otp", "otpCode", "secret_key_mesin",
	"newPIN", "PINCode", "userTokens", "Pins", "otps",
}

var plainLookalikes = []string{
	"is_bypass", "mapping_id", "shipping", "spinner", "username", "pinned", "option", "topic",
}

func TestRedactsKeyVariants(t *testing.T) {
	r := newRedactor(nil, nil)
	for _, key := range sensitiveVariants {
		if !r.isSensitive(key) || !r.isSensitiveBytes([]byte(key)) {
			t.Errorf("%q is not redacted", key)
		}
	}
	for _, key := range plainLookalikes {
		if r.isSensitive(key) || r.isSensitiveBytes([]byte(key)) {
			t.Errorf("%q is redacted", key)
		}
	}
}

func TestRedactsKeyVariantsInRawBodies(t *testing.T) {
	got := string(defaultRedactor.json([]byte(`{"a":{"password_new":"Rahasia1","code_otp":998877},"mapping_id":7}`)))
	if strings.Contains(got, "Rahasia1") || strings.Contains(got, "998877") || !strings.Contains(got, `"mapping_id":7`) {
		t.Fatal(got)
	}
}

func TestKeyMatchingDoesNotAllocate(t *testing.T) {
	r := newRedactor(nil, nil)
	key := []byte("payrollPinSetupDate_value")
	if n := testing.AllocsPerRun(100, func() { r.isSensitiveBytes(key) }); n != 0 {
		t.Fatalf("%v allocations", n)
	}
}
