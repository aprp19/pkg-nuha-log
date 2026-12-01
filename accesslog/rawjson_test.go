package accesslog

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRedactRawJSON(t *testing.T) {
	for in, want := range map[string]string{
		`{"password":"a","x":1}`:                  `{"password":"[REDACTED]","x":1}`,
		` { "Access-Token" : { "a" : [1] } } `:    ` { "Access-Token" : "[REDACTED]" } `,
		`[{"a":{"b":[{"pin":1234}]}}, "pin"]`:     `[{"a":{"b":[{"pin":"[REDACTED]"}]}}, "pin"]`,
		`{"password":"a"}`:                        `{"password":"[REDACTED]"}`,
		`{"a":"password","b":"{\"token\":1}"}`:    `{"a":"password","b":"{\"token\":1}"}`,
		`{"token":null,"otp":true,"secret":-1.5}`: `{"token":"[REDACTED]","otp":"[REDACTED]","secret":"[REDACTED]"}`,
		`{"token":"a\"b","y":[]}`:                 `{"token":"[REDACTED]","y":[]}`,
		`"plain"`:                                 `"plain"`,
		`{}`:                                      `{}`,
	} {
		if got := string(defaultRedactor.json([]byte(in))); got != want {
			t.Errorf("redact(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestRedactRawJSONDoesNotCopyCleanInput(t *testing.T) {
	data := []byte(`{"a":[1,2,{"b":"c"}]}`)
	if n := testing.AllocsPerRun(100, func() { defaultRedactor.json(data) }); n > 1 {
		t.Fatalf("allocations = %v", n)
	}
}

func TestRedactDeeplyNestedJSON(t *testing.T) {
	in := strings.Repeat(`{"a":`, 5000) + `{"token":"SECRET"}` + strings.Repeat(`}`, 5000)
	if out := string(defaultRedactor.json([]byte(in))); strings.Contains(out, "SECRET") {
		t.Fatal("secret leaked")
	}
}

func TestSummarizeBinary(t *testing.T) {
	got := string(summarizeBinary([]byte(`{"file_content":"YWJj","chunk":"YQ==","name":"x","text_content":{"a":1}}`)))
	want := `{"file_content":"<3 bytes>","chunk":"<1 bytes>","name":"x","text_content":{"a":1}}`
	if got != want {
		t.Fatalf("got %s", got)
	}
}

// FuzzRedactRawJSON checks the byte-level redactor against redaction of the
// decoded document, which is simple enough to trust.
func FuzzRedactRawJSON(f *testing.F) {
	for _, seed := range []string{
		`{"password":"a","b":[{"token":{"c":1}},2]}`,
		`[1,"\"}",{"pin\u0000":null,"pin":[]}]`,
		`{"a":{"a":{"otp":"x"}},"otp":"y"}`,
		` -1.5e+10 `,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var original interface{}
		if !json.Valid(data) || json.Unmarshal(data, &original) != nil {
			return
		}
		out := defaultRedactor.json(append([]byte(nil), data...))
		var got interface{}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("invalid output %q for %q: %v", out, data, err)
		}
		// Duplicate keys decode to the last value in both cases.
		if want := defaultRedactor.value(original); !reflect.DeepEqual(got, want) {
			t.Fatalf("redact(%q) = %q, want %v", data, out, want)
		}
	})
}
