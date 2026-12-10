package api

import (
	"maps"
	"reflect"

	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
)

func addSecretContracts(schemas schemaMap, add func(string, string, string, string, string, string, string, bool, bool)) {
	for name, v := range map[string]any{"SecretProvider": secrets.Provider{}, "SecretReference": secrets.Reference{}, "CredentialBinding": secrets.Binding{}, "AuthenticationProfile": deploymentProfile{}, "ProviderConnectionTest": secrets.ConnectionTest{}, "ConnectionStage": secrets.ConnectionStage{}, "CredentialChoice": referenceChoice{}, "CredentialPreview": healthPreviewInput{}} {
		schemas[name] = dtoSchema(reflect.TypeOf(v))
	}
	lifecycle := dtoSchema(reflect.TypeOf(secrets.Lifecycle{}))["properties"].(schemaMap)
	for _, name := range []string{"SecretProvider", "SecretReference"} {
		props := schemas[name].(schemaMap)["properties"].(schemaMap)
		for key, field := range lifecycle {
			props[key] = field
		}
	}
	for _, name := range []string{"SecretProvider", "SecretReference", "CredentialBinding"} {
		input := dtoSchema(map[string]reflect.Type{"SecretProvider": reflect.TypeOf(secrets.Provider{}), "SecretReference": reflect.TypeOf(secrets.Reference{}), "CredentialBinding": reflect.TypeOf(secrets.Binding{})}[name])
		delete(input, "required")
		schemas[name+"Input"] = input
		schemas[name+"Page"] = objectSchema(schemaMap{"items": arraySchema(schemaRef(name)), "nextPageToken": stringSchema()}, "items", "nextPageToken")
	}
	providerInput := schemas["SecretProviderInput"].(schemaMap)["properties"].(schemaMap)
	providerInput["environmentMappings"].(schemaMap)["description"] = "Explicit Alauda environment IDs and Infisical environment identifiers for this project. Each local ID may appear once."
	for _, key := range []string{"environmentId", "providerEnvironment", "pathScope"} {
		providerInput[key].(schemaMap)["deprecated"] = true
	}
	for _, key := range []string{"projectId", "providerEnvironment"} {
		schemas["SecretReferenceInput"].(schemaMap)["properties"].(schemaMap)[key].(schemaMap)["description"] = "Derived from the selected provider and local environment. A supplied value must match."
	}
	credentialFields := schemaMap{}
	for _, field := range []string{"clientId", "clientSecret", "accessToken"} {
		credentialFields[field] = schemaMap{"type": "string", "writeOnly": true}
	}
	providerInput["credentials"] = objectSchema(credentialFields)
	referenceInput := schemas["SecretReferenceInput"].(schemaMap)["properties"].(schemaMap)
	referenceInput["value"] = schemaMap{"type": "string", "writeOnly": true, "minLength": 1, "maxLength": 8192,
		"description": "Local value on creation or explicit replacement over native Core HTTPS."}
	referenceInput["source"] = schemaMap{"type": "string", "enum": []string{"Local", "External"}}
	referenceInput["cacheTTLSeconds"] = schemaMap{"type": "integer", "nullable": true, "minimum": 0, "maximum": secrets.MaxCacheTTLSeconds,
		"description": "External secret override. Omit to inherit the default TTL or set zero to disable caching."}
	schemas["SecretReference"].(schemaMap)["properties"].(schemaMap)["providerName"] = stringSchema()
	schemas["SecretReference"].(schemaMap)["properties"].(schemaMap)["providerEnvironmentIds"] = arraySchema(stringSchema())
	schemas["SecretReferencePage"].(schemaMap)["properties"].(schemaMap)["summary"] = objectSchema(schemaMap{
		"total": schemaMap{"type": "integer"}, "local": schemaMap{"type": "integer"}, "external": schemaMap{"type": "integer"},
	}, "total", "local", "external")
	providerProps := dtoSchema(reflect.TypeOf(providerView{}))["properties"].(schemaMap)
	for _, property := range providerProps {
		property.(schemaMap)["readOnly"] = true
	}
	maps.Copy(schemas["SecretProvider"].(schemaMap)["properties"].(schemaMap), providerProps)
	policySchema := dtoSchema(reflect.TypeOf(storage.CredentialPolicy{}))
	capabilities := dtoSchema(reflect.TypeOf(credentialCapabilities{}))
	maps.Copy(capabilities["properties"].(schemaMap), policySchema["properties"].(schemaMap))
	for _, key := range []string{"allowRegistration", "revision"} {
		capabilities["required"] = append(capabilities["required"].([]string), key)
	}
	schemas["CredentialManagement"] = capabilities
	schemas["CredentialRegistrationPolicy"] = policySchema
	schemas["RemoveProviderCredentials"] = objectSchema(schemaMap{"revision": schemaMap{"type": "integer"}, "confirmed": schemaMap{"type": "boolean", "enum": []bool{true}}}, "revision", "confirmed")
	schemas["CredentialProfiles"] = objectSchema(schemaMap{"items": arraySchema(schemaRef("AuthenticationProfile")), "directProfiles": arraySchema(schemaRef("AuthenticationProfile")), "profiles": arraySchema(schemaRef("AuthenticationProfile")), "status": stringSchema(), "resolutionEnabled": schemaMap{"type": "boolean"}, "capabilities": arraySchema(stringSchema()), "providerCapabilities": dtoSchema(reflect.TypeOf(map[string]secrets.Capabilities{})), "credentialManagement": schemaRef("CredentialManagement")}, "items", "profiles", "status", "resolutionEnabled", "capabilities", "providerCapabilities", "credentialManagement")
	schemas["CredentialChoices"] = objectSchema(schemaMap{"items": arraySchema(schemaRef("CredentialChoice")), "groupCount": schemaMap{"type": "integer", "minimum": 0, "description": "Optional configured group count for unrestricted human administrators."}, "enabledReferenceCount": schemaMap{"type": "integer", "minimum": 0, "description": "Optional count of enabled references in enabled groups, before provider/environment eligibility."}}, "items")
	schemas["CredentialBindingState"] = objectSchema(schemaMap{"binding": schemaRef("CredentialBinding"), "stale": schemaMap{"type": "boolean"}, "choices": arraySchema(schemaRef("CredentialChoice")), "configurationRevision": stringSchema(), "checkUpdatedAt": stringSchema()}, "binding", "stale", "choices", "configurationRevision", "checkUpdatedAt")
	schemas["SecretTestResult"] = dtoSchema(reflect.TypeOf(secrets.VerificationResult{}))
	scopes := schemaMap{"type": "array", "items": stringSchema(), "minItems": 1, "maxItems": 256, "uniqueItems": true,
		"description": "Explicit environment IDs. Omit for a legacy single environmentId or a global definition."}
	referenceInput["environmentIds"] = scopes
	draftReference := objectSchema(schemaMap{
		"id": stringSchema(), "revision": schemaMap{"type": "integer"}, "source": referenceInput["source"],
		"name": stringSchema(), "description": stringSchema(), "enabled": schemaMap{"type": "boolean"},
		"environmentId": stringSchema(), "environmentIds": scopes, "testEnvironmentId": stringSchema(),
		"providerId": stringSchema(), "secretPath": stringSchema(), "secretName": stringSchema(),
		"value": referenceInput["value"], "cacheTTLSeconds": referenceInput["cacheTTLSeconds"],
	}, "source")
	schemas["SecretDraftTest"] = draftReference
	add(referencesPath+"/test", "post", "Verify a proposed secret without storing it or updating the execution cache", "admin and secrets.references.manage and secrets.use", "SecretTestResult", "200", "SecretDraftTest", false, false)
	schemas["SecretRevision"] = objectSchema(schemaMap{"revision": schemaMap{"type": "integer"}}, "revision")
	schemas["SecretTestInput"] = objectSchema(schemaMap{"revision": schemaMap{"type": "integer"}, "environmentId": stringSchema()}, "revision")
	schemas["BindingRevision"] = objectSchema(schemaMap{"revision": stringSchema()}, "revision")
	schemas["CredentialMode"] = objectSchema(schemaMap{"authenticationMode": stringSchema()}, "authenticationMode")
	schemas["SecretUsages"] = objectSchema(schemaMap{"items": arraySchema(stringSchema())}, "items")
	for _, s := range []struct{ path, name, manage string }{{providersPath, "SecretProvider", "secrets.providers.manage"}, {referencesPath, "SecretReference", "secrets.references.manage"}} {
		add(s.path, "get", "List registered metadata", "secrets.read", s.name+"Page", "200", "", false, true)
		summary := "Register metadata"
		if s.path == providersPath {
			summary = "Register a deployment provider or encrypted direct credentials for an approved HTTPS origin"
		}
		add(s.path, "post", summary, s.manage, s.name, "200", s.name+"Input", false, false)
		add(s.path+"/{id}", "put", "Replace metadata at the supplied revision", s.manage, s.name, "200", s.name+"Input", false, false)
		add(s.path+"/{id}", "delete", "Remove unused metadata", s.manage, s.name, "200", "SecretRevision", false, false)
		testScope, testInput := s.manage, "SecretRevision"
		testResult := "ProviderConnectionTest"
		if s.path == referencesPath {
			testScope, testInput = "secrets.references.manage and secrets.use", "SecretTestInput"
			testResult = "SecretTestResult"
		}
		label := "Verify access from Core"
		if s.path == referencesPath {
			label = "Test fresh resolution from Core and return a masked outcome"
		}
		add(s.path+"/{id}/test", "post", label, testScope, testResult, "200", testInput, false, false)
	}
	const cachePath = settingsAPI + "/secret-cache"
	schemas["SecretCachePolicy"] = dtoSchema(reflect.TypeOf(secrets.CachePolicy{}))
	cacheFields := schemas["SecretCachePolicy"].(schemaMap)["properties"].(schemaMap)
	cacheFields["defaultTTLSeconds"] = schemaMap{"type": "integer", "minimum": 0, "maximum": secrets.MaxCacheTTLSeconds, "default": 300}
	cacheFields["maxEntries"] = schemaMap{"type": "integer", "minimum": 1, "maximum": 10000, "default": 1000}
	cacheFields["allowExpiredSecrets"] = schemaMap{"type": "boolean", "enum": []bool{false}}
	cacheFields["staleGraceSeconds"] = schemaMap{"type": "integer", "enum": []int{0}}
	schemas["SecretCacheMetadata"] = dtoSchema(reflect.TypeOf(secrets.CacheMetadata{}))
	add(cachePath, "get", "Read the effective secret cache policy", "admin", "SecretCachePolicy", "200", "", false, false)
	add(cachePath, "put", "Replace the secret cache policy at the supplied revision", "admin", "SecretCachePolicy", "200", "SecretCachePolicy", false, false)
	add(cachePath, "delete", "Invalidate all cached secret values", "admin", "SecretCachePolicy", "200", "", false, false)
	add(referencesPath+"/{id}/cache", "get", "Read secret cache metadata on this Core process", "admin", "SecretCacheMetadata", "200", "", false, false)
	add(referencesPath+"/{id}/cache", "delete", "Invalidate the registered secret's cached values", "admin", "", "204", "", false, false)
	add(providersPath+"/profiles", "get", "List deployment profiles and runtime registration capabilities", "secrets.read", "CredentialProfiles", "200", "", false, false)
	add(providersPath+"/test", "post", "Verify a proposed provider connection", "secrets.providers.manage", "ProviderConnectionTest", "200", "SecretProviderInput", false, false)
	add(providersPath+"/{id}/credentials", "delete", "Remove credentials from a disabled provider over Core HTTPS", "secrets.providers.manage", "SecretProvider", "200", "RemoveProviderCredentials", false, false)
	add(credentialManagementPath, "get", "Read credential registration policy and encryption status", "admin", "CredentialManagement", "200", "", false, false)
	add(credentialManagementPath, "put", "Change credential registration policy over Core HTTPS", "admin", "CredentialManagement", "200", "CredentialRegistrationPolicy", false, false)
	add(referencesPath+"/{id}/approve", "post", "Approve the current reference and provider revisions", "secrets.bindings.approve", "SecretReference", "200", "SecretRevision", false, false)
	for _, base := range []string{providersPath, referencesPath} {
		add(base+"/{id}/usages", "get", "List referencing checks", "secrets.read", "SecretUsages", "200", "", false, false)
	}
	add(bindingsPath+"/choices", "post", "Find compatible approved references for a proposed check", "secrets.use", "CredentialChoices", "200", "CredentialPreview", false, false)
	add(bindingsPath+"/{id}", "get", "Read check binding and eligible references", "secrets.use", "CredentialBindingState", "200", "", false, false)
	add(bindingsPath+"/{id}", "put", "Bind approved references to this check revision", "secrets.use and secrets.execute", "CredentialMode", "200", "CredentialBindingInput", false, false)
	add(bindingsPath+"/{id}", "delete", "Detach a credential binding", "secrets.use", "CredentialMode", "200", "BindingRevision", false, false)
}
