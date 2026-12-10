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
	OperationNATS              = "nats-ping"
	OperationSMTP              = "smtp-noop"
	OperationKafka             = "kafka-api-versions"
	OperationAMQP              = "amqp-handshake"
)

type OperationDefinition struct {
	AgentSettings          []Field  `json:"agentSettings,omitempty"`
	AgentCapability        string   `json:"agentCapability,omitempty"`
	AgentSupported         bool     `json:"agentSupported,omitempty"`
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	Category               string   `json:"category"`
	Description            string   `json:"description"`
	Path                   string   `json:"path,omitempty"`
	HTTPPort               int      `json:"httpPort,omitempty"`
	HTTPSPort              int      `json:"httpsPort,omitempty"`
	Parameter              *Field   `json:"parameter,omitempty"`
	Authentication         []string `json:"authentication,omitempty"`
	AuthenticationRequired bool     `json:"authenticationRequired,omitempty"`
}

var operationDetails = map[string]OperationDefinition{
	OperationConnect:           {Name: "Successful TCP connection", Category: "Connectivity", Description: "Opens a TCP connection and closes it without sending data."},
	OperationTLSHandshake:      {Name: "TLS handshake", Category: "Transport", Description: "Negotiates TLS using the configured certificate validation mode."},
	OperationCertificate:       {Name: "Certificate trust, identity and expiration", Category: "Transport", Description: "Verifies the certificate and evaluates its remaining lifetime."},
	OperationHTTP:              {Name: "HTTP response validation", Category: "Protocol", Description: "Checks the configured HTTP status and optional bounded body assertion.", Authentication: httpAuthentication},
	OperationGRPC:              {Name: "Health Check / SERVING", Category: "Readiness", Description: "Calls the standard gRPC Health Check and expects SERVING."},
	OperationRedis:             {Name: "PING / PONG", Category: "Protocol", Description: "Expects PONG, after AUTH when credentials are configured.", Authentication: []string{"RedisPing"}},
	OperationPostgres:          {Name: "PostgreSQL connection", Category: "Protocol", Description: "Checks the PostgreSQL startup response."},
	OperationPostgresReadiness: {Name: "Built-in readiness query (SELECT 1)", Category: "Readiness", Description: "Authenticates and verifies the result of SELECT 1.", Authentication: []string{"PostgresSelectOne"}, AuthenticationRequired: true},
	OperationMySQL:             {Name: "Server handshake", Category: "Protocol", Description: "Validates the initial MySQL or MariaDB server greeting."},
	OperationDNS:               {Name: "Resolve a DNS record", Category: "Connectivity", Description: "Resolves a record through the authorized Core resolver."},
	OperationNATS:              {Name: "NATS handshake and PING / PONG", Category: "Protocol", Description: "Starts one NATS session and expects PONG without sending or subscribing to messages."},
	OperationSMTP:              {Name: "SMTP greeting, EHLO and NOOP", Category: "Protocol", Description: "Verifies SMTP responses without authenticating or submitting mail."},
	OperationKafka:             {Name: "Kafka API versions", Category: "Protocol", Description: "Requests the Kafka API version list from the configured listener."},
	OperationAMQP:              {Name: "AMQP 0-9-1 handshake", Category: "Protocol", Description: "Validates the broker's Connection.Start response before authentication."},
}

func describeOperation(id string) OperationDefinition {
	if op := fixedHTTPDefinition(id); op != nil {
		return op.OperationDefinition
	}
	op := operationDetails[id]
	op.ID = id
	return op
}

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
	case "nats":
		return OperationNATS
	case "smtp":
		return OperationSMTP
	case "kafka":
		return OperationKafka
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
	if configurableTLS(p.ID) && p.ID != "smtp" && p.ID != "nats" || p.ID == "http" || p.ID == "https" {
		operations = append(operations, OperationTLSHandshake)
	}
	if p.ID == "postgres" {
		operations = append(operations, OperationPostgresReadiness)
	}
	if p.ID == "rabbitmq" {
		operations = append(operations, OperationAMQP)
	}
	if p.ID == "http" || p.ID == "https" {
		for _, op := range fixedHTTPOperations {
			operations = append(operations, op.ID)
		}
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
	fixed := fixedHTTPDefinition(op)
	details := describeOperation(op)
	if usesCredentials(config) && len(details.Authentication) == 0 ||
		!usesCredentials(config) && details.AuthenticationRequired {
		return &ConfigurationError{OperationKey, "The operation and credential source are incompatible."}
	}
	if fixed != nil && usesCredentials(config) && !slices.Contains(fixed.Authentication, setting(config, "credentialOperation", "HttpsBearer")) {
		return &ConfigurationError{"credentialOperation", "Select an authentication method supported by this operation."}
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
