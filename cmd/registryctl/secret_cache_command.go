package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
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
	cache.AddCommand(newSecretVerificationTest(false, false))
	return cache
}

func newSecretVerificationCommand(group bool) *cobra.Command {
	name := "secrets"
	if group {
		name = "secret-groups"
	}
	root := &cobra.Command{Use: name, Short: "Verify registered or draft secret configuration"}
	root.AddCommand(newSecretVerificationTest(group, true))
	return root
}

func newSecretVerificationTest(group, allowDraft bool) *cobra.Command {
	path, resource := "/api/v1/settings/secret-references", "SECRET_ID"
	if group {
		path, resource = "/api/v1/settings/secret-groups", "GROUP_ID"
	}
	use, description, args := "test "+resource, "Test fresh resolution and display the masked outcome", cobra.ExactArgs(1)
	if allowDraft {
		use, description, args = "test ["+resource+"]", "Verify by ID or read draft JSON from stdin", cobra.MaximumNArgs(1)
	}

	var revision int64
	var environment string
	test := &cobra.Command{
		Use: use, Short: description, Args: args,
		RunE: func(cmd *cobra.Command, args []string) error {
			target := path + "/test"
			client := newNoRedirectHTTPClient()
			var body []byte
			if len(args) == 1 {
				target = path + "/" + url.PathEscape(args[0]) + "/test"
				options := map[string]any{"environmentId": environment}
				if !group {
					if revision < 1 {
						return errors.New("--revision must be the current secret revision")
					}
					options["revision"] = revision
				}
				body, _ = json.Marshal(options)
			} else {
				if environment != "" || revision != 0 {
					return errors.New("include the environment and revision for a draft in the JSON input")
				}
				var err error
				body, err = io.ReadAll(io.LimitReader(cmd.InOrStdin(), 65537))
				defer clear(body)
				trimmed := bytes.TrimSpace(body)
				if err != nil || len(body) > 65536 || len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(body) {
					return errors.New("provide one draft configuration object on stdin, up to 64 KiB")
				}
				if !group {
					client, err = healthManagementClient(true)
					if err != nil {
						return err
					}
				}
			}
			var result any = &secrets.VerificationResult{}
			if group {
				result = &secrets.GroupVerification{}
			}
			if err := doJSONWithClient(client, http.MethodPost, target, bytes.NewReader(body), result); err != nil {
				return err
			}
			printAny(result)
			return nil
		},
	}
	if !group {
		test.Flags().Int64Var(&revision, "revision", 0, "Current secret revision for a registered secret")
	}
	test.Flags().StringVar(&environment, "environment-id", "", "Execution environment to verify")
	return test
}
