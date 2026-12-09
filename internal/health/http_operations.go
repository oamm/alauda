package health

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

type fixedHTTPOperation struct {
	OperationDefinition
	technology string
	verifyBody func(map[string]string, []byte) bool
}

var clusterStatusField = Field{Key: "acceptedClusterHealth", Label: "Accepted cluster health", Options: []string{"green", "yellow"}, Default: "green"}

var httpAuthentication = []string{"HttpsBearer", "HttpsBasic", "HttpsApiKey"}

var fixedHTTPOperations = []fixedHTTPOperation{
	{OperationDefinition{ID: "clickhouse-http-ping", Name: "ClickHouse HTTP ping", Category: "Protocol",
		Description: "Expects HTTP 200 and the ClickHouse Ok. response.", Path: "/ping", HTTPPort: 8123, HTTPSPort: 8443, Authentication: []string{"HttpsBasic"}}, "clickhouse",
		func(_ map[string]string, body []byte) bool { return bytes.Equal(bytes.TrimSpace(body), []byte("Ok.")) }},
	{OperationDefinition{ID: "rabbitmq-management-readiness", Name: "RabbitMQ management readiness", Category: "Readiness",
		Description: "Checks whether the management API reports that the node can serve clients.", Path: "/api/health/checks/ready-to-serve-clients",
		HTTPPort: 15672, HTTPSPort: 15671, Authentication: []string{"HttpsBasic"}}, "rabbitmq", nil},
	{OperationDefinition{ID: "elasticsearch-cluster-health", Name: "Elasticsearch cluster health", Category: "Readiness",
		Description: "Checks the cluster health status using the monitoring API.", Path: "/_cluster/health",
		HTTPPort: 9200, HTTPSPort: 9200, Parameter: &clusterStatusField, Authentication: httpAuthentication}, "elasticsearch", clusterHealth},
	{OperationDefinition{ID: "opensearch-cluster-health", Name: "OpenSearch cluster health", Category: "Readiness",
		Description: "Checks the cluster health status using the monitoring API.", Path: "/_cluster/health",
		HTTPPort: 9200, HTTPSPort: 9200, Parameter: &clusterStatusField, Authentication: httpAuthentication}, "opensearch", clusterHealth},
	{OperationDefinition{ID: "minio-liveness", Name: "MinIO liveness", Category: "Protocol",
		Description: "Checks whether the MinIO node is live.", Path: "/minio/health/live", HTTPPort: 9000, HTTPSPort: 9000}, "minio", nil},
	{OperationDefinition{ID: "minio-readiness", Name: "MinIO readiness", Category: "Readiness",
		Description: "Checks whether the MinIO node is ready to serve requests.", Path: "/minio/health/ready", HTTPPort: 9000, HTTPSPort: 9000}, "minio", nil},
}

func fixedHTTPDefinition(id string) *fixedHTTPOperation {
	for i := range fixedHTTPOperations {
		if fixedHTTPOperations[i].ID == id {
			return &fixedHTTPOperations[i]
		}
	}
	return nil
}

// EffectiveHTTPPath is shared by requests, credentials and stored evidence.
func EffectiveHTTPPath(config map[string]string, inherited string) string {
	if op := fixedHTTPDefinition(config[OperationKey]); op != nil {
		return op.Path
	}
	if inherited == "" {
		inherited = "/"
	}
	return setting(config, "path", inherited)
}

func httpExpectedStatus(config map[string]string) string {
	if fixedHTTPDefinition(config[OperationKey]) != nil {
		return "200"
	}
	return setting(config, "expectedStatus", "200-299")
}

func evaluateHTTPOperationBody(config map[string]string, body io.Reader) error {
	op := fixedHTTPDefinition(config[OperationKey])
	if op == nil {
		return evaluateHTTPBody(config, body)
	}
	if op.verifyBody == nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(body, maxHTTPAssertionBody+1))
	if err != nil {
		return err
	}
	if len(raw) > maxHTTPAssertionBody || !op.verifyBody(config, raw) {
		return errHTTPAssertion
	}
	return nil
}

func httpMethod(config map[string]string) string {
	if fixedHTTPDefinition(config[OperationKey]) != nil {
		return http.MethodGet
	}
	return setting(config, "httpMethod", http.MethodGet)
}

func clusterHealth(config map[string]string, body []byte) bool {
	var response struct {
		Status   string `json:"status"`
		TimedOut bool   `json:"timed_out"`
	}
	return json.Unmarshal(body, &response) == nil && !response.TimedOut &&
		(response.Status == "green" || response.Status == "yellow" && config[clusterStatusField.Key] == "yellow")
}
