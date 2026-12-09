package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/company/service-registry/internal/secrets"
	"github.com/spf13/cobra"
)

func newSecretCacheCommand() *cobra.Command {
	const policyPath = "/api/v1/settings/secret-cache"
	const referencePath = "/api/v1/settings/secret-references/"
	cache := &cobra.Command{Use: "secret-cache", Short: "Manage Core's secret resolution cache"}
	for _, action := range []struct{ name, method, description string }{
		{"configuration", http.MethodGet, "Inspect the effective cache policy"},
		{"configure", http.MethodPut, "Replace the cache policy using its current revision"},
		{"invalidate-all", http.MethodDelete, "Invalidate all cached secret values"},
	} {
		var file string
		cmd := &cobra.Command{Use: action.name, Short: action.description, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
			client := newNoRedirectHTTPClient()
			var out secrets.CachePolicy
			if action.method == http.MethodPut {
				data, err := readSecurityRequest(file)
				if err != nil {
					return err
				}
				if err := doJSONWithClient(client, action.method, policyPath, bytes.NewReader(data), &out); err != nil {
					return err
				}
			} else if err := doJSONWithClient(client, action.method, policyPath, nil, &out); err != nil {
				return err
			}
			printAny(out)
			return nil
		}}
		if action.method == http.MethodPut {
			cmd.Flags().StringVar(&file, "file", "", "Policy JSON from the configuration command, with the current revision")
		}
		cache.AddCommand(cmd)
	}
	cache.AddCommand(
		&cobra.Command{Use: "show SECRET_ID", Short: "Inspect cache metadata for a registered secret", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
			var out secrets.CacheMetadata
			if err := doJSONWithClient(newNoRedirectHTTPClient(), http.MethodGet, referencePath+url.PathEscape(args[0])+"/cache", nil, &out); err != nil {
				return err
			}
			printAny(out)
			return nil
		}},
		&cobra.Command{Use: "invalidate SECRET_ID", Short: "Invalidate all cached values for a registered secret", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
			if err := doJSONWithClient(newNoRedirectHTTPClient(), http.MethodDelete, referencePath+url.PathEscape(args[0])+"/cache", nil, nil); err != nil {
				return err
			}
			printAny(map[string]string{"status": "Invalidated"})
			return nil
		}},
	)
	var revision int64
	var environment string
	test := &cobra.Command{Use: "test SECRET_ID", Short: "Test fresh resolution and display the masked outcome", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		if revision < 1 {
			return fmt.Errorf("--revision must be the current secret revision")
		}
		body, err := json.Marshal(map[string]any{"revision": revision, "environmentId": environment})
		if err != nil {
			return err
		}
		var out struct {
			Result string `json:"result"`
		}
		if err := doJSONWithClient(newNoRedirectHTTPClient(), http.MethodPost, referencePath+url.PathEscape(args[0])+"/test", bytes.NewReader(body), &out); err != nil {
			return err
		}
		printAny(map[string]string{"result": out.Result})
		return nil
	}}
	test.Flags().Int64Var(&revision, "revision", 0, "Current registered secret revision")
	test.Flags().StringVar(&environment, "environment-id", "", "Environment ID for a provider-mapped secret")
	cache.AddCommand(test)
	return cache
}
