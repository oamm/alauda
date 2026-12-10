//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/company/service-registry/internal/agentstate"
	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/health"
)

func renewSchedule(ctx context.Context, c *channel, store *agentstate.Store, id, revision string, policy health.LocalPolicy) error {
	current, err := store.Status(ctx, id)
	if err != nil {
		return errors.New("AgentStorageUnavailable")
	}
	var next agentwire.Schedule
	current.Schema = agentwire.ScheduleSchema
	status, err := c.send(ctx, "schedule/sync", c.token, current, &next)
	if status == http.StatusBadRequest && current.Applied == "" {
		// Older Core builds accept the original wire schema while upgrading Core first.
		current.Schema = 0
		status, err = c.send(ctx, "schedule/sync", c.token, current, &next)
	}
	if status == http.StatusNotFound && current.Applied == "" {
		// A Core from before schedule synchronization still leases the old jobs.
		return nil
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusGone {
		_ = store.Suspend(ctx, id)
	}
	if err != nil {
		return err
	}
	for _, check := range next.Checks {
		if check.CentralPolicy {
			if next.Network == nil {
				return reportSyncFailure(ctx, c, next, "AgentConfigurationRejected")
			}
			if _, err := health.CentralAgentExecution(policy, check.Definition, *next.Network); err != nil {
				return reportSyncFailure(ctx, c, next, "AgentConfigurationOutsideDeploymentPolicy")
			}
		} else if check.Managed {
			if _, err := health.ManagedExecution(policy, check.Definition); err != nil {
				return reportSyncFailure(ctx, c, next, "AgentConfigurationOutsideDeploymentPolicy")
			}
		} else if !slices.Contains(policy.InstalledDefinitions(), check.Definition) {
			return reportSyncFailure(ctx, c, next, "AgentConfigurationOutsideDeploymentPolicy")
		}
	}
	if err := store.Apply(ctx, id, revision, next, time.Now()); err != nil {
		return reportSyncFailure(ctx, c, next, "AgentConfigurationRejected")
	}
	if next.Schema == agentwire.ScheduleSchema {
		_, err = c.send(ctx, "schedule/ack", c.token, agentwire.ScheduleAcknowledgement{Grant: next.Grant, Revision: next.Revision}, nil)
		return err
	}
	return nil
}

func reportSyncFailure(ctx context.Context, c *channel, s agentwire.Schedule, reason string) error {
	if s.Schema == agentwire.ScheduleSchema {
		_, _ = c.send(ctx, "schedule/ack", c.token, agentwire.ScheduleAcknowledgement{Grant: s.Grant, Revision: s.Revision, Error: reason}, nil)
	}
	return errors.New(reason)
}

func deliverScheduledResults(ctx context.Context, c *channel, store *agentstate.Store, id string) error {
	results, err := store.Pending(ctx, id, 8)
	if err != nil {
		return errors.New("AgentStorageUnavailable")
	}
	for _, result := range results {
		var acknowledgement agentwire.ResultAcknowledgement
		if _, err := c.send(ctx, "schedule/result", c.token, result, &acknowledgement); err != nil {
			return err
		}
		if acknowledgement.ID != result.Report.ID {
			return errors.New("AgentResultAcknowledgementMismatch")
		}
		if err := store.Acknowledge(ctx, id, acknowledgement, time.Now()); err != nil {
			return errors.New("AgentStorageUnavailable")
		}
	}
	return nil
}

func validateRequestedCheck(job agentwire.Job, snapshot agentwire.Schedule, suspended bool, agent string, now time.Time) error {
	rejected := errors.New("AgentConfigurationRejected")
	if suspended || snapshot.Schema != agentwire.ScheduleSchema || !snapshot.Valid(agent, now) ||
		job.Agent != agent || job.Request.Policy != snapshot.LocalPolicy || job.Request.Deadline.UnixMilli() > snapshot.Until ||
		!job.Request.Deadline.After(now) || job.Request.Network != nil {
		return rejected
	}
	for _, check := range snapshot.Checks {
		if check.ID == job.Monitor && check.Revision == job.MonitorRevision && check.Policy == job.PolicyRevision &&
			check.Definition.Environment == job.Environment && check.Definition.ID == job.Request.ConfigurationID &&
			check.Definition.Revision() == job.Request.Configuration && check.Managed == (job.Request.Managed != nil) && check.CentralPolicy == job.CentralPolicy &&
			(!check.Managed || *job.Request.Managed == check.Definition) {
			return nil
		}
	}
	return rejected
}

func runSchedule(ctx context.Context, store *agentstate.Store, execution *sync.Mutex, requestWaiting *atomic.Bool,
	loadPolicy func() (health.LocalPolicy, agentwire.Beat)) {
	var reported string
	for sleep(ctx, time.Second) {
		if requestWaiting.Load() || !execution.TryLock() {
			continue
		}
		err := runScheduledCheck(ctx, store, loadPolicy)
		execution.Unlock()
		if err != nil && reported != err.Error() {
			reported = err.Error()
			fmt.Fprintln(os.Stderr, "Agent schedule:", reported)
		} else if err == nil {
			reported = ""
		}
	}
}

func runScheduledCheck(ctx context.Context, store *agentstate.Store, loadPolicy func() (health.LocalPolicy, agentwire.Beat)) error {
	var current localIdentity
	if readFile(identity, false, &current) != nil {
		return nil
	}
	p, b := loadPolicy()
	if b.Readiness != "Ready" {
		return nil
	}
	now := time.Now()
	work, err := store.Claim(ctx, current.ID, b.Policy, now)
	if err != nil || work == nil {
		return err
	}
	deadline := minTime(time.UnixMilli(work.Schedule.Until), now.Add(time.Duration(min(work.Check.Timeout, b.Timeout))*time.Second))
	job := agentwire.Job{Agent: current.ID, Environment: work.Check.Definition.Environment, Issued: now,
		Request: health.LocalRequest{ID: work.ID, ExecutorID: b.Executor, ConfigurationID: work.Check.Definition.ID,
			LocalRevisions: health.LocalRevisions{Policy: work.Schedule.LocalPolicy, Configuration: work.Check.Definition.Revision()},
			Deadline:       deadline}}
	if work.Check.Managed {
		job.Request.Managed = &work.Check.Definition
	}
	if work.Check.CentralPolicy {
		job.CentralPolicy, job.Request.Network = true, work.Schedule.Network
	}
	report := executeLocal(ctx, current.Identity, job, p, b)
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return store.Finish(finish, *work, report, time.Now())
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
