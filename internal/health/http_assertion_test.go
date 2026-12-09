package health

import (
	"errors"
	"strings"
	"testing"
)

func TestBoundedHTTPJSONAssertions(t *testing.T) {
	for _, tc := range []struct {
		name, path, op, expected, body string
		valid, match                   bool
	}{
		{"string", "$.check.status", "equals", `"Healthy"`, `{"check":{"status":"Healthy"}}`, true, true},
		{"missing field", "$.status", "not-equals", `"Healthy"`, `{}`, true, false},
		{"null exists", "$.status", "exists", "", `{"status":null}`, true, true},
		{"null equals", "$.status", "equals", "null", `{"status":null}`, true, true},
		{"typed mismatch", "$.status", "not-equals", "1", `{"status":"1"}`, true, false},
		{"exact number", "$.status", "gt", "9007199254740992", `{"status":9007199254740993}`, true, true},
		{"huge exponent", "$.status", "gt", "1e10000000", `{"status":2}`, false, false},
		{"malformed response", "$.status", "exists", "", `{"status":true} {}`, true, false},
		{"containment", "$.status", "contains", `"ready"`, `{"status":"ready for requests"}`, true, true},
		{"array selectors", "$.status[0]", "exists", "", `{"status":[true]}`, false, false},
		{"executable selector", "$.status()", "exists", "", `{}`, false, false},
		{"unsupported operator", "$.status", "matches", `".*"`, `{}`, false, false},
		{"oversized response", "$.status", "exists", "", `{"status":true}` + strings.Repeat(" ", maxHTTPAssertionBody), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := map[string]string{"jsonField": tc.path, "jsonOperator": tc.op, "jsonValue": tc.expected}
			if err := validateJSONAssertion(settings); (err == nil) != tc.valid {
				t.Fatalf("unexpected validation result: %v", err)
			}
			if tc.valid {
				err := evaluateHTTPBody(settings, strings.NewReader(tc.body))
				if tc.match && err != nil || !tc.match && !errors.Is(err, errHTTPAssertion) {
					t.Fatalf("unexpected assertion outcome: %v", err)
				}
			}
		})
	}
}
