package api

import (
	"maps"
	"reflect"

	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
)

func addNetworkContracts(schemas, paths schemaMap, add func(string, string, string, string, string, string, string, bool, bool)) {
	for name, value := range map[string]any{
		"NetworkConfiguration": networkConfigurationView{},
		"NetworkEvaluation":    health.NetworkDecision{}, "NetworkConnection": health.ConnectionScope{},
		"BlockedAttempt": storage.BlockedAttempt{}, "BlockedDestination": storage.BlockedDestination{},
	} {
		schemas[name] = dtoSchema(reflect.TypeOf(value))
	}
	for name, value := range map[string]any{"NetworkEvaluation": health.DiagnosticPolicy{}, "NetworkConnection": health.DiagnosticTarget{}} {
		maps.Copy(schemas[name].(schemaMap)["properties"].(schemaMap), dtoSchema(reflect.TypeOf(value))["properties"].(schemaMap))
	}
	evaluationFields := schemas["NetworkEvaluation"].(schemaMap)["properties"].(schemaMap)
	evaluationFields["staticOutcome"].(schemaMap)["enum"] = []string{
		"ProtectedDestination", "ExplicitDeny", "NoMatchingAllow", "Denied", "ResolverOnly", "MatchingAllow", "AddressEvidenceRequired",
	}
	evaluationFields["hypothetical"].(schemaMap)["description"] = "The decision applies to an unsaved policy snapshot and cannot authorize an outbound operation."
	evaluationMode := schemaMap{"type": "string", "enum": []string{health.PolicyEvaluationMode, health.DestinationValidationMode}}
	evaluationFields["evaluationMode"] = evaluationMode
	addressFields := evaluationFields["addresses"].(schemaMap)["items"].(schemaMap)["properties"].(schemaMap)
	maps.Copy(addressFields, dtoSchema(reflect.TypeOf(health.DiagnosticPolicy{}))["properties"].(schemaMap))
	schemas["NetworkConnection"].(schemaMap)["required"] = []string{"host", "port", "protocol", "environmentId", "executionSource"}
	schemas["NetworkConnection"].(schemaMap)["properties"].(schemaMap)["serviceId"].(schemaMap)["description"] = "Required for health checks. Omit for Secret provider HTTPS, which has no registered service association."
	for _, name := range []string{"BlockedDestination", "BlockedAttempt"} {
		schemas[name+"Page"] = objectSchema(schemaMap{"items": arraySchema(schemaRef(name)), "nextPageToken": stringSchema()}, "items", "nextPageToken")
	}
	rule := dtoSchema(reflect.TypeOf(health.NetworkRule{}))
	schemas["NetworkRule"] = rule
	fields := rule["properties"].(schemaMap)
	required := []string{"name", "action", "destinationType", "destination", "ports", "protocol", "environmentId", "serviceId", "executionSource"}
	schemas["CreateNetworkRule"] = objectSchema(fields, required...)
	schemas["UpdateNetworkRule"] = objectSchema(fields, append(required, "version")...)
	schemas["DeleteNetworkRule"] = objectSchema(fields, "version")
	schemas["NetworkRuleDeletion"] = objectSchema(schemaMap{"deleted": schemaMap{"type": "boolean"}}, "deleted")
	schemas["NetworkRulePage"] = objectSchema(schemaMap{"items": arraySchema(schemaRef("NetworkRule")), "nextPageToken": stringSchema(), "policyVersion": stringSchema(), "allowRules": schemaMap{"type": "integer"}, "denyRules": schemaMap{"type": "integer"}, "blockedAttempts": schemaMap{"type": "integer"}, "defaultAction": stringSchema()}, "items", "nextPageToken", "policyVersion")
	schemas["NetworkRulePreview"] = objectSchema(schemaMap{"warnings": arraySchema(stringSchema())}, "warnings")
	connectionFields := schemas["NetworkConnection"].(schemaMap)["properties"].(schemaMap)
	manualFields := schemaMap{"mode": evaluationMode}
	maps.Copy(manualFields, connectionFields)
	draftFields := schemaMap{"candidateRule": schemaRef("CreateNetworkRule"), "mode": schemaMap{"type": "string", "enum": []string{health.PolicyEvaluationMode}}}
	maps.Copy(draftFields, connectionFields)
	draftFields["replaceRuleId"] = schemaMap{"type": "string", "description": "Replace this custom rule in the hypothetical snapshot. The candidate must include the current version of the rule."}
	schemas["NetworkEvaluationInput"] = schemaMap{"oneOf": []any{objectSchema(manualFields, "host", "port", "protocol", "environmentId", "executionSource"), objectSchema(schemaMap{"healthCheckId": stringSchema(), "mode": evaluationMode}, "healthCheckId"), objectSchema(draftFields, "candidateRule", "host", "port", "protocol", "environmentId", "executionSource")}}
	add(networkAPI, "get", "List outbound network rules and the current revision", "security.policies.read", "NetworkRulePage", "200", "", false, false)
	add(networkAPI, "post", "Create a scoped network rule with optional justification", "security.policies.create", "NetworkRule", "201", "CreateNetworkRule", false, false)
	add(networkAPI+"/{id}", "get", "Read one network rule", "security.policies.read", "NetworkRule", "200", "", false, false)
	add(networkAPI+"/{id}", "put", "Update a network rule at its current version", "security.policies.update", "NetworkRule", "200", "UpdateNetworkRule", false, false)
	add(networkAPI+"/{id}", "delete", "Delete a network rule at its current version", "security.policies.delete", "NetworkRuleDeletion", "200", "DeleteNetworkRule", false, false)
	add(networkAPI+"/preview", "post", "Preview rule scope and conflicts", "security.policies.evaluate", "NetworkRulePreview", "200", "CreateNetworkRule", false, false)
	add(networkAPI+"/configuration", "get", "Read effective outbound network settings", "security.policies.read", "NetworkConfiguration", "200", "", false, false)
	add(networkAPI+"/evaluate", "post", "Evaluate outbound policy and optionally validate destination addresses", "security.policies.evaluate", "NetworkEvaluation", "200", "NetworkEvaluationInput", false, false)
	paths[networkAPI+"/evaluate"].(schemaMap)["post"].(schemaMap)["description"] = "Defaults to policy-only. A global human administrator can request validate-destination for Core service connections. This resolves eligible hostnames and validates the returned addresses without connecting to the service. Draft evaluation is policy-only and also requires security.policies.create or security.policies.update for the corresponding operation. No rule or grant is saved."
	const blocked = "/api/v1/security/blocked-destinations"
	add(blocked, "get", "List grouped historical policy denials", "security.policies.read", "BlockedDestinationPage", "200", "", false, false)
	add(blocked+"/attempts", "get", "List occurrences of one historical denial group", "security.policies.read", "BlockedAttemptPage", "200", "", false, false)
	page := []any{
		queryParameter("pageSize", false, schemaMap{"type": "integer", "minimum": 1, "maximum": 100}),
		queryParameter("pageToken", false, stringSchema()),
		queryParameter("hours", false, schemaMap{"type": "integer", "minimum": 1, "maximum": 168, "default": 24}),
	}
	ruleParams := append([]any{}, page[:2]...)
	for _, name := range []string{"search", "environmentId", "source", "action", "status", "origin"} {
		ruleParams = append(ruleParams, queryParameter(name, false, stringSchema()))
	}
	paths[networkAPI].(schemaMap)["get"].(schemaMap)["parameters"] = append(ruleParams, queryParameter("summary", false, schemaMap{"type": "boolean"}))
	paths[blocked].(schemaMap)["get"].(schemaMap)["parameters"] = append(append([]any{}, page...),
		queryParameter("search", false, stringSchema()), queryParameter("environmentId", false, stringSchema()),
		queryParameter("source", false, stringSchema()), queryParameter("reason", false, stringSchema()))
	paths[blocked+"/attempts"].(schemaMap)["get"].(schemaMap)["parameters"] = append(page,
		queryParameter("host", true, stringSchema()), queryParameter("port", true, schemaMap{"type": "integer", "minimum": 0, "maximum": 65535}),
		queryParameter("protocol", false, stringSchema()), queryParameter("environmentId", true, stringSchema()),
		queryParameter("serviceId", true, stringSchema()), queryParameter("source", true, stringSchema()), queryParameter("reason", false, stringSchema()))
}
