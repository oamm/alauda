package api

import (
	"maps"
	"reflect"

	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
)

func addNetworkContracts(schemas, paths schemaMap, add func(string, string, string, string, string, string, string, bool, bool)) {
	for name, value := range map[string]any{
		"NetworkAuthorizationInput": networkAuthorizationInput{},
		"NetworkConfiguration":      networkConfigurationView{}, "NetworkDefaultInput": networkDefaultInput{},
		"NetworkEvaluation": health.NetworkDecision{}, "NetworkConnection": health.ConnectionScope{},
		"BlockedAttempt": storage.BlockedAttempt{}, "BlockedDestination": storage.BlockedDestination{},
	} {
		schemas[name] = dtoSchema(reflect.TypeOf(value))
	}
	for name, value := range map[string]any{"NetworkEvaluation": health.DiagnosticPolicy{}, "NetworkConnection": health.DiagnosticTarget{}} {
		maps.Copy(schemas[name].(schemaMap)["properties"].(schemaMap), dtoSchema(reflect.TypeOf(value))["properties"].(schemaMap))
	}
	schemas["NetworkConnection"].(schemaMap)["required"] = []string{"host", "port", "protocol", "environmentId", "executionSource"}
	schemas["NetworkConnection"].(schemaMap)["properties"].(schemaMap)["serviceId"].(schemaMap)["description"] = "Required for health checks. Omit for Secret provider HTTPS, which has no registered service association."
	inputProperties := schemas["NetworkDefaultInput"].(schemaMap)["properties"].(schemaMap)
	inputProperties["defaultAction"] = schemaMap{"type": "string", "enum": []string{"Deny", "Allow"}}
	for _, name := range []string{"BlockedDestination", "BlockedAttempt"} {
		schemas[name+"Page"] = objectSchema(schemaMap{"items": arraySchema(schemaRef(name)), "nextPageToken": stringSchema()}, "items", "nextPageToken")
	}
	add(networkAPI+"/allowed-networks", "put", "Atomically change runtime destination eligibility at the supplied policy revision; expansions require confirmation", "admin", "NetworkConfiguration", "200", "NetworkAuthorizationInput", false, false)
	add(networkAPI+"/configuration", "get", "Read effective outbound network settings", "security.policies.read", "NetworkConfiguration", "200", "", false, false)
	add(networkAPI+"/configuration", "put", "Change the default Core network policy at the supplied revision", "admin", "NetworkConfiguration", "200", "NetworkDefaultInput", false, false)
	add(networkAPI+"/evaluate", "post", "Explain authorization without DNS or network connectivity", "security.policies.evaluate", "NetworkEvaluation", "200", "NetworkConnection", false, false)
	const blocked = "/api/v1/security/blocked-destinations"
	add(blocked, "get", "List grouped historical policy denials", "security.policies.read", "BlockedDestinationPage", "200", "", false, false)
	add(blocked+"/attempts", "get", "List occurrences of one historical denial group", "security.policies.read", "BlockedAttemptPage", "200", "", false, false)
	page := []any{
		queryParameter("pageSize", false, schemaMap{"type": "integer", "minimum": 1, "maximum": 100}),
		queryParameter("pageToken", false, stringSchema()),
		queryParameter("hours", false, schemaMap{"type": "integer", "minimum": 1, "maximum": 168, "default": 24}),
	}
	paths[blocked].(schemaMap)["get"].(schemaMap)["parameters"] = append(append([]any{}, page...),
		queryParameter("search", false, stringSchema()), queryParameter("environmentId", false, stringSchema()),
		queryParameter("source", false, stringSchema()), queryParameter("reason", false, stringSchema()))
	paths[blocked+"/attempts"].(schemaMap)["get"].(schemaMap)["parameters"] = append(page,
		queryParameter("host", true, stringSchema()), queryParameter("port", true, schemaMap{"type": "integer", "minimum": 0, "maximum": 65535}),
		queryParameter("protocol", false, stringSchema()), queryParameter("environmentId", true, stringSchema()),
		queryParameter("serviceId", true, stringSchema()), queryParameter("source", true, stringSchema()), queryParameter("reason", false, stringSchema()))
}
