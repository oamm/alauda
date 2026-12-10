package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"connectrpc.com/connect"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/gen/go/api/registry/v1/registryv1connect"
	"github.com/company/service-registry/internal/health"
	"github.com/spf13/cobra"
)

func newPublicBootstrapCommand(resource string) *cobra.Command {
	var key, name, description, technology string
	c := &cobra.Command{Use: "create", Short: "Explicitly create a " + resource, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if key == "" {
			return fmt.Errorf("--name or --key is required")
		}
		body := map[string]any{"name": key, "description": description}
		if resource == "environments" {
			body["key"] = key
			if name != "" {
				body["name"] = name
			}
		} else {
			if name != "" {
				body["displayName"] = name
			}
			if technology != "" {
				if !health.IsTechnology(technology) {
					return fmt.Errorf("unknown service technology")
				}
				body["metadata"] = map[string]string{health.TechnologyMetadataKey: technology}
			}
		}
		var out any
		if err := doJSON(http.MethodPost, "/api/v1/"+resource, strings.NewReader(mustJSON(body)), &out); err != nil {
			return err
		}
		if !cliConfig.Quiet {
			printPublicOutput(out)
		}
		return nil
	}}
	if resource == "environments" {
		c.Flags().StringVar(&key, "key", "", "Environment key")
	} else {
		c.Flags().StringVar(&key, "name", "", "Service key")
		c.Flags().StringVar(&technology, "technology", "", "Technology ID from the Service catalog")
	}
	c.Flags().StringVar(&name, "display-name", "", "Display name (defaults to key)")
	c.Flags().StringVar(&description, "description", "", "Description")
	return c
}

func newPublicEnvironmentsCommand() *cobra.Command {
	c := &cobra.Command{Use: "environments", Short: "Manage Environments by key"}
	var token string
	var size int
	list := &cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if size < 1 || size > 200 {
			return fmt.Errorf("--page-size must be between 1 and 200")
		}
		q := url.Values{"pageSize": {fmt.Sprint(size)}, "pageToken": {token}}
		var out any
		if err := doJSON(http.MethodGet, "/api/v1/environments?"+q.Encode(), nil, &out); err != nil {
			return err
		}
		printPublicOutput(out)
		return nil
	}}
	list.Flags().IntVar(&size, "page-size", 50, "Page size 1..200")
	list.Flags().StringVar(&token, "page-token", "", "Next page token")
	c.AddCommand(list, newPublicBootstrapCommand("environments"))
	return c
}

func newPublicHealthCommand() *cobra.Command {
	c := &cobra.Command{Use: "health", Short: "Manage Health Checks using public resource names"}
	checks := &cobra.Command{Use: "checks", Short: "Create, list and execute Health Checks"}
	for _, action := range []string{"list", "create", "run", "get", "delete", "availability"} {
		checks.AddCommand(newPublicHealthAction(action))
	}
	checks.AddCommand(newHealthConfigureCommand(), newHealthCredentialCommand(), newHealthPreviewCommand(), newHealthReferenceCommand())
	c.AddCommand(checks)
	results := &cobra.Command{Use: "results", Short: "Query Health results"}
	results.AddCommand(newPublicHealthResultsCommand())
	c.AddCommand(results, newServiceStatusCommand())
	agents := &cobra.Command{Use: "agents", Short: "Inspect assigned health check Agents"}
	agents.AddCommand(&cobra.Command{Use: "inspect AGENT_ID", Short: "Show execution readiness, synchronization and delivery", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := healthManagementClient(true)
			if err != nil {
				return err
			}
			var view any
			if err := doJSONWithClient(client, http.MethodGet, "/api/v1/settings/agents/"+url.PathEscape(args[0]), nil, &view); err != nil {
				return err
			}
			printPublicOutput(view)
			return nil
		}})
	agents.AddCommand(
		&cobra.Command{Use: "monitors AGENT_ID", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			return readExecutionAdmin(http.MethodGet, "/api/v1/settings/agents/"+url.PathEscape(args[0])+"/monitors", nil)
		}},
		newAgentRuntimeCommand(),
	)
	c.AddCommand(agents, newExecutionRequestsCommand())
	// Preserve the previous health alias grammar during migration.
	for _, legacy := range []*cobra.Command{newHealthCheckCreateCommand(), newHealthCheckListCommand(), newHealthCheckRunCommand()} {
		legacy.Deprecated = "use health checks commands with public resource names"
		c.AddCommand(legacy)
	}
	return c
}

func newServiceStatusCommand() *cobra.Command {
	request := func(path string, params url.Values) error {
		if len(params) > 0 {
			path += "?" + params.Encode()
		}
		var out any
		if err := doJSON(http.MethodGet, path, nil, &out); err != nil {
			return err
		}
		printAny(out)
		return nil
	}
	var history, environment string
	rangeQuery := func() url.Values {
		q := make(url.Values)
		if history != "" {
			q.Set("range", history)
		}
		return q
	}
	const settings = "/api/v1/settings/service-status"
	c := &cobra.Command{Use: "status", Short: "Read current Service Status and retained monitoring history", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			q := rangeQuery()
			if environment != "" {
				q.Set("environmentId", environment)
			}
			return request("/api/v1/health/service-status", q)
		}}
	c.PersistentFlags().StringVar(&history, "range", "", "History range: 1h, 6h, 24h, 7d, 30d, 90d (defaults to the configured range)")
	c.Flags().StringVar(&environment, "environment-id", "", "Scope the status snapshot to an authorized environment ID")
	c.AddCommand(
		&cobra.Command{Use: "configuration", Short: "Read saved status composition and public approvals", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return request(settings, nil) }},
		&cobra.Command{Use: "preview", Short: "Read the saved public projection as an administrator", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return request(settings+"/preview", rangeQuery()) }},
	)
	return c
}

func newPublicHealthResultsCommand() *cobra.Command {
	var service, env, instance, endpoint, check, from, to, token string
	var checkID string
	var size int
	c := &cobra.Command{Use: "list", Short: "List Service Health results by public names", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if checkID != "" {
			q := url.Values{"checkId": {checkID}, "from": {from}, "to": {to}, "pageSize": {fmt.Sprint(size)}, "pageToken": {token}}
			var out any
			if err := doJSON(http.MethodGet, "/api/v1/health/results?"+q.Encode(), nil, &out); err != nil {
				return err
			}
			printPublicOutput(out)
			return nil
		}
		if service == "" || publicEnvironment(cmd, env) == "" {
			return fmt.Errorf("--service and --environment are required")
		}
		q := url.Values{"environment": {publicEnvironment(cmd, env)}, "instance": {instance}, "endpoint": {endpoint}, "check": {check}, "from": {from}, "to": {to}, "pageSize": {fmt.Sprint(size)}, "pageToken": {token}}
		var out any
		if err := doJSON(http.MethodGet, "/api/v1/services/"+url.PathEscape(service)+"/health-results?"+q.Encode(), nil, &out); err != nil {
			return err
		}
		printPublicOutput(out)
		return nil
	}}
	c.Flags().StringVar(&service, "service", "", "Service key")
	c.Flags().StringVar(&env, "environment", "", "Environment key")
	c.Flags().StringVar(&instance, "instance", "", "Instance name filter")
	c.Flags().StringVar(&endpoint, "endpoint", "", "Endpoint name filter")
	c.Flags().StringVar(&check, "check", "", "Health Check name filter")
	c.Flags().StringVar(&checkID, "check-id", "", "List retained results for a Health Check ID")
	c.Flags().StringVar(&from, "from", "", "UTC RFC3339 timestamp")
	c.Flags().StringVar(&to, "to", "", "UTC RFC3339 timestamp")
	c.Flags().IntVar(&size, "page-size", 50, "Page size 1..200")
	c.Flags().StringVar(&token, "page-token", "", "Next page token")
	return c
}

func newPublicHealthAction(action string) *cobra.Command {
	var service, env, instance, endpoint, name, typ, token string
	var targetSource, address, directPath, checkID string
	var agentID string
	var enabled bool
	var interval, timeout, size, port int32
	var page int32
	var options []string
	c := &cobra.Command{Use: action, Short: action + " Health Checks by public names", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		environment := publicEnvironment(cmd, env)
		if action == "run" && agentID != "" && checkID == "" {
			return fmt.Errorf("--agent-id requires --check-id")
		}
		if checkID != "" {
			if service != "" || instance != "" || name != "" {
				return fmt.Errorf("--check-id cannot be combined with registered resource names")
			}
			ctx, cancel := newContext()
			defer cancel()
			client := registryv1connect.NewHealthServiceClient(newHTTPClient(), cliConfig.ServerURL)
			switch action {
			case "run":
				if agentID != "" {
					return runAssignedAgentCheck(cmd, agentID, checkID)
				}
				result, err := client.RunHealthCheck(ctx, connect.NewRequest(&v1.RunHealthCheckRequest{Id: checkID}))
				if err == nil {
					printProto(result.Msg)
				}
				return err
			case "get":
				result, err := client.GetHealthCheck(ctx, connect.NewRequest(&v1.GetHealthCheckRequest{Id: checkID}))
				if err == nil {
					printProto(result.Msg)
				}
				return err
			case "delete":
				_, err := client.DeleteHealthCheck(ctx, connect.NewRequest(&v1.DeleteHealthCheckRequest{Id: checkID}))
				return err
			case "availability":
				result, err := client.GetAvailability(ctx, connect.NewRequest(&v1.GetAvailabilityRequest{HealthCheckId: checkID}))
				if err == nil {
					printProto(result.Msg)
				}
				return err
			}
		}
		if action == "get" || action == "delete" || action == "availability" {
			return fmt.Errorf("--check-id is required")
		}
		if action == "create" && targetSource == "direct" {
			if service != "" || instance != "" || endpoint != "" || environment == "" || address == "" || name == "" {
				return fmt.Errorf("direct checks require --environment, --address and --name; omit registered target flags")
			}
			target, err := cliDirectHealthTarget(environment, address, port, directPath)
			if err != nil {
				return err
			}
			checkType, err := parseHealthCheckTypeFlag(typ)
			if err != nil {
				return err
			}
			metadata := map[string]string{}
			if err = healthCheckOptions(metadata, options); err != nil {
				return err
			}
			ctx, cancel := newContext()
			defer cancel()
			client := registryv1connect.NewHealthServiceClient(newHTTPClient(), cliConfig.ServerURL)
			result, err := client.CreateHealthCheck(ctx, connect.NewRequest(&v1.CreateHealthCheckRequest{
				AgentId: &agentID, Name: name, DirectTarget: target, Type: checkType, Enabled: enabled, IntervalSeconds: interval, TimeoutSeconds: timeout,
				Metadata: metadata, FailuresBeforeUnhealthy: 3, SuccessesBeforeHealthy: 2,
			}))
			if err == nil {
				printProto(result.Msg)
			}
			return err
		}
		if action == "list" && service == "" && instance == "" {
			if token != "" {
				return fmt.Errorf("use --page for the global check list")
			}
			q := url.Values{"targetSource": {targetSource}, "page": {fmt.Sprint(page)}, "pageSize": {fmt.Sprint(size)}}
			if environment != "" {
				target, err := cliDirectHealthTarget(environment, "", 0, "")
				if err != nil {
					return err
				}
				q.Set("environmentId", target.EnvironmentId)
			}
			var out any
			if err := doJSON(http.MethodGet, "/api/v1/health/checks?"+q.Encode(), nil, &out); err != nil {
				return err
			}
			printPublicOutput(out)
			return nil
		}
		if action == "list" && targetSource != "" && targetSource != "registered" {
			return fmt.Errorf("use the global check list to filter for direct targets")
		}
		if action == "create" && (targetSource != "" && targetSource != "registered" || address != "" || port != 0 || directPath != "") {
			return fmt.Errorf("use --target-source direct for a destination configured directly")
		}
		if service == "" || environment == "" || instance == "" {
			return fmt.Errorf("--service, --environment and --instance are required")
		}
		path := "/api/v1/services/" + url.PathEscape(service) + "/instances/" + url.PathEscape(instance) + "/health-checks"
		q := url.Values{"environment": {environment}, "pageToken": {token}, "pageSize": {fmt.Sprint(size)}}
		method := http.MethodGet
		var body *strings.Reader
		if action == "create" {
			if name == "" || endpoint == "" {
				return fmt.Errorf("--name and --endpoint are required")
			}
			method = http.MethodPost
			metadata := map[string]string{}
			if err := healthCheckOptions(metadata, options); err != nil {
				return err
			}
			body = strings.NewReader(mustJSON(map[string]any{"agentId": agentID, "name": name, "endpoint": endpoint, "type": typ, "enabled": enabled, "intervalSeconds": interval, "timeoutSeconds": timeout, "metadata": metadata}))
		}
		if action == "run" {
			if name == "" {
				return fmt.Errorf("--name is required")
			}
			method = http.MethodPost
			path += "/" + url.PathEscape(name) + "/run"
		}
		var out any
		var err error
		if body == nil {
			err = doJSON(method, path+"?"+q.Encode(), nil, &out)
		} else {
			err = doJSON(method, path+"?"+q.Encode(), body, &out)
		}
		if err != nil {
			return err
		}
		printPublicOutput(out)
		return nil
	}}
	c.Flags().StringVar(&service, "service", "", "Service key")
	c.Flags().StringVar(&env, "environment", "", "Environment key")
	c.Flags().StringVar(&instance, "instance", "", "Instance name")
	c.Flags().StringVar(&name, "name", "", "Health Check name")
	if action == "create" {
		c.Flags().StringVar(&agentID, "agent-id", "", "Assign an eligible Agent over HTTPS")
		c.Flags().StringVar(&targetSource, "target-source", "", "Target source: registered or direct")
		c.Flags().StringVar(&address, "address", "", "Direct target hostname, IP address or DNS query name")
		c.Flags().Int32Var(&port, "port", 0, "Direct target port (omit for DNS)")
		c.Flags().StringVar(&directPath, "path", "", "Direct HTTP path")
		c.Flags().StringVar(&endpoint, "endpoint", "", "Endpoint name")
		c.Flags().StringVar(&typ, "type", "http", "Monitoring protocol")
		c.Flags().StringArrayVar(&options, "set", nil, "Non-secret check setting (key=value; repeatable)")
		c.Flags().BoolVar(&enabled, "enabled", true, "Enabled")
		c.Flags().Int32Var(&interval, "interval-seconds", 30, "Check interval")
		c.Flags().Int32Var(&timeout, "timeout-seconds", 5, "Execution timeout")
	}
	if action == "list" {
		c.Flags().StringVar(&targetSource, "target-source", "", "Filter the global check list by registered or direct")
		c.Flags().Int32Var(&page, "page", 1, "Page number for the global check list")
	}
	if action == "run" || action == "get" || action == "delete" || action == "availability" {
		c.Flags().StringVar(&checkID, "check-id", "", "Health Check ID")
	}
	if action == "run" {
		c.Flags().StringVar(&agentID, "agent-id", "", "Run the saved check through this assigned Agent")
	}
	c.Flags().StringVar(&token, "page-token", "", "Next page token")
	c.Flags().Int32Var(&size, "page-size", 50, "Page size (global list: 25, 50 or 100)")
	return c
}

func runAssignedAgentCheck(_ *cobra.Command, agentID, checkID string) error {
	client := newNoRedirectHTTPClient()
	path := "/api/v1/settings/agents/" + url.PathEscape(agentID)
	var monitors []struct{ ID, DesiredRevision, Status string }
	if err := doJSONWithClient(client, http.MethodGet, path+"/monitors", nil, &monitors); err != nil {
		return err
	}
	for _, monitor := range monitors {
		if monitor.ID != checkID {
			continue
		}
		if monitor.Status != "Synchronized" {
			return fmt.Errorf("wait for the Agent to apply this monitor revision (%s)", monitor.Status)
		}
		var job map[string]string
		body := strings.NewReader(mustJSON(map[string]string{"healthCheckId": checkID, "requiredRevision": monitor.DesiredRevision}))
		if err := doJSONWithClient(client, http.MethodPost, path+"/test", body, &job); err != nil {
			return err
		}
		printPublicOutput(job)
		return nil
	}
	return fmt.Errorf("the health check is not assigned to the selected Agent")
}

func newAgentRuntimeCommand() *cobra.Command {
	var polling int
	command := &cobra.Command{Use: "runtime AGENT_ID", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return readExecutionAdmin(http.MethodPut, "/api/v1/settings/agents/"+url.PathEscape(args[0])+"/runtime",
			strings.NewReader(mustJSON(map[string]int{"requestPollSeconds": polling})))
	}}
	command.Flags().IntVar(&polling, "request-poll-seconds", 0, "Set 15?300 seconds, or 0 to inherit")
	_ = command.MarkFlagRequired("request-poll-seconds")
	return command
}

func newExecutionRequestsCommand() *cobra.Command {
	const path = "/api/v1/settings/execution-requests"
	root := &cobra.Command{Use: "requests", Short: "Inspect and cancel queued Agent executions"}
	filters := url.Values{}
	list := &cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		for _, key := range []string{"agent", "environment", "status", "search", "pageToken"} {
			if value, _ := cmd.Flags().GetString(key); value != "" {
				filters.Set(key, value)
			}
		}
		return readExecutionAdmin(http.MethodGet, path+"?"+filters.Encode(), nil)
	}}
	for _, key := range []string{"agent", "environment", "status", "search", "pageToken"} {
		list.Flags().String(key, "", "Filter by "+key)
	}
	root.AddCommand(list,
		&cobra.Command{Use: "get REQUEST_ID", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			return readExecutionAdmin(http.MethodGet, path+"/"+url.PathEscape(args[0]), nil)
		}},
		&cobra.Command{Use: "cancel REQUEST_ID", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			return readExecutionAdmin(http.MethodPost, path+"/"+url.PathEscape(args[0])+"/cancel", nil)
		}})
	return root
}

func readExecutionAdmin(method, path string, body io.Reader) error {
	client, err := healthManagementClient(true)
	if err != nil {
		return err
	}
	var out any
	if err := doJSONWithClient(client, method, path, body, &out); err != nil {
		return err
	}
	if out != nil {
		printPublicOutput(out)
	}
	return nil
}

func cliDirectHealthTarget(environment, address string, port int32, path string) (*v1.DirectHealthTarget, error) {
	var result struct {
		ID string `json:"id"`
	}
	if err := doJSON(http.MethodGet, "/api/v1/environments/"+url.PathEscape(environment), nil, &result); err != nil {
		return nil, err
	}
	if result.ID == "" {
		return nil, fmt.Errorf("the environment response has no ID")
	}
	return &v1.DirectHealthTarget{EnvironmentId: result.ID, Address: address, Port: port, Path: path}, nil
}
