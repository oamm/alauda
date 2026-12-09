package health

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

const maxHTTPAssertionBody = 64 << 10

var jsonFieldPath = regexp.MustCompile(`^\$(\.[A-Za-z_][A-Za-z_0-9-]{0,63}){1,8}$`)

func decodeJSONValue(data []byte) (any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return nil, false
	}
	_, err := decoder.Token()
	return value, err == io.EOF
}

func exactNumber(value json.Number) (*big.Rat, bool) {
	raw := value.String()
	if len(raw) > 64 {
		return nil, false
	}
	if index := strings.IndexAny(raw, "eE"); index >= 0 {
		exp, err := strconv.Atoi(raw[index+1:])
		if err != nil || exp < -256 || exp > 256 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(raw)
}

func validateJSONAssertion(config map[string]string) error {
	path, op, raw := config["jsonField"], config["jsonOperator"], config["jsonValue"]
	if path == "" && op == "" && raw == "" {
		return nil
	}
	if !jsonFieldPath.MatchString(path) || config["httpMethod"] == http.MethodHead {
		return &ConfigurationError{"jsonField", "Use GET and a JSON object field such as $.status."}
	}
	value, ok := decodeJSONValue([]byte(raw))
	switch op {
	case "exists":
		ok = raw == ""
	case "equals", "not-equals":
		switch v := value.(type) {
		case nil, bool, string:
		case json.Number:
			_, ok = exactNumber(v)
		default:
			ok = false
		}
	case "contains":
		_, ok = value.(string)
	case "lt", "lte", "gt", "gte":
		n, numeric := value.(json.Number)
		_, ok = exactNumber(n)
		ok = numeric && ok
	default:
		ok = false
	}
	if !ok {
		return &ConfigurationError{"jsonValue", "Select a comparison and supply a compatible JSON scalar."}
	}
	return nil
}

func matchJSONAssertion(config map[string]string, body []byte) bool {
	value, ok := decodeJSONValue(body)
	if !ok {
		return false
	}
	for _, field := range strings.Split(strings.TrimPrefix(config["jsonField"], "$."), ".") {
		object, ok := value.(map[string]any)
		if !ok {
			return false
		}
		value, ok = object[field]
		if !ok {
			return false
		}
	}
	op := config["jsonOperator"]
	if op == "exists" {
		return true
	}
	expected, _ := decodeJSONValue([]byte(config["jsonValue"]))
	var comparison int
	switch v := value.(type) {
	case json.Number:
		n, ok := expected.(json.Number)
		a, aOK := exactNumber(v)
		b, bOK := exactNumber(n)
		if !ok || !aOK || !bOK {
			return false
		}
		comparison = a.Cmp(b)
	case string:
		s, ok := expected.(string)
		if !ok {
			return false
		}
		if op == "contains" {
			return strings.Contains(v, s)
		}
		comparison = strings.Compare(v, s)
	case bool:
		b, ok := expected.(bool)
		if !ok {
			return false
		}
		if v != b {
			comparison = 1
		}
	case nil:
		if expected != nil {
			return false
		}
	default:
		return false
	}
	switch op {
	case "equals":
		return comparison == 0
	case "not-equals":
		return comparison != 0
	case "gt":
		return comparison > 0
	case "gte":
		return comparison >= 0
	case "lt":
		return comparison < 0
	case "lte":
		return comparison <= 0
	}
	return false
}

var errHTTPAssertion = errors.New("HTTP response assertion failed")

func evaluateHTTPBody(config map[string]string, input io.Reader) error {
	marker, field := config["expectedBody"], config["jsonField"]
	if marker == "" && field == "" {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(input, maxHTTPAssertionBody+1))
	if err != nil {
		return err
	}
	if len(body) > maxHTTPAssertionBody ||
		marker != "" && !bytes.Contains(body, []byte(marker)) ||
		field != "" && !matchJSONAssertion(config, body) {
		return errHTTPAssertion
	}
	return nil
}
