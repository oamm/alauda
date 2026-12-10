package health

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/address"
)

type Field struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Options []string `json:"options,omitempty"`
	Default string   `json:"default,omitempty"`
}

type Definition struct {
	ID                string                `json:"id"`
	Type              string                `json:"type"`
	Name              string                `json:"name"`
	Category          string                `json:"category"`
	Description       string                `json:"description"`
	VerificationLevel string                `json:"verificationLevel"`
	Fields            []Field               `json:"fields"`
	IntervalSeconds   int                   `json:"intervalSeconds"`
	TimeoutSeconds    int                   `json:"timeoutSeconds"`
	FailureThreshold  int                   `json:"failureThreshold"`
	RecoveryThreshold int                   `json:"recoveryThreshold"`
	SchemaVersion     int                   `json:"schemaVersion"`
	Operations        []string              `json:"operations"`
	OperationDetails  []OperationDefinition `json:"operationDetails"`
	SuggestedPorts    []int                 `json:"suggestedPorts,omitempty"`
	DefaultOperation  string                `json:"defaultOperation"`
	SuggestedName     string                `json:"suggestedName"`
}

type provider struct {
	Definition
	run func(context.Context, execution, *v1.HealthResult)
}

var httpFields = []Field{
	{Key: "httpMethod", Label: "Method", Options: []string{"GET", "HEAD"}, Default: "GET"},
	{Key: "path", Label: "Path", Default: "/healthz"},
	{Key: "expectedStatus", Label: "Expected status", Default: "200-299"},
	{Key: "expectedBody", Label: "Expected body fragment"},
	{Key: "jsonField", Label: "JSON field"},
	{Key: "jsonOperator", Label: "JSON comparison", Options: []string{"equals", "not-equals", "exists", "contains", "gt", "gte", "lt", "lte"}},
	{Key: "jsonValue", Label: "Expected JSON value"},
}
var tlsModeField = Field{Key: TLSModeKey, Label: "TLS mode", Options: tlsModes, Default: TLSVerifyFull}

func definition(id, typ, name, category, level, description string, interval int, run func(context.Context, execution, *v1.HealthResult), fields ...Field) provider {
	return provider{Definition: Definition{
		ID: id, Type: "HEALTH_CHECK_TYPE_" + typ, Name: name, Category: category, Description: description, VerificationLevel: level,
		Fields: append([]Field{}, fields...), IntervalSeconds: interval, TimeoutSeconds: 5, FailureThreshold: 3, RecoveryThreshold: 2,
		SchemaVersion: 1, SuggestedName: id + "-readiness",
	}, run: run}
}

var providers = []provider{
	definition("http", "HTTP", "REST API (HTTP)", "Applications", "Functional", "Checks an HTTP health endpoint and optional response marker.", 15, probeHTTP, httpFields...),
	definition("https", "HTTPS", "REST API (HTTPS)", "Applications", "Functional", "Checks an HTTPS health endpoint with verified TLS.", 15, probeHTTP, httpFields...),
	definition("grpc", "GRPC_HEALTH", "gRPC Service", "Applications", "Functional", "Calls the standard gRPC Health Check and expects SERVING.", 15, probeGRPC, Field{Key: "serviceName", Label: "Health service name"}, tlsModeField),
	definition("redis", "REDIS", "Redis", "Databases", "Protocol", "Sends PING and expects PONG. An authentication challenge confirms a response, without validating PING.", 30, probeRedis, tlsModeField),
	definition("postgres", "POSTGRES", "PostgreSQL", "Databases", "Protocol", "Checks PostgreSQL connectivity or runs the built-in readiness query with credentials.", 30, probePostgres, tlsModeField, Field{Key: "database", Label: "Database", Default: "postgres"}),
	definition("sql-server", "SQL_SERVER", "SQL Server", "Databases", "Network", "Checks TCP reachability. No authentication or query execution is performed.", 30, probeTCP),
	definition("mysql", "MYSQL", "MySQL / MariaDB", "Databases", "Protocol", "Inspects the initial server handshake. No credentials or queries are sent.", 30, probeMySQL),
	definition("mongodb", "MONGODB", "MongoDB", "Databases", "Network", "Checks TCP reachability. No authentication or query execution is performed.", 30, probeTCP),
	definition("rabbitmq", "RABBITMQ", "RabbitMQ", messaging, "Protocol", "Checks TCP reachability or verifies an AMQP 0-9-1 handshake.", 30, probeAMQP, tlsModeField),
	definition("kafka", "KAFKA", "Apache Kafka", messaging, "Protocol", "Requests the listener's supported API versions without authenticating.", 30, probeKafka, tlsModeField),
	definition("nats", "NATS", "NATS", messaging, "Protocol", "Negotiates an unauthenticated NATS session and verifies PING / PONG.", 30, probeNATS, tlsModeField),
	definition("smtp", "SMTP", "SMTP", infrastructure, "Protocol", "Validates the SMTP greeting, EHLO and NOOP. No mail is sent.", 30, probeSMTP, tlsModeField, Field{Key: "smtpTransport", Label: "SMTP TLS negotiation", Options: []string{"starttls", "implicit"}, Default: "starttls"}),
	definition("dns", "DNS", "DNS", infrastructure, "Protocol", "Checks DNS records through the selected executor resolver.", 60, probeDNS, Field{Key: "recordName", Label: "Record name"}, Field{Key: "recordType", Label: "Record type", Options: []string{"A", "AAAA", "CNAME"}, Default: "A"}, Field{Key: "expectedValue", Label: "Expected value"}),
	definition("tls", "TLS", "TLS Certificate", connectivity, "Security", "Validates certificate trust, identity and expiration.", 3600, probeCertificate, Field{Key: "warningDays", Label: "Expiration warning (days)", Default: "30"}, Field{Key: "criticalDays", Label: "Expiration critical (days)", Default: "7"}),
	definition("tcp", "TCP", "Custom TCP", connectivity, "Network", "Checks whether the target accepts a TCP connection.", 30, probeTCP),
}

func providerFor(typ v1.HealthCheckType) (provider, bool) {
	for _, p := range providers {
		if p.Type == typ.String() {
			return p, true
		}
	}
	return provider{}, false
}

func Definitions() []Definition {
	items := make([]Definition, 0, len(providers))
	for _, p := range providers {
		p.Operations, p.DefaultOperation = supportedOperations(p), defaultOperation(p, nil)
		for _, id := range p.Operations {
			op := describeOperation(id)
			op.AgentSupported = supportsAgentOperation(p.ID, id)
			if op.AgentSupported {
				op.AgentSettings = agentOperationSettings(id)
				switch id {
				case OperationHTTP:
					op.AgentCapability = "http"
				case OperationDNS:
					op.AgentCapability = "dns"
				}
			}
			p.OperationDetails = append(p.OperationDetails, op)
		}
		for _, technology := range technologies {
			if technology.ID == p.ID {
				p.SuggestedPorts = technology.SuggestedPorts
				break
			}
		}
		items = append(items, p.Definition)
	}
	return items
}

func ParseProviderType(id string) v1.HealthCheckType {
	for _, p := range providers {
		if p.ID == id || strings.ToLower(strings.TrimPrefix(p.Type, "HEALTH_CHECK_TYPE_")) == id {
			return v1.HealthCheckType(v1.HealthCheckType_value[p.Type])
		}
	}
	return v1.HealthCheckType_HEALTH_CHECK_TYPE_UNSPECIFIED
}

var shortMarker = regexp.MustCompile("^[A-Za-z0-9 ._/-]{1,80}$")
var grpcName = regexp.MustCompile("^[A-Za-z0-9_.-]{1,128}$")
var credentialName = regexp.MustCompile("(?i)^(authorization|password|passwd|token|secret|apikey|api[-_. ]key|client[-_. ]secret|connection[-_. ]?string|credentials?)$")
var credentialAssignment = regexp.MustCompile("(?i)(?:^|[ ;?&])(?:password|passwd|pwd|token|secret|api[-_]?key|client[-_]?secret|credential)\\s*=|(?:authorization\\s*:\\s*)?bearer[ \\t]+[A-Za-z0-9._~-]{8,}|://[^/\\s]+:[^/\\s]+@")

func ValidateAnnotations(description string, tags map[string]string) error {
	if credentialAssignment.MatchString(description) {
		return errors.New("health check descriptions must not contain credentials")
	}
	for key, value := range tags {
		if credentialName.MatchString(strings.TrimSpace(key)) || credentialAssignment.MatchString(value) {
			return errors.New("health check tags must not contain credentials")
		}
	}
	return nil
}

// ConfigurationError identifies a known form field without echoing entered values.
type ConfigurationError struct{ Field, Message string }

func (e *ConfigurationError) Error() string { return e.Message }

func ValidateConfiguration(typ v1.HealthCheckType, data map[string]string) error {
	p, ok := providerFor(typ)
	if !ok {
		return &ConfigurationError{"type", "unsupported health check provider"}
	}
	if _, retired := data["tls"]; retired {
		return &ConfigurationError{TLSModeKey, "Use tlsMode to select a transport."}
	}
	if mode, present := data[TLSModeKey]; present &&
		(!configurableTLS(p.ID) || TLSModeRank(mode) < 0) {
		return &ConfigurationError{TLSModeKey, "Select one supported TLS mode."}
	}
	if err := validateOperation(p, data); err != nil {
		return err
	}
	if p.ID == "smtp" && data["smtpTransport"] == "implicit" && effectiveTLSMode(p, data) == TLSDisabled {
		return &ConfigurationError{"smtpTransport", "Implicit SMTP TLS requires TLS."}
	}
	allowed := map[string]Field{OperationKey: {}, "impact": {}, "latencyWarningMs": {}, "jitterSeconds": {}}
	if p.ID != "dns" {
		allowed["portOverride"] = Field{}
	}
	if p.ID == "redis" || p.ID == "postgres" || p.ID == "https" || p.ID == "http" {
		allowed["authenticationMode"] = Field{Options: []string{"None", directAuthentication, "ExternalSecretProvider"}}
		operations := []string{"HttpsBearer", "HttpsBasic", "HttpsApiKey"}
		if p.ID == "redis" {
			operations = []string{"RedisPing"}
		} else if p.ID == "postgres" {
			operations = []string{"PostgresSelectOne"}
		}
		allowed["credentialOperation"] = Field{Options: operations}
	}
	if data["credentialOperation"] != "" && !usesCredentials(data) {
		return &ConfigurationError{"credentialOperation", "Select a credential source for this authentication method."}
	}
	for _, f := range p.Fields {
		allowed[f.Key] = f
	}
	if p.ID == "http" || p.ID == "https" {
		allowed["scheme"] = Field{Options: []string{"http", "https"}}
		if op := fixedHTTPDefinition(data[OperationKey]); op != nil {
			for _, field := range httpFields {
				if data[field.Key] != "" {
					return &ConfigurationError{field.Key, "This operation uses a predefined HTTP request and response validation."}
				}
			}
			if op.Parameter != nil {
				allowed[op.Parameter.Key] = *op.Parameter
			}
		}
	}
	for key, value := range data {
		field, exists := allowed[key]
		if !exists || len(value) > 256 || credentialAssignment.MatchString(value) {
			return errors.New("provider configuration contains an unsupported field")
		}
		if value == "" {
			continue
		}
		if len(field.Options) > 0 {
			valid := false
			for _, opt := range field.Options {
				valid = valid || value == opt
			}
			if !valid {
				return &ConfigurationError{key, "provider configuration contains an invalid option"}
			}
		}
		switch key {
		case "path":
			if err := address.ValidatePath(value); err != nil || strings.Contains(value, "@") {
				return &ConfigurationError{key, "HTTP path must omit query, fragment and credentials"}
			}
		case "expectedStatus":
			if !validStatuses(value) {
				return &ConfigurationError{key, "HTTP status must contain codes or ranges from 100 to 599"}
			}
		case "expectedBody":
			if !shortMarker.MatchString(value) || data["httpMethod"] == http.MethodHead {
				return &ConfigurationError{key, "body matching requires GET and a short plain-text marker"}
			}
		case "serviceName":
			if !grpcName.MatchString(value) {
				return &ConfigurationError{key, "invalid gRPC health service name"}
			}
		case "recordName":
			if address.ValidateHost(value) != nil || net.ParseIP(value) != nil {
				return &ConfigurationError{key, "invalid DNS record name"}
			}
		case "expectedValue":
			expected := strings.Split(value, ",")
			if len(expected) > 16 {
				return &ConfigurationError{key, "Use up to 16 expected DNS values."}
			}
			for _, entry := range expected {
				entry = strings.TrimSpace(entry)
				ip, err := netip.ParseAddr(entry)
				var compatible bool
				switch setting(data, "recordType", "A") {
				case "A":
					compatible = err == nil && ip.Unmap().Is4()
				case "AAAA":
					compatible = err == nil && ip.Is6() && !ip.Is4In6() && ip.Zone() == ""
				case "CNAME":
					compatible = err != nil && address.ValidateHost(entry) == nil
				}
				if !compatible {
					return &ConfigurationError{key, "Expected DNS values must match the selected record type."}
				}
			}
		case "warningDays", "criticalDays", "latencyWarningMs", "jitterSeconds":
			n, err := strconv.Atoi(value)
			max := 3650
			if key == "latencyWarningMs" {
				max = 300000
			}
			if key == "jitterSeconds" {
				max = 3600
			}
			if n < 0 || n > max || err != nil {
				return &ConfigurationError{key, "provider threshold is outside its valid range"}
			}
		case "impact":
			if value != "critical" && value != "warning" && value != "informational" {
				return &ConfigurationError{key, "invalid check impact"}
			}
		case "portOverride":
			port, err := strconv.Atoi(value)
			if err != nil || port < 1 || port > 65535 {
				return &ConfigurationError{key, "port override must be from 1 to 65535"}
			}
		}
	}
	if p.ID == "tls" && settingInt(data, "criticalDays", 7) > settingInt(data, "warningDays", 30) {
		return &ConfigurationError{"criticalDays", "critical expiration must not exceed the warning threshold"}
	}
	return validateJSONAssertion(data)
}

// Stored legacy checks can contain fields from other providers and internal
// inheritance metadata. Validate the settings used by the current provider.
func effectiveConfiguration(p provider, data map[string]string) map[string]string {
	keys := []string{OperationKey, "impact", "latencyWarningMs", "jitterSeconds", "authenticationMode", "credentialOperation"}
	if p.ID != "dns" {
		keys = append(keys, "portOverride")
	}
	if p.ID == "http" || p.ID == "https" {
		keys = append(keys, "scheme")
		if op := fixedHTTPDefinition(data[OperationKey]); op != nil && op.Parameter != nil {
			keys = append(keys, op.Parameter.Key)
		}
	}
	for _, field := range p.Fields {
		keys = append(keys, field.Key)
	}
	config := make(map[string]string)
	for _, key := range keys {
		if value := data[key]; value != "" {
			config[key] = value
		}
	}
	return config
}

func validStatuses(value string) bool {
	for _, part := range strings.Split(value, ",") {
		lower, upper, isRange := strings.Cut(strings.TrimSpace(part), "-")
		a, err := strconv.Atoi(strings.TrimSpace(lower))
		if err != nil || a < 100 || a > 599 {
			return false
		}
		if isRange {
			b, err := strconv.Atoi(strings.TrimSpace(upper))
			if err != nil || b < a || b > 599 {
				return false
			}
		}
	}
	return true
}

func setting(data map[string]string, key, value string) string {
	if data[key] != "" {
		return data[key]
	}
	return value
}
func settingInt(data map[string]string, key string, fallback int) int {
	n, err := strconv.Atoi(data[key])
	if err != nil {
		return fallback
	}
	return n
}
