package api

import (
	"github.com/company/service-registry/internal/secrets"
	"reflect"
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
	credentialFields := schemaMap{}
	for _, field := range []string{"clientId", "clientSecret", "accessToken"} {
		credentialFields[field] = schemaMap{"type": "string", "writeOnly": true}
	}
	providerInput["credentials"] = objectSchema(credentialFields)
	schemas["CredentialProfiles"] = objectSchema(schemaMap{"items": arraySchema(schemaRef("AuthenticationProfile")), "directProfiles": arraySchema(schemaRef("AuthenticationProfile")), "profiles": arraySchema(schemaRef("AuthenticationProfile")), "status": stringSchema(), "resolutionEnabled": schemaMap{"type": "boolean"}, "capabilities": arraySchema(stringSchema()), "providerCapabilities": dtoSchema(reflect.TypeOf(map[string]secrets.Capabilities{}))}, "items", "profiles", "status", "resolutionEnabled", "capabilities", "providerCapabilities")
	schemas["CredentialChoices"] = objectSchema(schemaMap{"items": arraySchema(schemaRef("CredentialChoice"))}, "items")
	schemas["CredentialBindingState"] = objectSchema(schemaMap{"binding": schemaRef("CredentialBinding"), "stale": schemaMap{"type": "boolean"}, "choices": arraySchema(schemaRef("CredentialChoice")), "configurationRevision": stringSchema(), "checkUpdatedAt": stringSchema()}, "binding", "stale", "choices", "configurationRevision", "checkUpdatedAt")
	schemas["SecretTestResult"] = objectSchema(schemaMap{"result": stringSchema()}, "result")
	schemas["SecretRevision"] = objectSchema(schemaMap{"revision": schemaMap{"type": "integer"}}, "revision")
	schemas["BindingRevision"] = objectSchema(schemaMap{"revision": stringSchema()}, "revision")
	schemas["CredentialMode"] = objectSchema(schemaMap{"authenticationMode": stringSchema()}, "authenticationMode")
	schemas["SecretUsages"] = objectSchema(schemaMap{"items": arraySchema(stringSchema())}, "items")
	for _, s := range []struct{ path, name, manage string }{{providersPath, "SecretProvider", "secrets.providers.manage"}, {referencesPath, "SecretReference", "secrets.references.manage"}} {
		add(s.path, "get", "List registered metadata", "secrets.read", s.name+"Page", "200", "", false, true)
		add(s.path, "post", "Register metadata", s.manage, s.name, "200", s.name+"Input", false, false)
		add(s.path+"/{id}", "put", "Replace metadata at the supplied revision", s.manage, s.name, "200", s.name+"Input", false, false)
		add(s.path+"/{id}", "delete", "Remove unused metadata", s.manage, s.name, "200", "SecretRevision", false, false)
		testScope := s.manage
		testResult := "ProviderConnectionTest"
		if s.path == referencesPath {
			testScope += " and secrets.use"
			testResult = "SecretTestResult"
		}
		add(s.path+"/{id}/test", "post", "Verify access from Core", testScope, testResult, "200", "SecretRevision", false, false)
	}
	add(providersPath+"/profiles", "get", "List deployment profiles and capabilities", "secrets.read", "CredentialProfiles", "200", "", false, false)
	add(providersPath+"/test", "post", "Verify a proposed provider profile", "secrets.providers.manage", "ProviderConnectionTest", "200", "SecretProviderInput", false, false)
	add(referencesPath+"/{id}/approve", "post", "Approve the current reference and provider revisions", "secrets.bindings.approve", "SecretReference", "200", "SecretRevision", false, false)
	for _, base := range []string{providersPath, referencesPath} {
		add(base+"/{id}/usages", "get", "List referencing checks", "secrets.read", "SecretUsages", "200", "", false, false)
	}
	add(bindingsPath+"/choices", "post", "Find compatible approved references for a proposed check", "secrets.use", "CredentialChoices", "200", "CredentialPreview", false, false)
	add(bindingsPath+"/{id}", "get", "Read check binding and eligible references", "secrets.use", "CredentialBindingState", "200", "", false, false)
	add(bindingsPath+"/{id}", "put", "Bind approved references to this check revision", "secrets.use and secrets.execute", "CredentialMode", "200", "CredentialBindingInput", false, false)
	add(bindingsPath+"/{id}", "delete", "Detach a credential binding", "secrets.use", "CredentialMode", "200", "BindingRevision", false, false)
}
