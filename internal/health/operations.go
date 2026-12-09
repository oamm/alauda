package health

import (
	"slices"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

const (
	OperationKey               = "operation"
	OperationConnect           = "connect"
	OperationTLSHandshake      = "tls-handshake"
	OperationCertificate       = "check-certificate"
	OperationHTTP              = "http-request"
	OperationGRPC              = "grpc-health"
	OperationRedis             = "redis-ping"
	OperationPostgres          = "postgres-connect"
	OperationPostgresReadiness = "postgres-readiness"
	OperationMySQL             = "mysql-handshake"
	OperationDNS               = "dns-lookup"
)

func defaultOperation(p provider, config map[string]string) string {
	switch p.ID {
	case "http", "https":
		return OperationHTTP
	case "grpc":
		return OperationGRPC
	case "redis":
		return OperationRedis
	case "postgres":
		if usesCredentials(config) {
			return OperationPostgresReadiness
		}
		return OperationPostgres
	case "mysql":
		return OperationMySQL
	case "tls":
		return OperationCertificate
	case "dns":
		return OperationDNS
	default:
		return OperationConnect
	}
}

func supportedOperations(p provider) []string {
	base := defaultOperation(p, nil)
	operations := []string{base}
	if base != OperationConnect && base != OperationDNS {
		operations = append(operations, OperationConnect)
	}
	if configurableTLS(p.ID) || p.ID == "http" || p.ID == "https" {
		operations = append(operations, OperationTLSHandshake)
	}
	if p.ID == "postgres" {
		operations = append(operations, OperationPostgresReadiness)
	}
	return operations
}

func operationFor(p provider, config map[string]string) string {
	return setting(config, OperationKey, defaultOperation(p, config))
}

func CheckOperation(check *v1.HealthCheck) string {
	if p, ok := providerFor(check.GetType()); ok {
		return operationFor(p, check.GetMetadata())
	}
	return ""
}

func validateOperation(p provider, config map[string]string) error {
	op := operationFor(p, config)
	if !slices.Contains(supportedOperations(p), op) {
		return &ConfigurationError{OperationKey, "Select an operation supported by the protocol."}
	}
	if op == OperationTLSHandshake && effectiveTLSMode(p, config) == TLSDisabled {
		return &ConfigurationError{OperationKey, "A TLS handshake requires TLS."}
	}
	if (usesCredentials(config) && op != OperationPostgresReadiness && op != OperationRedis && op != OperationHTTP) ||
		(!usesCredentials(config) && op == OperationPostgresReadiness) {
		return &ConfigurationError{OperationKey, "The operation and credential source are incompatible."}
	}
	return nil
}

func ConfigureNewCheck(typ v1.HealthCheckType, config map[string]string) map[string]string {
	p, ok := providerFor(typ)
	if !ok {
		return config
	}
	if config == nil {
		config = map[string]string{}
	}
	config[OperationKey] = operationFor(p, config)
	if configurableTLS(p.ID) && config[TLSModeKey] == "" {
		config[TLSModeKey] = TLSVerifyFull
	}
	return config
}
