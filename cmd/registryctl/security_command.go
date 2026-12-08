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
		{"list", "", "List configured and inherited network policies"},
	} {
		var pageToken string
		var pageSize int
		command := &cobra.Command{Use: op.name, Short: op.description, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			var out any
			path := "/api/v1/security/network-policies" + op.path
			if op.name == "list" {
				path += "?" + url.Values{"pageSize": {strconv.Itoa(pageSize)}, "pageToken": {pageToken}}.Encode()
			}
			if err := doJSON(http.MethodGet, path, nil, &out); err != nil {
				return err
			}
			printAny(out)
			return nil
		}}
		if op.name == "list" {
			command.Flags().IntVar(&pageSize, "page-size", 25, "Page size 1..100 (validated by server)")
			command.Flags().StringVar(&pageToken, "page-token", "", "Returned next page token")
		}
		policies.AddCommand(command)
	}
	var file string
	evaluate := &cobra.Command{Use: "evaluate", Short: "Evaluate a connection or saved health check offline on Core", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if file == "" {
			return fmt.Errorf("--file is required")
		}
		f, err := os.Open(file)
		if err != nil {
			return fmt.Errorf("unable to open evaluation file")
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
			return fmt.Errorf("evaluation requires a regular JSON file within 16 KiB")
		}
		data, err := io.ReadAll(io.LimitReader(f, 16385))
		if err != nil || len(data) > 16384 || !json.Valid(data) {
			return fmt.Errorf("evaluation requires valid JSON within 16 KiB")
		}
		var out any
		if err := doJSON(http.MethodPost, "/api/v1/security/network-policies/evaluate", bytes.NewReader(data), &out); err != nil {
			return err
		}
		printAny(out)
		return nil
	}}
	evaluate.Flags().StringVar(&file, "file", "", "JSON connection context or healthCheckId request (no credentials)")
	policies.AddCommand(evaluate)
	security.AddCommand(policies)
	return security
}
