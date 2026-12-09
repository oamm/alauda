package health

import "slices"

const TechnologyMetadataKey = "alauda.technology"

// Technology classifies a service independently of its configured Health Checks.
// Providers identify the transports where the listed operations can be selected.
type Technology struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Category       string   `json:"category"`
	SuggestedPorts []int    `json:"suggestedPorts,omitempty"`
	Providers      []string `json:"providers,omitempty"`
	Operations     []string `json:"operations"`
}

const (
	applications   = "Applications"
	databases      = "Databases"
	messaging      = "Messaging"
	search         = "Search & Analytics"
	objectStorage  = "Object Storage"
	infrastructure = "Infrastructure"
	connectivity   = "Generic Connectivity"
)

var technologies = []Technology{
	{ID: "rest-api", Name: "REST API", Category: applications, SuggestedPorts: []int{80, 443}, Providers: []string{"http", "https"}},
	{ID: "grpc", Name: "gRPC", Category: applications, Providers: []string{"grpc"}},
	{ID: "postgres", Name: "PostgreSQL", Category: databases, SuggestedPorts: []int{5432}, Providers: []string{"postgres"}},
	{ID: "sql-server", Name: "SQL Server", Category: databases, SuggestedPorts: []int{1433}, Providers: []string{"sql-server"}},
	{ID: "mysql", Name: "MySQL / MariaDB", Category: databases, SuggestedPorts: []int{3306}, Providers: []string{"mysql"}},
	{ID: "mongodb", Name: "MongoDB", Category: databases, SuggestedPorts: []int{27017}, Providers: []string{"mongodb"}},
	{ID: "redis", Name: "Redis", Category: databases, SuggestedPorts: []int{6379}, Providers: []string{"redis"}},
	{ID: "clickhouse", Name: "ClickHouse", Category: databases, SuggestedPorts: []int{8123, 8443, 9000, 9440}},
	{ID: "kafka", Name: "Apache Kafka", Category: messaging, SuggestedPorts: []int{9092}, Providers: []string{"kafka"}},
	{ID: "rabbitmq", Name: "RabbitMQ", Category: messaging, SuggestedPorts: []int{5672, 5671, 15672, 15671}, Providers: []string{"rabbitmq"}},
	{ID: "nats", Name: "NATS", Category: messaging, SuggestedPorts: []int{4222}, Providers: []string{"nats"}},
	{ID: "pulsar", Name: "Apache Pulsar", Category: messaging, SuggestedPorts: []int{6650, 6651, 8080, 8443}},
	{ID: "elasticsearch", Name: "Elasticsearch", Category: search, SuggestedPorts: []int{9200}},
	{ID: "opensearch", Name: "OpenSearch", Category: search, SuggestedPorts: []int{9200}},
	{ID: "s3", Name: "S3-compatible storage", Category: objectStorage, SuggestedPorts: []int{443}},
	{ID: "minio", Name: "MinIO", Category: objectStorage, SuggestedPorts: []int{9000}},
	{ID: "dns", Name: "DNS", Category: infrastructure, SuggestedPorts: []int{53}, Providers: []string{"dns"}},
	{ID: "smtp", Name: "SMTP", Category: infrastructure, SuggestedPorts: []int{25, 587, 465}, Providers: []string{"smtp"}},
	{ID: "ldap", Name: "LDAP / LDAPS", Category: infrastructure, SuggestedPorts: []int{389, 636}},
	{ID: "tcp", Name: "TCP", Category: connectivity, Providers: []string{"tcp"}},
	{ID: "tls", Name: "TLS", Category: connectivity, SuggestedPorts: []int{443}, Providers: []string{"tls"}},
}

func IsTechnology(id string) bool {
	return slices.ContainsFunc(technologies, func(item Technology) bool { return item.ID == id })
}

func Technologies() []Technology {
	items := make([]Technology, 0, len(technologies))
	for _, technology := range technologies {
		technology.Providers = slices.Clone(technology.Providers)
		technology.Operations = []string{}
		for _, p := range providers {
			if !slices.Contains(technology.Providers, p.ID) {
				continue
			}
			for _, op := range supportedOperations(p) {
				if !slices.Contains(technology.Operations, op) && fixedHTTPDefinition(op) == nil {
					technology.Operations = append(technology.Operations, op)
				}
			}
		}
		for _, op := range fixedHTTPOperations {
			if op.technology == technology.ID {
				technology.Operations = append(technology.Operations, op.ID)
				for _, protocol := range []string{"http", "https"} {
					if !slices.Contains(technology.Providers, protocol) {
						technology.Providers = append(technology.Providers, protocol)
					}
				}
			}
		}
		items = append(items, technology)
	}
	return items
}
