// Command alauda-executor runs one operator-installed credentialless check.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/company/service-registry/internal/health"
)

func readDocument(path string, out any) error {
	const limit = 16 << 10
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return errors.New("unavailable or oversized local document")
	}
	file, err := os.Open(path)
	if err != nil {
		return errors.New("unavailable local document")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) > limit {
		return errors.New("invalid local document")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(out) != nil || decoder.Decode(new(any)) != io.EOF {
		return errors.New("invalid local document schema")
	}
	return nil
}

func run(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("alauda-executor", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	policyFile := flags.String("policy", "", "operator-installed JSON policy")
	jobFile := flags.String("request", "", "one local invocation")
	describe := flags.Bool("revisions", false, "print current revisions without executing")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *policyFile == "" || *describe == (*jobFile != "") {
		return errors.New("use -policy FILE with either -revisions or -request FILE")
	}
	var policy health.LocalPolicy
	if err := readDocument(*policyFile, &policy); err != nil {
		return err
	}
	if *describe {
		executor, err := health.NewLocalExecution(policy)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(executor.Revisions())
	}
	var request health.LocalRequest
	if err := readDocument(*jobFile, &request); err != nil {
		return err
	}
	var executor *health.LocalExecution
	var err error
	if request.Managed != nil && request.Network != nil {
		executor, err = health.CentralAgentExecution(policy, *request.Managed, *request.Network)
	} else if request.Managed != nil && request.Network == nil {
		executor, err = health.ManagedExecution(policy, *request.Managed)
	} else {
		executor, err = health.NewLocalExecutionFor(policy, request.ConfigurationID)
	}
	if err != nil {
		return err
	}
	result, err := executor.Run(ctx, request)
	if err != nil {
		return err
	}
	diagnostic := health.ResultDiagnostic(result)
	if diagnostic == nil || diagnostic.Evidence == nil {
		return errors.New("execution evidence unavailable")
	}
	if err = json.NewEncoder(out).Encode(struct {
		health.LocalRevisions
		ConfigurationID string             `json:"configurationId"`
		Diagnostic      *health.Diagnostic `json:"diagnostic"`
	}{request.LocalRevisions, request.ConfigurationID, diagnostic}); err != nil {
		return errors.New("could not write evidence")
	}
	if diagnostic.Evidence.Outcome != "Passed" {
		return errors.New("verification objective was not met")
	}
	return nil
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
