package api

import (
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/company/service-registry/internal/buildinfo"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/contract"
	"github.com/company/service-registry/internal/discovery"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/httpaccess"
	"github.com/company/service-registry/internal/problem"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
)

func RegisterOpenAPI(mux *http.ServeMux, wrap func(http.Handler) http.Handler) {
	openAPI := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(openAPISpec)
	})
	swagger := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(swaggerHTML))
	})
	mux.Handle("/openapi.json", wrap(openAPI))
	mux.Handle("/swagger", wrap(swagger))
}

var openAPISpec = buildPublicOpenAPI()

type schemaMap = map[string]any

func schemaRef(name string) schemaMap { return schemaMap{"$ref": "#/components/schemas/" + name} }
func stringSchema() schemaMap         { return schemaMap{"type": "string"} }
func objectSchema(properties schemaMap, required ...string) schemaMap {
	return schemaMap{"type": "object", "additionalProperties": false, "properties": properties, "required": required}
}
func arraySchema(items schemaMap) schemaMap { return schemaMap{"type": "array", "items": items} }
func dtoSchema(t reflect.Type) schemaMap {
	if t == reflect.TypeOf(time.Time{}) {
		return schemaMap{"type": "string", "format": "date-time"}
	}
	if t.Kind() == reflect.Pointer {
		s := dtoSchema(t.Elem())
		s["nullable"] = true
		return s
	}
	switch t.Kind() {
	case reflect.String:
		return stringSchema()
	case reflect.Bool:
		return schemaMap{"type": "boolean"}
	case reflect.Int, reflect.Int32, reflect.Int64:
		return schemaMap{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return schemaMap{"type": "number"}
	case reflect.Slice:
		s := arraySchema(dtoSchema(t.Elem()))
		s["nullable"] = true
		return s
	case reflect.Map:
		return schemaMap{"type": "object", "additionalProperties": dtoSchema(t.Elem()), "nullable": true}
	case reflect.Struct:
		props := schemaMap{}
		required := []string{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" || tag == "" {
				continue
			}
			name := strings.Split(tag, ",")[0]
			props[name] = dtoSchema(f.Type)
			if !strings.Contains(tag, "omitempty") {
				required = append(required, name)
			}
		}
		return objectSchema(props, required...)
	}
	panic("unsupported public schema type: " + t.String())
}
func queryParameter(name string, required bool, schema schemaMap) schemaMap {
	return schemaMap{"name": name, "in": "query", "required": required, "schema": schema}
}
func publicSpecResponses(code, schema string) schemaMap {
	responses := schemaMap{}
	if code == "204" {
		responses[code] = schemaMap{"description": "Successful response with no content"}
	} else {
		responses[code] = schemaMap{"description": "Successful response", "content": schemaMap{"application/json": schemaMap{"schema": schemaRef(schema)}}}
	}
	for _, status := range []string{"400", "401", "403", "404", "409", "413", "415", "429", "500", "503"} {
		responses[status] = schemaMap{"description": "Problem Details with stable code", "content": schemaMap{"application/problem+json": schemaMap{"schema": schemaRef("ProblemDetails")}}}
	}
	return responses
}
func buildPublicOpenAPI() schemaMap {
	key := schemaMap{"type": "string", "minLength": 1, "maxLength": 128, "pattern": "^[A-Za-z0-9._-]+$"}
	stringMap := schemaMap{"type": "object", "additionalProperties": stringSchema(), "nullable": true}
	schemas := schemaMap{}
	for name, value := range map[string]any{"Registration": contract.Registration{}, "RegistrationResponse": publicRegistrationResponse{}, "Instance": publicInstance{}, "Endpoint": publicEndpoint{}, "Discovery": publicDiscoveryResponse{}, "HealthCheck": publicHealthCheck{}, "HealthResult": publicHealthResult{}, "ProblemDetails": problem.Details{}} {
		schemas[name] = dtoSchema(reflect.TypeOf(value))
	}
	registration := schemas["Registration"].(schemaMap)
	checkProps := schemas["HealthCheck"].(schemaMap)["properties"].(schemaMap)
	checkProps["type"] = schemaMap{"type": "string", "enum": []string{"http", "https", "tcp", "dns", "grpc", "grpc_health", "redis", "postgres", "mysql", "tls", "sql_server", "mongodb", "rabbitmq"}}
	checkProps["intervalSeconds"] = schemaMap{"type": "integer", "minimum": 1, "maximum": 86400, "default": 30}
	checkProps["timeoutSeconds"] = schemaMap{"type": "integer", "minimum": 1, "maximum": 300, "default": 5}
	checkProps["failuresBeforeUnhealthy"] = schemaMap{"type": "integer", "minimum": 1, "default": 3, "deprecated": true, "description": "Compatibility field; current health follows the latest completed result."}
	checkProps["successesBeforeHealthy"] = schemaMap{"type": "integer", "minimum": 1, "default": 2, "deprecated": true, "description": "Compatibility field; current health follows the latest completed result."}
	checkProps["id"] = schemaMap{"type": "string", "readOnly": true}
	createProps := maps.Clone(checkProps)
	delete(createProps, "id")
	schemas["HealthCheckCreate"] = objectSchema(createProps, "name", "endpoint", "type")
	schemas["Instance"].(schemaMap)["properties"].(schemaMap)["healthState"] = schemaMap{"type": "string", "enum": []string{"Healthy", "Unknown", "Degraded", "Unhealthy", "Disabled"}}
	registration["required"] = []string{"instance"}
	registration["anyOf"] = []schemaMap{{"required": []string{"environment"}}, {"required": []string{"environments"}}}
	rp := registration["properties"].(schemaMap)
	rp["environment"] = key
	rp["environments"] = schemaMap{"type": "array", "items": key, "minItems": 1, "maxItems": 256, "uniqueItems": true, "description": "Complete environment membership by key. The first key selects the registration scope when environment is omitted."}
	rp["mode"] = schemaMap{"type": "string", "enum": []string{"upsert"}, "default": "upsert"}
	rp["replaceEndpoints"] = schemaMap{"type": "boolean", "default": false}
	kindEnum := []string{"HTTP", "HTTPS", "GRPC", "POSTGRES", "REDIS", "TCP", "UDP", "CUSTOM", "AMQP", "AMQPS"}
	schemas["EndpointKind"] = schemaMap{"type": "string", "enum": kindEnum, "description": "The endpoint kind describes the semantic type of a registered endpoint. It does not necessarily correspond to a URI scheme."}
	ep := rp["endpoints"].(schemaMap)["items"].(schemaMap)["properties"].(schemaMap)
	ep["port"] = schemaMap{"type": "integer", "minimum": 1, "maximum": 65535, "nullable": true}
	ep["kind"] = schemaRef("EndpointKind")
	ep["name"] = key
	ep["path"] = schemaMap{"type": "string", "nullable": true, "description": "Optional HTTP/HTTPS path without query, fragment or authority. Non-HTTP kinds require empty or omitted path; incompatible values are validation errors."}
	ip := rp["instance"].(schemaMap)["properties"].(schemaMap)
	ip["name"] = key
	ip["primary"] = schemaMap{"type": "boolean", "nullable": true, "description": "Administrator-only assignment. Applies to the registration environment unless primaryAllEnvironments is true. Omit to preserve existing assignments."}
	ip["primaryAllEnvironments"] = schemaMap{"type": "boolean", "default": false, "description": "Apply the supplied primary state to every final membership in the same transaction. Requires primary."}
	ip["address"] = schemaMap{"type": "string", "description": "Bare DNS hostname, IPv4 or IPv6. URI schemes, embedded ports, credentials, query, fragment and paths are rejected.", "nullable": true}
	registration["example"] = schemaMap{"environment": "stg", "instance": schemaMap{"name": "lynx-authentication.lynx", "address": "lynx-authentication.lynx"}, "endpoints": []any{schemaMap{"name": "default", "kind": "HTTP", "port": 81, "path": "/"}}}
	schemas["RegistrationEndpoint"] = rp["endpoints"].(schemaMap)["items"]
	schemas["DiscoveryEndpoint"] = objectSchema(schemaMap{"name": key, "kind": schemaRef("EndpointKind"), "port": schemaMap{"type": "integer", "minimum": 1, "maximum": 65535}, "path": schemaMap{"type": "string", "description": "Optional resource path. Supported only by endpoint kinds whose capability model includes path semantics, such as HTTP and HTTPS."}, "primary": schemaMap{"type": "boolean"}, "enabled": schemaMap{"type": "boolean"}}, "name", "kind", "port", "primary", "enabled")
	schemas["DiscoveryInstance"] = objectSchema(schemaMap{"name": key, "address": schemaMap{"type": "string", "description": "Hostname or IP address. URI schemes are not accepted."}, "healthState": schemaMap{"type": "string", "enum": []string{"Healthy", "Unknown", "Degraded", "Unhealthy", "Disabled"}}, "primary": schemaMap{"type": "boolean", "description": "Primary instance in the requested environment."}}, "name", "address")
	schemas["Resolve"] = objectSchema(schemaMap{"service": stringSchema(), "environment": stringSchema(), "instance": schemaRef("DiscoveryInstance"), "endpoint": schemaRef("DiscoveryEndpoint"), "resolvedValue": schemaMap{"type": "string", "description": "Convenience value: HTTP, HTTPS, AMQP or AMQPS URI, otherwise host:port. Structured instance and endpoint fields are authoritative."}}, "service", "environment", "instance", "endpoint")
	healthStatus := schemaMap{"type": "string", "enum": []string{"Healthy", "Degraded", "Unhealthy", "Unknown", "Disabled"}}
	discoveryStatuses := []string{"RECENT", "IDLE", "INACTIVE", "NEVER_DISCOVERED"}
	schemas["DiscoveryInsights"] = objectSchema(schemaMap{
		"trackingEnabled":  schemaMap{"type": "boolean"},
		"lastDiscoveredAt": schemaMap{"type": "string", "format": "date-time", "nullable": true, "description": "Last persisted successful resolution in the visible scope, in UTC."},
		"discoveryCount":   schemaMap{"type": "string", "pattern": "^[0-9]+$", "description": "Nonnegative 64-bit counter encoded as decimal text."},
		"activityStatus":   schemaMap{"type": "string", "enum": []any{"RECENT", "IDLE", "INACTIVE", "NEVER_DISCOVERED", nil}, "nullable": true, "description": "Derived from the configured thresholds. Null when tracking is disabled and no history is recorded."},
		"consumerInsights": schemaRef("ConsumerInsights"),
	}, "trackingEnabled", "lastDiscoveredAt", "discoveryCount", "activityStatus")
	schemas["ConsumerInsights"] = dtoSchema(reflect.TypeOf(consumerInsightsDTO{}))
	counter := schemaMap{"type": "string", "pattern": "^[0-9]+$", "description": "Nonnegative 64-bit counter encoded as decimal text."}
	for _, name := range []string{"identifiedDiscoveryCount", "unidentifiedDiscoveryCount", "unattributedDiscoveryCount", "historicalUnclassifiedDiscoveryCount"} {
		schemas["ConsumerInsights"].(schemaMap)["properties"].(schemaMap)[name] = counter
	}
	dateTime := schemaMap{"type": "string", "format": "date-time"}
	trust := schemaMap{"type": "string", "enum": []string{"SELF_REPORTED"}}
	classification := schemaMap{"type": "string", "enum": []string{"REGISTERED", "EXTERNAL"}}
	schemas["IncomingConsumerRelationship"] = objectSchema(schemaMap{
		"consumerName": key, "consumerNamespace": stringSchema(), "consumerType": classification,
		"registeredServiceId": stringSchema(), "displayName": stringSchema(), "category": schemaRef("ServiceCategoryIdentity"), "firstDiscoveredAt": dateTime, "lastDiscoveredAt": dateTime,
		"discoveryCount": counter, "identityTrust": trust,
	}, "consumerName", "consumerNamespace", "consumerType", "firstDiscoveredAt", "lastDiscoveredAt", "discoveryCount", "identityTrust")
	schemas["OutgoingConsumerRelationship"] = objectSchema(schemaMap{
		"serviceId": stringSchema(), "serviceName": key, "displayName": stringSchema(), "category": schemaRef("ServiceCategoryIdentity"),
		"firstDiscoveredAt": dateTime, "lastDiscoveredAt": dateTime, "discoveryCount": counter, "identityTrust": trust,
	}, "serviceId", "serviceName", "displayName", "firstDiscoveredAt", "lastDiscoveredAt", "discoveryCount", "identityTrust")
	for page, item := range map[string]string{"IncomingConsumerPage": "IncomingConsumerRelationship", "OutgoingConsumerPage": "OutgoingConsumerRelationship"} {
		schemas[page] = objectSchema(schemaMap{"items": arraySchema(schemaRef(item)), "discoveryInsights": schemaRef("DiscoveryInsights"),
			"totals":     objectSchema(schemaMap{"registered": schemaMap{"type": "integer"}, "external": schemaMap{"type": "integer"}, "discoveries": counter}, "registered", "external", "discoveries"),
			"pagination": objectSchema(schemaMap{"page": schemaMap{"type": "integer"}, "pageSize": schemaMap{"type": "integer"}, "total": schemaMap{"type": "integer"}}, "page", "pageSize", "total"),
		}, "items", "pagination", "discoveryInsights")
	}
	categoryIdentity := schemaMap{"id": key, "key": key, "name": stringSchema(), "iconKey": schemaMap{"type": "string", "enum": storage.CategoryIcons}, "colorKey": schemaMap{"type": "string", "enum": storage.CategoryColors}}
	schemas["ServiceCategoryIdentity"] = objectSchema(categoryIdentity, "id", "key", "name", "iconKey", "colorKey")
	categoryGroup := schemaMap{"count": schemaMap{"type": "integer", "minimum": 1}}
	for k, v := range categoryIdentity {
		categoryGroup[k] = v
	}
	schemas["ServiceCategoryGroup"] = objectSchema(categoryGroup, "id", "key", "name", "iconKey", "colorKey", "count")
	categoryProperties := schemaMap{}
	for k, v := range categoryIdentity {
		categoryProperties[k] = v
	}
	categoryProperties["description"] = stringSchema()
	categoryProperties["isSystem"] = schemaMap{"type": "boolean"}
	categoryProperties["serviceCount"] = schemaMap{"type": "integer", "minimum": 0}
	categoryProperties["createdAt"], categoryProperties["updatedAt"] = dateTime, dateTime
	schemas["ServiceCategory"] = objectSchema(categoryProperties, "id", "key", "name", "iconKey", "colorKey", "description", "isSystem", "serviceCount", "createdAt", "updatedAt")
	schemas["ServiceCategoryList"] = objectSchema(schemaMap{"categories": arraySchema(schemaRef("ServiceCategory")), "nextPageToken": stringSchema(),
		"iconKeys": arraySchema(categoryIdentity["iconKey"].(schemaMap)), "colorKeys": arraySchema(categoryIdentity["colorKey"].(schemaMap))}, "categories", "nextPageToken", "iconKeys", "colorKeys")
	categoryDraft := func() schemaMap {
		return schemaMap{"name": schemaMap{"type": "string", "minLength": 1, "maxLength": 80},
			"description": schemaMap{"type": "string", "maxLength": 500}, "iconKey": categoryIdentity["iconKey"], "colorKey": categoryIdentity["colorKey"]}
	}
	createCategory := categoryDraft()
	createCategory["key"] = key
	updateCategory := categoryDraft()
	updateCategory["expectedUpdatedAt"] = dateTime
	schemas["ServiceCategoryCreate"] = objectSchema(createCategory, "name", "iconKey", "colorKey")
	schemas["ServiceCategoryUpdate"] = objectSchema(updateCategory, "name", "iconKey", "colorKey")
	schemas["AssignCategory"] = objectSchema(schemaMap{"categoryId": key}, "categoryId")
	bulkFilter := objectSchema(schemaMap{"environment": key, "search": stringSchema(), "tag": stringSchema(), "health": stringSchema(),
		"discoveryActivity": stringSchema(), "categoryIds": arraySchema(key)})
	schemas["BulkAssignCategory"] = objectSchema(schemaMap{"categoryId": key, "serviceIds": arraySchema(key), "filter": bulkFilter, "expectedCount": schemaMap{"type": "integer", "minimum": 1, "maximum": 10000}}, "categoryId")
	schemas["CategoryAssignmentResult"] = objectSchema(schemaMap{"updated": schemaMap{"type": "integer", "minimum": 0}}, "updated")
	schemas["CategoryDeletionResult"] = objectSchema(schemaMap{"reassigned": schemaMap{"type": "integer", "minimum": 0}}, "reassigned")
	schemas["Service"] = objectSchema(schemaMap{"id": stringSchema(), "name": key, "displayName": stringSchema(), "description": stringSchema(), "tags": stringMap, "metadata": stringMap, "healthStatus": healthStatus, "discoveryInsights": schemaRef("DiscoveryInsights"), "categoryId": key, "category": schemaRef("ServiceCategoryIdentity")}, "id", "name", "displayName", "description", "tags", "metadata", "healthStatus", "discoveryInsights", "categoryId", "category")
	schemas["HealthStatusSnapshot"] = objectSchema(schemaMap{"services": schemaMap{"type": "object", "additionalProperties": healthStatus}, "instances": schemaMap{"type": "object", "additionalProperties": healthStatus}, "monitored": schemaMap{"type": "object", "additionalProperties": schemaMap{"type": "boolean"}}}, "services", "instances", "monitored")
	for _, field := range []string{"configuredChecks", "enabledChecks", "activeChecks"} {
		schemas["HealthStatusSnapshot"].(schemaMap)["properties"].(schemaMap)[field] = schemaMap{"type": "object", "additionalProperties": schemaMap{"type": "integer", "minimum": 0}}
	}
	schemas["HealthStatusSnapshot"].(schemaMap)["properties"].(schemaMap)["serviceMonitoring"] = schemaMap{"type": "object", "additionalProperties": objectSchema(schemaMap{
		"state":     schemaMap{"type": "string", "enum": []string{"Healthy", "Degraded", "Unhealthy", "Unknown", "Not monitored", "Disabled"}},
		"monitored": schemaMap{"type": "boolean", "description": "The service has at least one applicable active check."},
	}, "state", "monitored")}
	schemas["ServiceCreate"] = objectSchema(schemaMap{"name": key, "displayName": stringSchema(), "description": stringSchema(), "tags": stringMap, "metadata": stringMap, "categoryId": key}, "name")
	schemas["EnvironmentCreate"] = objectSchema(schemaMap{"key": key, "name": stringSchema(), "description": stringSchema(), "tags": stringMap}, "key")
	schemas["Environment"] = objectSchema(schemaMap{"id": stringSchema(), "key": key, "name": stringSchema(), "description": stringSchema(), "enabled": schemaMap{"type": "boolean"}, "tier": stringSchema(), "tags": stringMap, "createdAt": schemaMap{"type": "string", "format": "date-time"}, "updatedAt": schemaMap{"type": "string", "format": "date-time"}}, "id", "key", "name", "enabled")
	schemas["Pagination"] = objectSchema(schemaMap{"nextPageToken": stringSchema(), "totalSize": schemaMap{"type": "integer"}})
	for name, item := range map[string]string{"Services": "Service", "Environments": "Environment", "Instances": "Instance", "Endpoints": "Endpoint", "Checks": "HealthCheck", "Results": "HealthResult"} {
		field := strings.ToLower(name)
		props := schemaMap{field: arraySchema(schemaRef(item)), "nextPageToken": stringSchema()}
		if name == "Services" {
			props["totalSize"] = schemaMap{"type": "integer", "minimum": 0}
			props["categoryCounts"] = schemaMap{"type": "object", "additionalProperties": schemaMap{"type": "integer", "minimum": 0}}
			props["categoryGroups"] = arraySchema(schemaRef("ServiceCategoryGroup"))
			props["pagination"] = schemaRef("Pagination")
		}
		if name == "Instances" || name == "Endpoints" {
			props["service"] = stringSchema()
			props["environment"] = stringSchema()
		}
		if name == "Endpoints" {
			props["instance"] = stringSchema()
		}
		if name == "Environments" {
			props["pagination"] = schemaRef("Pagination")
		}
		if name == "Services" {
			props["pagination"] = schemaRef("Pagination")
		}
		schemas[name] = objectSchema(props, field)
	}
	schemas["HealthRun"] = objectSchema(schemaMap{"check": stringSchema(), "instance": stringSchema(), "success": schemaMap{"type": "boolean"}, "timestamp": schemaMap{"type": "string", "format": "date-time"}, "healthState": stringSchema(), "evidence": schemaRef("HealthEvidence")}, "check", "instance", "success", "timestamp", "healthState")
	paths := schemaMap{}
	add := func(path, method, summary, capability, response, code, body string, environment, pagination bool) {
		params := []any{}
		for _, part := range strings.Split(path, "/") {
			if strings.HasPrefix(part, "{") {
				params = append(params, schemaMap{"name": strings.Trim(part, "{}"), "in": "path", "required": true, "schema": key})
			}
		}
		if environment {
			params = append(params, queryParameter("environment", true, key))
		}
		if pagination {
			params = append(params, queryParameter("pageSize", false, schemaMap{"type": "integer", "minimum": 1, "maximum": 200, "default": 50}), queryParameter("pageToken", false, stringSchema()))
		}
		op := schemaMap{"summary": summary, "description": "Requires " + capability + ". Environment restrictions are enforced by the backend before pagination.", "x-capability": capability, "tags": []string{"PUBLIC"}, "parameters": params, "responses": publicSpecResponses(code, response)}
		if body != "" {
			op["requestBody"] = schemaMap{"required": true, "content": schemaMap{"application/json": schemaMap{"schema": schemaRef(body)}}}
		}
		if paths[path] == nil {
			paths[path] = schemaMap{}
		}
		paths[path].(schemaMap)[method] = op
	}
	addSecretContracts(schemas, add)
	addNetworkContracts(schemas, paths, add)
	operationalValue := dtoSchema(reflect.TypeOf(storage.OperationalValue{}))
	operationalProperty := dtoSchema(reflect.TypeOf(config.OperationalProperty{}))
	maps.Copy(operationalValue["properties"].(schemaMap), operationalProperty["properties"].(schemaMap))
	operationalValue["required"] = append(operationalValue["required"].([]string), operationalProperty["required"].([]string)...)
	schemas["OperationalSetting"] = operationalValue
	schemas["OperationalSettings"] = objectSchema(schemaMap{"revision": schemaMap{"type": "integer"}, "canEdit": schemaMap{"type": "boolean"}, "items": arraySchema(schemaRef("OperationalSetting"))}, "revision", "canEdit", "items")
	add(operationalPath, "get", "Read effective, pending, and bootstrap Core settings", "settings.read", "OperationalSettings", "200", "", false, false)
	schemas["EnvironmentDeletionReview"] = dtoSchema(reflect.TypeOf(storage.EnvironmentDeletionReview{}))
	schemas["EnvironmentDeletionInput"] = dtoSchema(reflect.TypeOf(storage.EnvironmentDeletionInput{}))
	add("/api/v1/environments/{id}/deletion", "get", "Review transfer conflicts and retained environment history; unrestricted human administrator only", "admin", "EnvironmentDeletionReview", "200", "", false, false)
	paths["/api/v1/environments/{id}/deletion"].(schemaMap)["get"].(schemaMap)["parameters"] = []any{schemaMap{"name": "id", "in": "path", "required": true, "schema": stringSchema()}, queryParameter("destinationId", false, stringSchema())}
	add("/api/v1/environments/{id}/delete", "post", "Atomically reassign registry relationships and soft-delete a reviewed environment; exact name confirmation required", "admin", "EnvironmentDeletionReview", "200", "EnvironmentDeletionInput", false, false)
	schemas["AgentDeletion"] = dtoSchema(reflect.TypeOf(agentDeletionInput{}))
	schemas["AgentDeletion"].(schemaMap)["properties"].(schemaMap)["expectedCheck"] = stringSchema()
	schemas["AgentRename"] = objectSchema(schemaMap{"name": stringSchema(), "environmentIds": arraySchema(stringSchema()), "expectedEnvironmentIds": arraySchema(stringSchema())}, "name")
	schemas["Agent"] = dtoSchema(reflect.TypeOf(storage.AgentView{}))
	schemas["AgentTestInput"] = objectSchema(schemaMap{"healthCheckId": stringSchema()})
	schemas["AgentTestJob"] = objectSchema(schemaMap{"id": stringSchema(), "state": stringSchema()}, "id", "state")
	schemas["AgentObservation"] = dtoSchema(reflect.TypeOf(storage.AgentObservation{}))
	schemas["AgentHistory"] = arraySchema(schemaRef("AgentObservation"))
	add(agentsAPI+"/{id}", "get", "Read the scoped Agent identity, heartbeat and execution readiness", "agents.read", "Agent", "200", "", false, false)
	add(agentsAPI+"/{id}/test", "post", "Queue the current assigned check on this Agent without a Core fallback", "agents.assign", "AgentTestJob", "202", "AgentTestInput", false, false)
	add(agentsAPI+"/{id}/history", "get", "Read scoped Agent test and scheduled execution observations", "agents.read", "AgentHistory", "200", "", false, false)
	add(agentsAPI+"/{id}", "put", "Update a scoped agent name or its explicit environment grants", "agents.manage", "", "204", "AgentRename", false, false)
	add(agentsAPI+"/{id}", "delete", "Remove an unassigned agent and invalidate its credentials while preserving check history", "agents.manage and agents.revoke", "", "204", "AgentDeletion", false, false)
	agentOperations := paths[agentsAPI+"/{id}"].(schemaMap)
	agentOperations["put"].(schemaMap)["responses"].(schemaMap)["204"] = schemaMap{"description": "Agent renamed"}
	agentOperations["delete"].(schemaMap)["responses"].(schemaMap)["204"] = schemaMap{"description": "Agent deleted from operational inventory"}
	mergeStatusSchema := func(base, extension schemaMap) schemaMap {
		properties := base["properties"].(schemaMap)
		for key, value := range extension["properties"].(schemaMap) {
			properties[key] = value
		}
		required, _ := base["required"].([]string)
		extra, _ := extension["required"].([]string)
		return objectSchema(properties, append(required, extra...)...)
	}
	schemas["PublicServiceStatus"] = mergeStatusSchema(dtoSchema(reflect.TypeOf(statusOverview{})), dtoSchema(reflect.TypeOf(publicStatusDTO{})))
	internalSchema := mergeStatusSchema(dtoSchema(reflect.TypeOf(statusOverview{})), dtoSchema(reflect.TypeOf(internalStatusDTO{})))
	internalItem := mergeStatusSchema(dtoSchema(reflect.TypeOf(storage.StatusItem{})), dtoSchema(reflect.TypeOf(storage.InternalStatusItem{})))
	internalSchema["properties"].(schemaMap)["items"] = arraySchema(internalItem)
	schemas["InternalServiceStatus"] = internalSchema
	schemas["PublicStatusSettings"] = dtoSchema(reflect.TypeOf(storage.PublicStatusSettings{}))
	statusSettingsView := dtoSchema(reflect.TypeOf(storage.PublicStatusSettings{}))
	statusSettingsView["properties"].(schemaMap)["publicUrl"] = schemaMap{"type": "string", "format": "uri", "readOnly": true}
	schemas["PublicStatusConfiguration"] = statusSettingsView
	schemas["StatusVisibility"] = dtoSchema(reflect.TypeOf(storage.StatusVisibility{}))
	schemas["StatusCatalog"] = objectSchema(schemaMap{"items": arraySchema(dtoSchema(reflect.TypeOf(storage.StatusCatalogItem{})))}, "items")
	schemas["StatusDraft"] = objectSchema(schemaMap{"settings": schemaRef("PublicStatusSettings"), "public": schemaMap{"type": "boolean"}}, "settings", "public")
	httpSchema := dtoSchema(reflect.TypeOf(httpAPIView{}))
	httpProps := httpSchema["properties"].(schemaMap)
	for k, v := range dtoSchema(reflect.TypeOf(httpaccess.Policy{}))["properties"].(schemaMap) {
		httpProps[k] = v
	}
	modeSchema := schemaMap{"type": "string", "enum": []string{httpaccess.PrivateOnly, httpaccess.PrivateAndShared}}
	httpProps["sourceNetworkMode"] = modeSchema
	httpSchema["required"] = append(httpSchema["required"].([]string), "revision", "allowHttp", "allowedHttpNetworks", "sourceNetworkMode")
	schemas["HTTPAPIPolicy"] = httpSchema
	schemas["HTTPAPINetworkValidation"] = objectSchema(schemaMap{"allowedHttpNetworks": arraySchema(stringSchema()),
		"sourceNetworkMode": modeSchema, "sourceNetworks": arraySchema(dtoSchema(reflect.TypeOf(httpaccess.SourceNetwork{})))},
		"allowedHttpNetworks", "sourceNetworkMode", "sourceNetworks")
	add(httpAPIPath+"/validate", "post", "Validate and canonicalize source networks without applying changes", "admin", "HTTPAPINetworkValidation", "200", "HTTPAPINetworkInput", false, false)
	schemas["HTTPAPIPolicyChange"] = objectSchema(schemaMap{"revision": schemaMap{"type": "integer", "minimum": 1}, "allowHttp": schemaMap{"type": "boolean"}, "allowedHttpNetworks": arraySchema(stringSchema()), "sourceNetworkMode": modeSchema, "confirmed": schemaMap{"type": "boolean"}}, "revision", "allowHttp", "allowedHttpNetworks")
	schemas["HTTPAPINetworkInput"] = maps.Clone(schemas["HTTPAPIPolicyChange"].(schemaMap))
	schemas["HTTPAPINetworkInput"].(schemaMap)["required"] = []string{"allowedHttpNetworks"}
	add(httpAPIPath, "get", "Read effective inbound HTTP source policy and local listener capability", "admin", "HTTPAPIPolicy", "200", "", false, false)
	add(httpAPIPath, "put", "Atomically replace inbound HTTP source policy at its current revision", "admin", "HTTPAPIPolicy", "200", "HTTPAPIPolicyChange", false, false)
	schemas["SecretGroup"] = dtoSchema(reflect.TypeOf(storage.SecretGroup{}))
	schemas["SecretGroupInput"] = dtoSchema(reflect.TypeOf(storage.SecretGroup{}))
	schemas["SecretGroupInput"].(schemaMap)["required"] = []string{"name", "enabled", "references"}
	referenceInput := objectSchema(schemaMap{"id": stringSchema(), "alias": stringSchema(), "mappingId": stringSchema()}, "id", "alias")
	schemas["SecretGroupInput"].(schemaMap)["properties"].(schemaMap)["references"] = arraySchema(referenceInput)
	schemas["SecretGroupUpdate"] = dtoSchema(reflect.TypeOf(storage.SecretGroup{}))
	schemas["SecretGroupUpdate"].(schemaMap)["required"] = []string{"name", "enabled", "references", "revision"}
	schemas["SecretGroupUpdate"].(schemaMap)["properties"].(schemaMap)["references"] = arraySchema(referenceInput)
	schemas["SecretGroupDelete"] = dtoSchema(reflect.TypeOf(storage.SecretGroup{}))
	schemas["SecretGroupDelete"].(schemaMap)["required"] = []string{"revision"}
	schemas["SecretGroups"] = objectSchema(schemaMap{"items": arraySchema(schemaRef("SecretGroup")), "nextPageToken": stringSchema()}, "items", "nextPageToken")
	schemas["SecretGroupTest"] = objectSchema(schemaMap{"environmentId": stringSchema(), "testEnvironmentId": stringSchema(),
		"referenceIds": schemaMap{"type": "array", "items": stringSchema(), "minItems": 1, "maxItems": 256}})
	schemas["SecretGroupDraftTest"] = objectSchema(schemaMap{"environmentId": stringSchema(), "environmentIds": arraySchema(stringSchema()),
		"testEnvironmentId": stringSchema(), "references": arraySchema(referenceInput)}, "references")
	schemas["SecretMappingResult"] = dtoSchema(reflect.TypeOf(secrets.MappingVerification{}))
	schemas["SecretRetrievalResults"] = objectSchema(schemaMap{"items": arraySchema(schemaRef("SecretMappingResult")),
		"resolved": schemaMap{"type": "integer"}, "total": schemaMap{"type": "integer"}}, "items", "resolved", "total")
	add(secretGroupsPath, "get", "List reusable secret groups (global human administrator)", "admin", "SecretGroups", "200", "", false, true)
	add(secretGroupsPath, "post", "Create a collection of registered secrets", "admin", "SecretGroup", "200", "SecretGroupInput", false, false)
	add(secretGroupsPath+"/{id}", "put", "Atomically update the complete group at its revision", "admin", "SecretGroup", "200", "SecretGroupUpdate", false, false)
	add(secretGroupsPath+"/{id}", "delete", "Remove an unused secret group", "admin", "SecretGroup", "200", "SecretGroupDelete", false, false)
	add(secretGroupsPath+"/test", "post", "Verify draft group mappings without persisting a group", "admin and secrets.use", "SecretRetrievalResults", "200", "SecretGroupDraftTest", false, false)
	add(secretGroupsPath+"/{id}/test", "post", "Verify registered group mappings and return value-free statuses", "admin and secrets.use", "SecretRetrievalResults", "200", "SecretGroupTest", false, false)
	add(statusSettingsPath+"/catalog", "get", "List authorized monitored checks for composition", "admin", "StatusCatalog", "200", "", false, false)
	add(statusSettingsPath+"/preview", "post", "Preview an authenticated unsaved composition; public projection is sanitized", "admin", "PublicServiceStatus", "200", "StatusDraft", false, false)
	paths[statusSettingsPath+"/preview"].(schemaMap)["post"].(schemaMap)["responses"] = schemaMap{"200": schemaMap{"description": "Draft public or internal projection, according to public input.", "content": schemaMap{"application/json": schemaMap{"schema": schemaMap{"oneOf": []any{schemaRef("PublicServiceStatus"), schemaRef("InternalServiceStatus")}}}}}}

	add(publicStatusPath, "get", "Read the explicitly published Service Status", "", "PublicServiceStatus", "200", "", false, false)
	publicStatusOp := paths[publicStatusPath].(schemaMap)["get"].(schemaMap)
	publicStatusOp["security"] = []any{}
	delete(publicStatusOp, "x-capability")
	publicStatusOp["description"] = "Available anonymously when enabled. The optional range changes only the history window. Responses are not cacheable."
	statusRangeParameter := queryParameter("range", false, schemaMap{"type": "string", "enum": []string{"1h", "6h", "24h", "7d", "30d", "90d"}})
	publicStatusOp["parameters"] = []any{statusRangeParameter}
	add(internalStatusPath, "get", "Read Service Status within the authenticated scope", "health.read", "InternalServiceStatus", "200", "", false, false)
	paths[internalStatusPath].(schemaMap)["get"].(schemaMap)["parameters"] = []any{
		statusRangeParameter,
		queryParameter("days", false, schemaMap{"type": "integer", "enum": []int{7, 30, 90}}),
		queryParameter("layout", false, schemaMap{"type": "string", "enum": []string{"configured", "all"}}),
		queryParameter("environmentId", false, stringSchema()), queryParameter("categoryId", false, stringSchema()),
		queryParameter("checkId", false, schemaMap{"type": "string", "description": "Scope to a single authorized check. Requires layout=all."}),
		queryParameter("search", false, schemaMap{"type": "string", "maxLength": 160}),
	}
	add(statusSettingsPath, "get", "Read Service Status configuration", "admin", "PublicStatusConfiguration", "200", "", false, false)
	add(statusSettingsPath, "put", "Update Service Status configuration with revision control", "admin", "PublicStatusConfiguration", "200", "PublicStatusSettings", false, false)
	add(statusSettingsPath+"/preview", "get", "Preview the published projection as an administrator", "admin", "PublicServiceStatus", "200", "", false, false)
	paths[statusSettingsPath+"/preview"].(schemaMap)["get"].(schemaMap)["parameters"] = []any{statusRangeParameter}
	add(statusSettingsPath+"/checks/{id}", "get", "Read an existing check's status visibility", "admin", "StatusVisibility", "200", "", false, false)
	add(statusSettingsPath+"/checks/{id}", "put", "Change visibility or approve public publication at the current check revision", "admin", "StatusVisibility", "200", "StatusVisibility", false, false)

	schemas["ApplicationBuild"] = dtoSchema(reflect.TypeOf(buildinfo.Info{}))
	add("/version", "get", "Read the running Core build identity", "read", "ApplicationBuild", "200", "", false, false)
	paths["/version"].(schemaMap)["get"].(schemaMap)["description"] = "Requires authentication and read scope. Returns build metadata only."
	add("/api/v1/services", "get", "List Services", "registry.read", "Services", "200", "", false, true)
	add("/api/v1/health/status", "get", "Read current Service and Instance health snapshot", "health.read", "HealthStatusSnapshot", "200", "", false, false)
	paths["/api/v1/health/status"].(schemaMap)["get"].(schemaMap)["parameters"] = []any{queryParameter("environment", false, key)}
	schemas["ServiceMonitoringOverview"] = dtoSchema(reflect.TypeOf(storage.ServiceMonitoringOverview{}))
	add("/api/v1/health/service-overview", "get", "Read compact monitoring observations for a service", "health.read", "ServiceMonitoringOverview", "200", "", false, false)
	overviewOp := paths["/api/v1/health/service-overview"].(schemaMap)["get"].(schemaMap)
	overviewOp["parameters"] = append(overviewOp["parameters"].([]any), queryParameter("serviceId", true, key), queryParameter("environmentId", false, key))
	schemas["HealthProviderCatalogue"] = objectSchema(schemaMap{"providers": arraySchema(dtoSchema(reflect.TypeOf(health.Definition{}))), "technologies": arraySchema(dtoSchema(reflect.TypeOf(health.Technology{}))), "minimumTLSMode": stringSchema(), "externalAuthenticationAvailable": schemaMap{"type": "boolean"}, "directAuthenticationAvailable": schemaMap{"type": "boolean"}, "directCredentialSettingsFields": arraySchema(stringSchema())}, "providers", "technologies")
	schemas["HealthDiagnostic"] = dtoSchema(reflect.TypeOf(health.Diagnostic{}))
	schemas["HealthEvidence"] = dtoSchema(reflect.TypeOf(health.Evidence{}))
	schemas["HealthEvidence"].(schemaMap)["description"] = "Evidence obtained during execution. Check outcome evaluates the requested objective. Operational health is assessed independently. Legacy results without evidence omit this object."
	schemas["HealthDiagnostic"].(schemaMap)["properties"].(schemaMap)["evidence"] = schemaRef("HealthEvidence")
	schemas["HealthPreview"] = objectSchema(schemaMap{"status": healthStatus, "reasonCode": stringSchema(), "message": stringSchema(),
		"durationMs": schemaMap{"type": "integer"}, "executionSource": stringSchema(), "verificationLevel": stringSchema(), "checkedAt": dateTime, "diagnostics": schemaRef("HealthDiagnostic"), "evidence": schemaRef("HealthEvidence")},
		"status", "reasonCode", "message", "durationMs", "executionSource", "verificationLevel", "checkedAt")
	schemas["HealthPreviewInput"] = dtoSchema(reflect.TypeOf(healthPreviewInput{}))
	directInput := objectSchema(schemaMap{
		"username": schemaMap{"type": "string", "writeOnly": true, "maxLength": 256},
		"secret":   schemaMap{"type": "string", "writeOnly": true, "minLength": 1, "maxLength": 4096},
	}, "secret")
	schemas["HealthDirectCredentialInput"] = directInput
	previewProps := schemas["HealthPreviewInput"].(schemaMap)["properties"].(schemaMap)
	previewProps["directCredentials"] = schemaRef("HealthDirectCredentialInput")
	previewProps["agentId"] = schemaMap{"type": "string", "format": "uuid", "description": "Required for explicit Agent execution. The Agent must have a matching local definition."}
	previewProps["executionSource"] = schemaMap{"type": "string", "enum": []string{"Core", "Agent"}, "description": "Select the executor. With a saved check ID, omission uses its persisted assignment."}
	schemas["HealthCredentialStatus"] = objectSchema(schemaMap{"configured": schemaMap{"type": "boolean"}}, "configured")
	schemas["HealthReporterBinding"] = objectSchema(schemaMap{"applicationKeyId": key, "instanceId": key, "targetServiceIds": arraySchema(key), "evidenceTtlSeconds": schemaMap{"type": "integer", "minimum": 60, "maximum": 3600}}, "applicationKeyId", "instanceId")
	observation := dtoSchema(reflect.TypeOf(storage.Observation{}))
	schemas["HealthReport"] = objectSchema(schemaMap{"reporterService": key, "reporterInstance": key, "environment": key, "observedAt": dateTime, "checks": arraySchema(observation)},
		"reporterService", "reporterInstance", "environment", "observedAt", "checks")
	schemas["HealthReportReceipt"] = objectSchema(schemaMap{"accepted": schemaMap{"type": "integer"}, "ignored": schemaMap{"type": "integer"}}, "accepted", "ignored")
	observedRecord := dtoSchema(reflect.TypeOf(storage.Observation{}))
	observed := observedRecord["properties"].(schemaMap)
	for _, field := range []string{"observedAt", "receivedAt", "expiresAt"} {
		observed[field] = dateTime
	}
	for _, field := range []string{"reporterService", "reporterInstance", "environment", "executionSource", "evidenceSource", "operationalHealth", "freshness", "diagnosticMessage"} {
		observed[field] = stringSchema()
	}
	observed["expired"] = schemaMap{"type": "boolean"}
	schemas["HealthObservations"] = objectSchema(schemaMap{"items": arraySchema(observedRecord)}, "items")
	policy := dtoSchema(reflect.TypeOf(storage.HealthPolicy{}))
	policyProps := policy["properties"].(schemaMap)
	delete(policyProps, "id")
	policyProps["instanceId"] = key
	schemas["HealthPolicyInput"] = objectSchema(policyProps, "instanceId", "name", "type", "enabled", "intervalSeconds", "timeoutSeconds", "failuresBeforeUnhealthy", "successesBeforeHealthy")
	schemas["HealthPolicyReceipt"] = objectSchema(schemaMap{"policy": dtoSchema(reflect.TypeOf(storage.HealthPolicy{})), "healthCheck": schemaMap{"type": "object", "description": "Materialized health check in the Connect JSON representation."}}, "policy", "healthCheck")
	add("/api/v1/health/providers", "get", "List configured health provider definitions", "health.read", "HealthProviderCatalogue", "200", "", false, false)
	add("/api/v1/health/test/run", "post", "Test a registered or direct target through Core or an authorized Agent without recording health", "health.execute", "HealthPreview", "200", "HealthPreviewInput", false, false)
	schemas["HealthCheckCatalog"] = dtoSchema(reflect.TypeOf(storage.HealthChecksQueryResult{}))
	add("/api/v1/health/checks", "get", "List current registered and direct health checks", "health.read", "HealthCheckCatalog", "200", "", false, false)
	checkCatalog := paths["/api/v1/health/checks"].(schemaMap)["get"].(schemaMap)
	sourceParameter := queryParameter("executionSource", false, schemaMap{"type": "string", "enum": []string{"Core", "Agent"}})
	checkCatalog["parameters"] = append(checkCatalog["parameters"].([]any), queryParameter("environmentId", false, key),
		queryParameter("checkId", false, key), queryParameter("serviceId", false, key), queryParameter("instanceId", false, key),
		queryParameter("endpointId", false, key), queryParameter("type", false, stringSchema()), sourceParameter,
		queryParameter("enabled", false, schemaMap{"type": "boolean"}), queryParameter("summary", false, schemaMap{"type": "boolean", "description": "Include counts across the other filters before applying monitorStatus."}),
		queryParameter("monitorStatus", false, schemaMap{"type": "string", "enum": []string{"healthy", "degraded", "unhealthy", "unknown", "pending", "disabled"}}),
		queryParameter("latestStatus", false, schemaMap{"type": "string", "enum": []string{"healthy", "degraded", "unhealthy", "unknown"}}),
		queryParameter("search", false, schemaMap{"type": "string", "maxLength": 256}),
		queryParameter("page", false, schemaMap{"type": "integer", "minimum": 1}), queryParameter("pageSize", false, schemaMap{"type": "integer", "enum": []int{25, 50, 100}}),
		queryParameter("targetSource", false, schemaMap{"type": "string", "enum": []string{"registered", "direct"}}))
	integer := schemaMap{"type": "integer", "minimum": 0}
	outcomes := objectSchema(schemaMap{"passed": integer, "failed": integer, "unknown": integer, "blocked": integer, "notExecuted": integer, "total": integer}, "passed", "failed", "unknown", "blocked", "notExecuted", "total")
	outcomes["description"] = "Outcome counts over all matching authorized records, independent of pagination."
	schemas["HealthExecutionHistory"] = objectSchema(schemaMap{"results": arraySchema(dtoSchema(reflect.TypeOf(storage.HealthResultRecord{}))), "nextPageToken": stringSchema(), "summary": outcomes}, "results", "nextPageToken", "summary")
	add("/api/v1/health/results", "get", "List authorized historical executions for registered and direct checks", "health.read", "HealthExecutionHistory", "200", "", false, false)
	history := paths["/api/v1/health/results"].(schemaMap)["get"].(schemaMap)
	history["parameters"] = append(history["parameters"].([]any), sourceParameter,
		queryParameter("checkId", false, key), queryParameter("environmentId", false, key), queryParameter("serviceId", false, key),
		queryParameter("instanceId", false, key), queryParameter("endpointId", false, key), queryParameter("type", false, stringSchema()),
		queryParameter("status", false, stringSchema()), queryParameter("outcome", false, stringSchema()), queryParameter("port", false, schemaMap{"type": "integer"}),
		queryParameter("from", false, dateTime), queryParameter("to", false, dateTime), queryParameter("search", false, stringSchema()),
		queryParameter("evidenceChecks", false, schemaMap{"type": "string", "description": "Comma-separated IDs of representative checks for a historical interval. Requires environmentId and inclusive from / exclusive to bounds."}),
		queryParameter("sort", false, schemaMap{"type": "string", "enum": []string{"newest", "oldest"}}),
		queryParameter("pageSize", false, schemaMap{"type": "integer", "minimum": 1, "maximum": 100}), queryParameter("pageToken", false, stringSchema()))
	add("/api/v1/security/health-credentials/{id}", "get", "Read direct health credential configuration status over native HTTPS", "admin", "HealthCredentialStatus", "200", "", false, false)
	add("/api/v1/security/health-credentials/{id}", "put", "Replace direct health credentials for the current destination over native HTTPS", "admin", "HealthCredentialStatus", "200", "HealthDirectCredentialInput", false, false)
	add("/api/v1/security/health-credentials/{id}", "delete", "Remove direct health credentials over native HTTPS", "admin", "HealthCredentialStatus", "200", "", false, false)
	add("/api/v1/health/reporter-bindings", "post", "Bind an application key to its reporting instance", "admin", "", "204", "HealthReporterBinding", false, false)
	add("/api/v1/health/reports", "post", "Submit sanitized reported health observations", "health.report", "HealthReportReceipt", "202", "HealthReport", false, false)
	paths["/api/v1/services"].(schemaMap)["get"].(schemaMap)["parameters"] = append(paths["/api/v1/services"].(schemaMap)["get"].(schemaMap)["parameters"].([]any), queryParameter("environment", false, key))
	add("/api/v1/services", "post", "Explicit Service bootstrap", "registry.write", "Service", "201", "ServiceCreate", false, false)
	add("/api/v1/environments", "get", "List Environments, including disabled", "registry.read", "Environments", "200", "", false, true)
	add("/api/v1/environments", "post", "Explicit Environment bootstrap", "registry.write", "Environment", "201", "EnvironmentCreate", false, false)
	add("/api/v1/environments/{environmentKey}", "get", "Get Environment by key", "registry.read", "Environment", "200", "", false, false)
	add("/api/v1/environments/{environmentKey}/services", "get", "List Environment Services", "registry.read", "Services", "200", "", false, true)
	add("/api/v1/environments/{environmentKey}/services/{serviceName}", "get", "Get Environment Service", "registry.read", "Service", "200", "", false, false)
	for _, path := range []string{"/api/v1/services", "/api/v1/environments/{environmentKey}/services"} {
		list := paths[path].(schemaMap)["get"].(schemaMap)
		list["parameters"] = append(list["parameters"].([]any),
			queryParameter("discoveryActivity", false, schemaMap{"type": "string", "enum": discoveryStatuses}),
			queryParameter("sort", false, schemaMap{"type": "string", "enum": storage.ServiceCatalogSorts}),
			queryParameter("health", false, schemaMap{"type": "string", "enum": []string{"healthy", "degraded", "unhealthy", "unknown"}}),
			queryParameter("search", false, stringSchema()),
			queryParameter("tag", false, stringSchema()),
			queryParameter("ids", false, schemaMap{"type": "string", "description": "Comma-separated list of up to 200 service IDs."}),
			queryParameter("categoryIds", false, schemaMap{"type": "string", "description": "Comma-separated list of up to 200 category IDs."}),
			queryParameter("groupBy", false, schemaMap{"type": "string", "enum": []string{"category"}}),
			queryParameter("categoryOrder", false, schemaMap{"type": "string", "enum": []string{"asc", "desc"}}),
			queryParameter("categoryCounts", false, schemaMap{"type": "boolean"}),
		)
	}
	base := "/api/v1/services/{serviceKey}"
	const categoriesPath = "/api/v1/service-categories"
	add(categoriesPath, "get", "List service categories and visible service counts", "categories.read", "ServiceCategoryList", "200", "", false, true)
	categoriesGet := paths[categoriesPath].(schemaMap)["get"].(schemaMap)
	categoriesGet["parameters"] = append(categoriesGet["parameters"].([]any), queryParameter("environment", false, key),
		queryParameter("search", false, stringSchema()), queryParameter("type", false, schemaMap{"type": "string", "enum": []string{"system", "custom"}}))
	add(categoriesPath, "post", "Create a custom service category", "categories.create", "ServiceCategory", "201", "ServiceCategoryCreate", false, false)
	categoryPath := categoriesPath + "/{categoryId}"
	add(categoryPath, "get", "Get service category", "categories.read", "ServiceCategory", "200", "", false, false)
	categoryGet := paths[categoryPath].(schemaMap)["get"].(schemaMap)
	categoryGet["parameters"] = append(categoryGet["parameters"].([]any), queryParameter("environment", false, key))
	add(categoryPath, "patch", "Update a custom service category", "categories.update", "ServiceCategory", "200", "ServiceCategoryUpdate", false, false)
	add(categoryPath, "delete", "Delete a custom category and reassign its services atomically", "categories.delete", "CategoryDeletionResult", "200", "", false, false)
	categoryDelete := paths[categoryPath].(schemaMap)["delete"].(schemaMap)
	categoryDelete["parameters"] = append(categoryDelete["parameters"].([]any), queryParameter("destinationCategoryId", false, key), queryParameter("expectedUpdatedAt", false, dateTime))
	add(base+"/category", "post", "Assign the service category", "services.assign-category", "CategoryAssignmentResult", "200", "AssignCategory", false, false)
	add(categoriesPath+"/assign", "post", "Assign a category to explicit IDs or all matching services", "services.bulk-assign-category", "CategoryAssignmentResult", "200", "BulkAssignCategory", false, false)
	add(base, "get", "Get Service", "registry.read", "Service", "200", "", true, false)
	schemas["TopologyNode"] = objectSchema(schemaMap{
		"id": stringSchema(), "serviceId": stringSchema(), "name": stringSchema(), "displayName": stringSchema(),
		"namespace": stringSchema(), "type": schemaMap{"type": "string", "enum": []string{"REGISTERED", "EXTERNAL"}},
		"healthStatus": healthStatus, "instanceCount": schemaMap{"type": "integer", "minimum": 0},
		"category": schemaRef("ServiceCategoryIdentity"),
		"layer":    schemaMap{"type": "integer", "minimum": -3, "maximum": 3}, "canExpand": schemaMap{"type": "boolean"},
	}, "id", "name", "type", "layer", "canExpand")
	schemas["TopologyEdge"] = objectSchema(schemaMap{
		"id": stringSchema(), "source": stringSchema(), "target": stringSchema(), "environment": stringSchema(),
		"firstDiscoveredAt": dateTime, "lastDiscoveredAt": dateTime, "discoveryCount": counter, "identityTrust": trust,
		"reportedHealth": objectSchema(schemaMap{"status": healthStatus, "check": key, "reporterInstance": key, "observedAt": dateTime,
			"expiresAt": dateTime, "durationMs": schemaMap{"type": "integer"}, "conflicting": schemaMap{"type": "boolean"}},
			"status", "check", "reporterInstance", "observedAt", "expiresAt", "durationMs", "conflicting"),
	}, "id", "source", "target", "environment", "firstDiscoveredAt", "lastDiscoveredAt", "discoveryCount", "identityTrust")
	schemas["ServiceTopology"] = objectSchema(schemaMap{
		"rootNodeId": stringSchema(), "nodes": arraySchema(schemaRef("TopologyNode")),
		"edges": arraySchema(schemaRef("TopologyEdge")), "metadata": dtoSchema(reflect.TypeOf(topologyMetadata{})),
	}, "rootNodeId", "nodes", "edges", "metadata")
	add(base+"/topology", "get", "Read observed service discovery topology", "registry.read", "ServiceTopology", "200", "", false, false)
	topologyOp := paths[base+"/topology"].(schemaMap)["get"].(schemaMap)
	topologyOp["description"] = "Read an authorized, bounded graph of self-reported discovery observations. Recency filters on last observation. Counters remain cumulative. Use metadata.truncated to identify a partial graph."
	topologyOp["parameters"] = append(topologyOp["parameters"].([]any),
		queryParameter("environment", false, key),
		queryParameter("direction", false, schemaMap{"type": "string", "enum": []string{"both", "incoming", "outgoing"}, "default": "both"}),
		queryParameter("depth", false, schemaMap{"type": "integer", "minimum": 1, "maximum": 3, "description": "Defaults to serviceTopology.defaultDepth. The configured maximum may be lower."}),
		queryParameter("lastObservedWithin", false, schemaMap{"type": "string", "enum": []string{"24h", "7d", "30d"}}),
		queryParameter("includeExternal", false, schemaMap{"type": "boolean", "default": true}),
		queryParameter("maxNodes", false, schemaMap{"type": "integer", "minimum": 1, "maximum": 250, "description": "Defaults to serviceTopology.defaultMaxNodes. The configured maximum may be lower."}),
		queryParameter("expand", false, schemaMap{"type": "string", "description": "Up to 50 comma-separated IDs of reachable registered services to expand. Configured graph limits apply."}),
	)
	for suffix, model := range map[string]string{"consumers": "IncomingConsumerPage", "dependencies": "OutgoingConsumerPage"} {
		path := base + "/" + suffix
		add(path, "get", "List observed discovery relationships", "registry.read", model, "200", "", false, false)
		op := paths[path].(schemaMap)["get"].(schemaMap)
		op["description"] = "Observation bounds filter the latest observation of a relationship in the selected scope. Counts and totals for matching relationships remain cumulative. Discovery insights still describe the full service scope."
		op["parameters"] = append(op["parameters"].([]any),
			queryParameter("environment", false, key),
			queryParameter("observedFrom", false, dateTime),
			queryParameter("observedTo", false, dateTime),
			queryParameter("page", false, schemaMap{"type": "integer", "minimum": 1, "maximum": 100000, "default": 1}),
			queryParameter("pageSize", false, schemaMap{"type": "integer", "minimum": 1, "maximum": 100, "default": 10}),
			queryParameter("search", false, schemaMap{"type": "string", "maxLength": 256}),
			queryParameter("sort", false, schemaMap{"type": "string", "enum": []string{"recent", "count", "name"}}))
		if suffix == "consumers" {
			op["parameters"] = append(op["parameters"].([]any), queryParameter("consumerType", false, classification))
		}
	}
	add(base+"/instances", "get", "List Instances regardless of discovery eligibility", "registry.read", "Instances", "200", "", true, true)
	add(base+"/instances", "post", "Atomic idempotent registration UPSERT", "registry.write", "RegistrationResponse", "200", "Registration", false, false)
	op := paths[base+"/instances"].(schemaMap)["post"].(schemaMap)
	op["description"] = "Application keys require a deployment registryWriters grant for this service and environment in addition to registry.write. Identity: Service + Environment + Instance name. Omitted fields preserve values; explicit empty tags/metadata clear them. Matching Endpoint names are updated, new names created, omitted names preserved unless replaceEndpoints=true. Primary promotion atomically demotes the old Primary. A new singleton with Primary omitted defaults to Primary; existing incremental singletons do not. Only mode=upsert is supported. Service and Environment must exist and Environment must be enabled. Requires registry.write."
	add(base+"/instances/{instanceName}", "get", "Get Instance", "registry.read", "Instance", "200", "", true, false)
	add(base+"/instances/{instanceName}", "delete", "Idempotent deregistration preserving history and retained endpoints/checks", "registry.write", "", "204", "", true, false)
	add(base+"/instances/{instanceName}/endpoints", "get", "List registered Endpoints including disabled", "registry.read", "Endpoints", "200", "", true, true)
	hb := base + "/instances/{instanceName}/health-checks"
	add(base+"/health-policies", "post", "Save a service or environment health policy", "health.write", "HealthPolicyReceipt", "201", "HealthPolicyInput", false, false)
	add(base+"/health-observations", "get", "List latest reported observations for a service", "health.read", "HealthObservations", "200", "", false, false)
	observationsOp := paths[base+"/health-observations"].(schemaMap)["get"].(schemaMap)
	observationsOp["parameters"] = append(observationsOp["parameters"].([]any), queryParameter("environment", false, key))
	add(hb, "get", "List Health Checks", "health.read", "Checks", "200", "", true, true)
	add(hb, "post", "Create named Health Check bound to Endpoint", "health.write", "HealthCheck", "201", "HealthCheckCreate", true, false)
	add(hb+"/{checkName}/run", "post", "Execute active Health Check", "health.execute", "HealthRun", "200", "", true, false)
	add(base+"/health-results", "get", "List Health history using public names", "health.read", "Results", "200", "", true, true)
	resultsOp := paths[base+"/health-results"].(schemaMap)["get"].(schemaMap)
	for _, name := range []string{"instance", "endpoint", "check", "from", "to"} {
		schema := stringSchema()
		if name == "from" || name == "to" {
			schema["format"] = "date-time"
		}
		resultsOp["parameters"] = append(resultsOp["parameters"].([]any), queryParameter(name, false, schema))
	}
	for _, resolve := range []bool{false, true} {
		path := "/api/v1/discovery/{serviceKey}"
		model := "Discovery"
		if resolve {
			path += "/resolve"
			model = "Resolve"
		}
		add(path, "get", "Discover usable endpoints without ID lookup", "discovery.read", model, "200", "", true, false)
		op := paths[path].(schemaMap)["get"].(schemaMap)
		op["parameters"] = append(op["parameters"].([]any), queryParameter("instance", false, key), queryParameter("endpoint", false, key), queryParameter("health", false, schemaMap{"type": "string", "enum": []string{"usable", "healthy", "all"}, "default": "usable"}))
		for _, name := range []string{discovery.ConsumerHeader, discovery.ConsumerNamespaceHeader} {
			op["parameters"] = append(op["parameters"].([]any), schemaMap{
				"in": "header", "name": name, "required": false, "schema": key,
				"description": "Optional self-reported consumer metadata. Invalid values are ignored for attribution. This header does not change discovery selection or permissions.",
			})
		}
		op["description"] = "Select an exact named instance or the service's primary instance in the requested environment. An ineligible primary does not fail over. Without an assignment an eligible instance named default is preferred, followed by healthy candidates and name order. Within the selected instance, resolve the named endpoint, or the primary eligible endpoint followed by endpoint-name order. The list route returns all eligible candidates and Core's selection by ID. Cache-Control: no-store."
	}

	schemas["Resolve"].(schemaMap)["example"] = schemaMap{"service": "Authentication.Grpc", "environment": "stg", "instance": schemaMap{"name": "lynx-authentication.lynx", "address": "lynx-authentication.lynx", "healthState": "Healthy"}, "endpoint": schemaMap{"name": "default", "kind": "HTTP", "port": 81, "path": "/", "primary": true, "enabled": true}, "resolvedValue": "http://lynx-authentication.lynx:81/"}
	exampleInstance := publicInstance{Name: "lynx-authentication.lynx", Address: "lynx-authentication.lynx", Enabled: true, HealthState: "Unknown", EnvironmentIDs: []string{"19fb2f11-f29a-4190-9ec6-00744c6086b5"}}
	exampleEndpoint := publicEndpoint{Name: "default", Kind: "HTTP", Port: 81, Path: "/", Primary: true, Enabled: true, Address: "lynx-authentication.lynx"}
	exampleInstance.Endpoints = []publicEndpoint{exampleEndpoint}
	schemas["RegistrationResponse"].(schemaMap)["example"] = publicRegistrationResponse{Service: "Authentication.Grpc", Environment: "stg", Instance: exampleInstance, Endpoints: []publicEndpoint{exampleEndpoint}}
	schemas["Discovery"].(schemaMap)["example"] = publicDiscoveryResponse{Service: "Authentication.Grpc", Environment: "stg", Instances: []publicInstance{exampleInstance}}
	schemas["ProblemDetails"].(schemaMap)["example"] = problem.Details{Type: "https://alauda.dev/problems/service-not-found", Title: "Not Found", Status: 404, Code: "service_not_found", Detail: "Service does not exist."}
	schemas["ServiceCreate"].(schemaMap)["example"] = schemaMap{"name": "Authentication.Grpc"}
	schemas["EnvironmentCreate"].(schemaMap)["example"] = schemaMap{"key": "stg", "name": "Staging"}
	return schemaMap{"openapi": "3.0.3", "info": schemaMap{"title": "Alauda Public API", "version": "1.0.0", "description": "Stable Service / Environment / Instance / Endpoint / Health Check contract. Bearer API tokens and Application Keys supported. Legacy read/write scopes map to documented capabilities; admin grants all. Scoped credentials cannot bootstrap global resources. Connect RPCs used by the UI are internal contracts. Removed catalog/discovery compatibility APIs are not supported; see docs/API.md."}, "servers": []any{schemaMap{"url": "/"}}, "security": []any{schemaMap{"bearerAuth": []string{}}}, "components": schemaMap{"securitySchemes": schemaMap{"bearerAuth": schemaMap{"type": "http", "scheme": "bearer"}}, "schemas": schemas}, "paths": paths}
}

const swaggerHTML = `<!doctype html>
<html><head><title>Alauda API</title><link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css"></head>
<body><div id="swagger-ui"></div><script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
<script>window.onload=()=>SwaggerUIBundle({url:'/openapi.json',dom_id:'#swagger-ui'});</script></body></html>`
