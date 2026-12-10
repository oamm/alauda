package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/spf13/cobra"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
)

// Security diagnostics are authenticated server operations. The CLI deliberately
// knows no policy matching, normalization, precedence or eligibility semantics.
func newSecurityCommand() *cobra.Command {
	security := &cobra.Command{Use: "security", Short: "Inspect effective server security configuration"}
	policies := &cobra.Command{Use: "network-policies", Short: "Inspect and evaluate outbound policies"}
	for _, op := range []struct{ name, path, description string }{
		{"configuration", "/configuration", "Inspect effective configuration and its revision"},
		{"blocked", "", "Inspect blocked outbound destinations"},
		{"list", "", "List configured and inherited network policies"},
	} {
		var pageToken string
		var pageSize int
		var environment, source string
		command := &cobra.Command{Use: op.name, Short: op.description, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			var out any
			path := "/api/v1/security/network-policies" + op.path
			if op.name == "list" || op.name == "blocked" {
				if op.name == "blocked" {
					path = "/api/v1/security/blocked-destinations"
				}
				query := url.Values{"pageSize": {strconv.Itoa(pageSize)}, "pageToken": {pageToken}}
				if environment != "" {
					query.Set("environmentId", environment)
				}
				if source != "" {
					query.Set("source", source)
				}
				path += "?" + query.Encode()
			}
			if err := doJSON(http.MethodGet, path, nil, &out); err != nil {
				return err
			}
			printAny(out)
			return nil
		}}
		if op.name == "list" || op.name == "blocked" {
			command.Flags().IntVar(&pageSize, "page-size", 25, "Page size 1..100 (validated by server)")
			command.Flags().StringVar(&pageToken, "page-token", "", "Returned next page token")
		}
		if op.name == "list" {
			command.Flags().StringVar(&environment, "environment-id", "", "Show policies applicable to an environment ID")
			command.Flags().StringVar(&source, "source", "", "Show scope for Core, Agent, or a specific Agent ID")
		}
		policies.AddCommand(command)
	}
	inspect := &cobra.Command{Use: "show ID", Short: "Inspect a network rule", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		var out any
		if err := doJSON(http.MethodGet, "/api/v1/security/network-policies/"+url.PathEscape(args[0]), nil, &out); err != nil {
			return err
		}
		printAny(out)
		return nil
	}}
	policies.AddCommand(inspect)
	for _, operation := range []struct{ use, method, description string }{
		{"create", http.MethodPost, "Create a reviewed network rule"},
		{"update ID", http.MethodPut, "Update a rule using its current version (including enabled state)"},
		{"delete ID", http.MethodDelete, "Delete a rule using its current version"},
	} {
		var inputFile string
		command := &cobra.Command{Use: operation.use, Short: operation.description, RunE: func(cmd *cobra.Command, args []string) error {
			data, err := readSecurityRequest(inputFile)
			if err != nil {
				return err
			}
			path := "/api/v1/security/network-policies"
			if len(args) != 0 {
				path += "/" + url.PathEscape(args[0])
			}
			var out any
			if err = doJSON(operation.method, path, bytes.NewReader(data), &out); err != nil {
				return err
			}
			printAny(out)
			return nil
		}}
		if operation.method == http.MethodPost {
			command.Args = cobra.NoArgs
		} else {
			command.Args = cobra.ExactArgs(1)
		}
		command.Flags().StringVar(&inputFile, "file", "", "Reviewed JSON rule; update/delete require the current version; justification is optional")
		policies.AddCommand(command)
	}
	var file string
	evaluate := &cobra.Command{Use: "evaluate", Short: "Evaluate a connection, saved check or draft policy", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		data, err := readSecurityRequest(file)
		if err != nil {
			return err
		}
		var out any
		if err := doJSON(http.MethodPost, "/api/v1/security/network-policies/evaluate", bytes.NewReader(data), &out); err != nil {
			return err
		}
		printAny(out)
		return nil
	}}
	evaluate.Flags().StringVar(&file, "file", "", "JSON connection context or healthCheckId; optional mode: policy-only (default) or validate-destination for Core services; drafts are policy-only")
	policies.AddCommand(evaluate)
	security.AddCommand(policies, newHTTPAPICommand(), newSecretCacheCommand(), newSecretVerificationCommand(false), newSecretVerificationCommand(true))
	return security
}

func newHTTPAPICommand() *cobra.Command {
	const path = "/api/v1/settings/tls/http-api"
	root := &cobra.Command{Use: "http-api", Short: "Manage trusted HTTP source networks"}
	for _, op := range []struct{ name, method, suffix, description string }{
		{"configuration", http.MethodGet, "", "Inspect the effective HTTP source policy"},
		{"validate", http.MethodPost, "/validate", "Validate and classify proposed source networks"},
		{"configure", http.MethodPut, "", "Apply a complete policy using its current revision"},
	} {
		var file string
		command := &cobra.Command{Use: op.name, Short: op.description, Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
			var input io.Reader
			if op.method != http.MethodGet {
				data, err := readSecurityRequest(file)
				if err != nil {
					return err
				}
				input = bytes.NewReader(data)
			}
			var out any
			if err := doJSONWithClient(newNoRedirectHTTPClient(), op.method, path+op.suffix, input, &out); err != nil {
				return err
			}
			printAny(out)
			return nil
		}}
		if op.method != http.MethodGet {
			command.Flags().StringVar(&file, "file", "", "JSON policy input")
		}
		root.AddCommand(command)
	}
	return root
}

// Keep administration inputs bounded and local. Policy validation and authorization
// belong to the server, including for requests that omit justification.
func readSecurityRequest(file string) ([]byte, error) {
	if file == "" {
		return nil, fmt.Errorf("--file is required")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("unable to open security request file")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
		return nil, fmt.Errorf("security request requires a regular JSON file within 16 KiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil || len(data) > 16384 || !json.Valid(data) {
		return nil, fmt.Errorf("security request requires valid JSON within 16 KiB")
	}
	return data, nil
}
