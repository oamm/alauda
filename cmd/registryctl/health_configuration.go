package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"connectrpc.com/connect"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/gen/go/api/registry/v1/registryv1connect"
	"github.com/company/service-registry/internal/secrets"
	"github.com/spf13/cobra"
)

func healthCheckOptions(metadata map[string]string, options []string) error {
	for _, setting := range options {
		key, value, ok := strings.Cut(setting, "=")
		if !ok || key == "" {
			return errors.New("each setting must have a key and value separated by =")
		}
		if value == "" {
			delete(metadata, key)
		} else {
			metadata[key] = value
		}
	}
	return nil
}

func newHealthConfigureCommand() *cobra.Command {
	var options []string
	var enabled bool
	var interval, timeout int32
	var environment, address, path, instanceID, endpointID, agentID, executionEnvironmentID string
	var port int32
	c := &cobra.Command{Use: "configure CHECK_ID", Short: "Update check settings or enable and disable a check", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := newContext()
			defer cancel()
			client := registryv1connect.NewHealthServiceClient(newHTTPClient(), cliConfig.ServerURL)
			current, err := client.GetHealthCheck(ctx, connect.NewRequest(&v1.GetHealthCheckRequest{Id: args[0]}))
			if err != nil {
				return err
			}
			check := current.Msg.GetHealthCheck()
			req := &v1.UpdateHealthCheckRequest{Id: check.Id, Enabled: check.Enabled, IntervalSeconds: check.IntervalSeconds,
				TimeoutSeconds: check.TimeoutSeconds, FailuresBeforeUnhealthy: check.FailuresBeforeUnhealthy,
				SuccessesBeforeHealthy: check.SuccessesBeforeHealthy, Description: check.Description}
			if environment != "" || address != "" || port != 0 || path != "" {
				if environment == "" || address == "" || instanceID != "" || endpointID != "" {
					return errors.New("a direct target requires --environment and --address, without registered target flags")
				}
				req.DirectTarget, err = cliDirectHealthTarget(environment, address, port, path)
				if err != nil {
					return err
				}
			} else if instanceID != "" || endpointID != "" {
				if instanceID == "" {
					return errors.New("--instance-id is required with --endpoint-id")
				}
				req.InstanceId, req.EndpointId = instanceID, endpointID
			}
			if cmd.Flags().Changed("agent-id") {
				req.AgentId = &agentID
			}
			req.ExecutionEnvironmentId = executionEnvironmentID
			if cmd.Flags().Changed("enabled") {
				req.Enabled = enabled
			}
			if cmd.Flags().Changed("interval-seconds") {
				req.IntervalSeconds = interval
			}
			if cmd.Flags().Changed("timeout-seconds") {
				req.TimeoutSeconds = timeout
			}
			if len(options) > 0 {
				req.Metadata = check.Metadata
				if req.Metadata == nil {
					req.Metadata = map[string]string{}
				}
				if err := healthCheckOptions(req.Metadata, options); err != nil {
					return err
				}
				for _, option := range options {
					if strings.HasPrefix(option, "authenticationMode=") {
						delete(req.Metadata, "operation")
						break
					}
				}
				req.ReplaceConfiguration = true
			}
			result, err := client.UpdateHealthCheck(ctx, connect.NewRequest(req))
			if err == nil {
				printProto(result.Msg)
			}
			return err
		}}
	c.Flags().StringArrayVar(&options, "set", nil, "Non-secret check setting (key=value; empty value removes it)")
	c.Flags().BoolVar(&enabled, "enabled", false, "Enable or disable the check")
	c.Flags().Int32Var(&interval, "interval-seconds", 0, "Check interval")
	c.Flags().Int32Var(&timeout, "timeout-seconds", 0, "Execution timeout")
	c.Flags().StringVar(&environment, "environment", "", "Environment key for a direct target")
	c.Flags().StringVar(&address, "address", "", "Hostname, IP address or DNS query name for a direct target")
	c.Flags().Int32Var(&port, "port", 0, "Direct target port (omit for DNS)")
	c.Flags().StringVar(&path, "path", "", "Direct target HTTP path")
	c.Flags().StringVar(&instanceID, "instance-id", "", "Associate the check with this registered instance")
	c.Flags().StringVar(&endpointID, "endpoint-id", "", "Registered endpoint ID")
	c.Flags().StringVar(&agentID, "agent-id", "", "Select an eligible Agent over HTTPS or use --agent-id= for Core")
	c.Flags().StringVar(&executionEnvironmentID, "execution-environment-id", "", "Environment ID for a registered target")
	return c
}

func newHealthCredentialCommand() *cobra.Command {
	root := &cobra.Command{Use: "credential", Short: "Manage a check's direct credentials over HTTPS"}
	for action, method := range map[string]string{"status": http.MethodGet, "replace": http.MethodPut, "remove": http.MethodDelete} {
		root.AddCommand(&cobra.Command{Use: action + " CHECK_ID", Args: cobra.ExactArgs(1),
			Short: map[string]string{"status": "Show whether credentials are stored", "replace": "Read username and secret as JSON on stdin", "remove": "Remove stored credentials"}[action],
			RunE: func(cmd *cobra.Command, args []string) error {
				client, err := healthManagementClient(true)
				if err != nil {
					return err
				}
				var body io.Reader
				if method == http.MethodPut {
					raw, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 8193))
					defer clear(raw)
					if err != nil || len(raw) > 8192 || !json.Valid(raw) {
						return errors.New("provide one credential JSON document on stdin, up to 8192 bytes")
					}
					body = bytes.NewReader(raw)
				}
				var result struct {
					Configured bool `json:"configured"`
				}
				err = doJSONWithClient(client, method, "/api/v1/security/health-credentials/"+url.PathEscape(args[0]), body, &result)
				if err == nil {
					printAny(result)
				}
				return err
			}})
	}
	return root
}

func healthManagementClient(requireTLS bool) (*http.Client, error) {
	if requireTLS {
		endpoint, err := url.Parse(cliConfig.ServerURL)
		if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil {
			return nil, errors.New("this health management operation requires a verified HTTPS server URL")
		}
	}
	return newNoRedirectHTTPClient(), nil
}

func newHealthPreviewCommand() *cobra.Command {
	return &cobra.Command{Use: "test", Short: "Test an unsaved check from JSON on stdin", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 8193))
			defer clear(raw)
			var request map[string]json.RawMessage
			if err != nil || len(raw) > 8192 || json.Unmarshal(raw, &request) != nil || request == nil {
				return errors.New("provide one check configuration object on stdin, up to 8192 bytes")
			}
			for _, value := range request {
				defer clear(value)
			}
			requiresTLS := false
			for key, value := range request {
				requiresTLS = requiresTLS || strings.EqualFold(key, "directCredentials") ||
					strings.EqualFold(key, "executionSource") && string(value) == `"Agent"` || strings.EqualFold(key, "agentId")
			}
			client, err := healthManagementClient(requiresTLS)
			if err != nil {
				return err
			}
			if requiresTLS && client.Timeout < 55*time.Second {
				client.Timeout = 55 * time.Second
			}
			var result any
			err = doJSONWithClient(client, http.MethodPost, "/api/v1/health/test/run", bytes.NewReader(raw), &result)
			if err == nil {
				printAny(result)
			}
			return err
		}}
}

func newHealthReferenceCommand() *cobra.Command {
	root := &cobra.Command{Use: "references", Short: "Manage Secret Provider reference mappings"}
	var credential, credentialRevision, user, userRevision, group, credentialMapping, userMapping string
	for _, action := range []string{"list", "bind", "remove"} {
		c := &cobra.Command{Use: action + " CHECK_ID", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				path := "/api/v1/settings/secret-bindings/" + url.PathEscape(args[0])
				var current struct {
					Binding                               secrets.Binding
					ConfigurationRevision, CheckUpdatedAt string
					Choices                               json.RawMessage
				}
				if err := doJSON(http.MethodGet, path, nil, &current); err != nil {
					return err
				}
				var result any
				var err error
				switch action {
				case "list":
					result = current
				case "bind":
					input := secrets.Binding{CredentialID: credential, CredentialStamp: credentialRevision,
						UsernameID: user, UsernameStamp: userRevision, GroupID: group, Revision: current.Binding.Revision,
						CredentialMappingID: credentialMapping, UsernameMappingID: userMapping,
						Configuration: current.ConfigurationRevision, Updated: current.CheckUpdatedAt}
					if user != "" {
						input.UsernameGroupID = group
					}
					err = doJSON(http.MethodPut, path, strings.NewReader(mustJSON(input)), &result)
				case "remove":
					err = doJSON(http.MethodDelete, path, strings.NewReader(mustJSON(map[string]string{"revision": current.Binding.Revision})), &result)
				}
				if err == nil {
					printAny(result)
				}
				return err
			}}
		if action == "bind" {
			c.Flags().StringVar(&group, "group-id", "", "Secret group identifier for the selected aliases")
			c.Flags().StringVar(&credentialMapping, "credential-mapping-id", "", "Stable mapping ID of the credential alias")
			c.Flags().StringVar(&userMapping, "username-mapping-id", "", "Stable mapping ID of the username alias")
			c.Flags().StringVar(&credential, "credential-id", "", "Credential reference identifier")
			c.Flags().StringVar(&credentialRevision, "credential-revision", "", "Credential reference revision")
			c.Flags().StringVar(&user, "username-id", "", "Username reference identifier")
			c.Flags().StringVar(&userRevision, "username-revision", "", "Username reference revision")
			_ = c.MarkFlagRequired("credential-id")
			_ = c.MarkFlagRequired("credential-revision")
		}
		root.AddCommand(c)
	}
	return root
}
