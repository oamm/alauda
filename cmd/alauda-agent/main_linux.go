//go:build linux

// Command alauda-agent polls one enrolled Core and invokes the operator-installed executor.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/company/service-registry/internal/agentstate"
	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/buildinfo"
	"github.com/company/service-registry/internal/health"
	"golang.org/x/sys/unix"
)

var state = "/var/lib/alauda-agent/state"
var identity = "/var/lib/alauda-agent/identity/core.json"
var policy = "/etc/alauda-agent/security-policy.json"
var binary = "/usr/local/lib/alauda-agent/alauda-executor"

var unavailable = errors.New("Core unavailable or request rejected")
var revoked = errors.New("AgentIdentityRevoked")

func strict(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("Invalid document")
	}
	return nil
}
func readFile(path string, local bool, v any) error {
	f, e := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if e != nil {
		return e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() || info.Size() > 16384 {
		return errors.New("Invalid file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("Invalid ownership")
	}
	if local && (stat.Uid != 0 || info.Mode().Perm()&022 != 0) || !local && (stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&077 != 0) {
		return errors.New("Unsafe file permissions")
	}
	data, e := io.ReadAll(io.LimitReader(f, 16385))
	if len(data) > 16384 {
		return errors.New("Oversized local document")
	}
	if e != nil {
		return e
	}
	return strict(data, v)
}
func save(path string, v any, exclusive bool) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".pending-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = json.NewEncoder(f).Encode(v); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if exclusive {
		e = os.Link(f.Name(), path)
	} else {
		e = os.Rename(f.Name(), path)
	}
	if e != nil {
		return e
	}
	dir, e := os.Open(filepath.Dir(path))
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}
func local() (health.LocalPolicy, agentwire.Beat) {
	p, heartbeat := readPolicy(policy)
	heartbeat.HTTP, heartbeat.DNS = true, true
	return p, heartbeat
}
func readPolicy(path string) (p health.LocalPolicy, b agentwire.Beat) {
	if err := readFile(path, true, &p); os.IsNotExist(err) {
		return p, agentwire.Beat{Version: agentwire.Version, Readiness: agentwire.ExecutionPolicyUnavailable}
	} else if err != nil {
		return p, agentwire.Beat{Version: agentwire.Version, Readiness: "Invalid policy"}
	}
	return p, policyReadiness(p)
}

func policyReadiness(p health.LocalPolicy) (b agentwire.Beat) {
	b.Version = agentwire.Version
	b.Readiness = "Invalid policy"
	if p.Identity == "" && len(p.Networks) == 0 && p.TimeoutSeconds == 0 && p.Definition == (health.LocalDefinition{}) {
		b.Readiness = "Restricted"
		return
	}
	for _, def := range p.InstalledDefinitions() {
		if def.Protocol != "dns" && def.HostPin == "" && !health.AgentAddress(def.Host) {
			return
		}
	}
	revisions, e := health.LocalPolicyRevisions(p)
	if e != nil {
		return
	}
	b.Readiness = "Ready"
	b.LocalRevisions = revisions
	b.Executor = p.Identity
	if p.CentralPolicy != nil {
		ceiling := *p.CentralPolicy
		ceiling.Networks = p.Networks
		b.CentralPolicy, b.Timeout = &ceiling, p.TimeoutSeconds
	}
	if len(p.Definitions) > 0 || p.Definition.Protocol == "dns" || len(p.Destinations) > 0 {
		b.Definitions, b.Timeout, b.Destinations = p.InstalledDefinitions(), p.TimeoutSeconds, p.Destinations
	}
	if revisions.Configuration != "" {
		b.Check = p.Definition.ID
		b.HostPin = p.Definition.HostPin
		b.DNSName = p.Definition.DNSName
		b.Environment = p.Definition.Environment
		b.Timeout = p.TimeoutSeconds
	}
	return
}

type channel struct {
	client       *http.Client
	origin       string
	token        string
	expires, seq int64
	retryAfter   time.Time
}

func newChannel(origin string) (*channel, error) {
	origin, e := agentwire.Origin(origin)
	if e != nil {
		return nil, e
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, IdleConnTimeout: 30 * time.Second, MaxResponseHeaderBytes: 8192, MaxConnsPerHost: 2}
	return &channel{origin: origin, client: &http.Client{Transport: tr, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *channel) send(ctx context.Context, path, token string, in, out any) (int, error) {
	data, e := json.Marshal(in)
	if e != nil {
		return 0, unavailable
	}
	r, e := http.NewRequestWithContext(ctx, "POST", c.origin+agentwire.Prefix+path, bytes.NewReader(data))
	if e != nil {
		return 0, unavailable
	}
	c.seq++
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	r.Header.Set("Alauda-Protocol", agentwire.Protocol)
	r.Header.Set("Alauda-Sequence", strconv.FormatInt(c.seq, 10))
	r.Header.Set("Content-Type", "application/json")
	resp, e := c.client.Do(r)
	if e != nil {
		var certificate *tls.CertificateVerificationError
		if errors.As(e, &certificate) {
			return 0, errors.New(agentwire.CoreTLSValidationFailed)
		}
		return 0, errors.New(agentwire.CoreUnreachable)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 410 {
		return 410, revoked
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			retry := resp.Header.Get("Retry-After")
			if seconds, err := strconv.ParseInt(retry, 10, 32); err == nil && seconds > 0 {
				c.retryAfter = time.Now().Add(time.Duration(min(seconds, 60)) * time.Second)
			} else if until, err := http.ParseTime(retry); err == nil {
				c.retryAfter = minTime(until, time.Now().Add(time.Minute))
			}
		}
		if resp.StatusCode == 401 || resp.StatusCode == 403 {
			c.expires = 0
		}
		if (path == "auth/token" || path == "auth/status") && (resp.StatusCode == 401 || resp.StatusCode == 403) {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 128))
			if strings.TrimSpace(string(body)) == agentwire.AgentDisabled {
				return resp.StatusCode, errors.New(agentwire.AgentDisabled)
			}
			return resp.StatusCode, errors.New(agentwire.IdentityRejected)
		}
		if path == "certificates/enroll" || path == "enroll" {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 128))
			switch strings.TrimSpace(string(body)) {
			case "EnrollmentTokenInvalid", "EnrollmentTokenExpired", "EnrollmentTokenRevoked", "EnrollmentTokenConsumed", "EnrollmentTokenUnavailable", "AgentDisabled":
				return resp.StatusCode, errors.New(strings.TrimSpace(string(body)))
			}
			if resp.StatusCode == 503 {
				return 503, errors.New("Managed certificate authority unavailable")
			}
			if resp.StatusCode == 400 {
				return 400, errors.New("Certificate signing request or enrollment metadata rejected")
			}
		}
		return resp.StatusCode, unavailable
	}
	if out != nil && resp.StatusCode != 204 {
		limit := int64(16384)
		if path == "schedule/sync" {
			limit = 65536
		}
		raw, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if e != nil || int64(len(raw)) > limit || strict(raw, out) != nil {
			return 0, unavailable
		}
	}
	return resp.StatusCode, nil
}
func (c *channel) auth(ctx context.Context, id agentwire.Identity) error {
	if c.expires > time.Now().Unix()+15 {
		return nil
	}
	var s agentwire.Session
	_, e := c.send(ctx, "auth/token", id.Credential, nil, &s)
	if e != nil {
		return e
	}
	if len(s.Token) != 46 || s.Expires <= time.Now().Unix() {
		return unavailable
	}
	c.token = s.Token
	c.expires = s.Expires
	c.seq = 0
	return nil
}

type limitedBuffer struct{ data bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > 32768 {
		return 0, errors.New("Oversized evidence")
	}
	return b.data.Write(p)
}
func execute(ctx context.Context, id agentwire.Identity, j agentwire.Job) agentwire.Report {
	p, b := local()
	return executeLocal(ctx, id, j, p, b)
}

func executeLocal(ctx context.Context, id agentwire.Identity, j agentwire.Job, p health.LocalPolicy, b agentwire.Beat) agentwire.Report {
	r := agentwire.Report{ID: j.Request.ID, Operational: "Unknown", Protocol: "Unknown", TLS: "NotExecuted", Outcome: "Blocked", Level: "None", Reachability: "Blocked", Code: "AgentLocalPolicyDenied"}
	if j.CentralPolicy != (j.Request.Network != nil) || j.Request.Network != nil && j.Request.Network.Agent != id.ID {
		return r
	}
	now := time.Now()
	definitions := p.InstalledDefinitions()
	index := slices.IndexFunc(definitions, func(def health.LocalDefinition) bool {
		return def.ID == j.Request.ConfigurationID && def.Environment == j.Environment && def.Revision() == j.Request.Configuration
	})
	var def health.LocalDefinition
	if j.Request.Managed != nil {
		def = *j.Request.Managed
		if def.ID != j.Request.ConfigurationID || def.Environment != j.Environment || def.Revision() != j.Request.Configuration {
			return r
		}
	} else if index >= 0 {
		def = definitions[index]
	} else {
		return r
	}
	if id.ID != j.Agent || b.Readiness != "Ready" || b.Executor != j.Request.ExecutorID ||
		b.Policy != j.Request.Policy || j.Issued.After(now.Add(time.Second)) || j.Issued.Before(now.Add(-31*time.Second)) ||
		!j.Request.Deadline.After(now) || j.Request.Deadline.Sub(j.Issued) > time.Duration(b.Timeout)*time.Second {
		return r
	}
	// Refuse duplicate execution across daemon restarts while a lease is live.
	ledger := map[string]int64{}
	ledgerPath := state + "/executions.json"
	if err := readFile(ledgerPath, false, &ledger); err != nil && !os.IsNotExist(err) {
		return r
	}
	if ledger == nil {
		return r
	}
	for key, until := range ledger {
		if until <= now.UnixMilli() {
			delete(ledger, key)
		}
	}
	if _, exists := ledger[j.Request.ID]; exists || len(ledger) >= 64 || !agentwire.ID(j.Request.ID) {
		return r
	}
	ledger[j.Request.ID] = j.Request.Deadline.UnixMilli()
	if save(ledgerPath, ledger, false) != nil {
		return r
	}
	unmeasured := agentwire.Report{ID: r.ID, Operational: "Unknown", Protocol: "Unknown", TLS: "NotExecuted", Level: "None", Reachability: "Unknown", Outcome: "Unknown", Code: "ExecutionFailed"}
	ctx, cancel := context.WithDeadline(ctx, j.Request.Deadline)
	defer cancel()
	f, e := os.CreateTemp(state, "job-")
	if e != nil {
		return r
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(j.Request)
	ce := f.Close()
	if e != nil || ce != nil {
		return r
	}
	cmd := exec.CommandContext(ctx, binary, "-policy", policy, "-request", f.Name())
	cmd.Env = []string{"LANG=C"}
	var buf limitedBuffer
	cmd.Stdout = &buf
	_ = cmd.Run() // The offline executor also returns evidence on a failed objective.
	var out struct {
		health.LocalRevisions
		ConfigurationID string             `json:"configurationId"`
		Diagnostic      *health.Diagnostic `json:"diagnostic"`
	}
	if strict(buf.data.Bytes(), &out) != nil || out.ConfigurationID != j.Request.ConfigurationID || out.LocalRevisions != j.Request.LocalRevisions || out.Diagnostic == nil || out.Diagnostic.ExecutionID != j.Request.ID || out.Diagnostic.Evidence == nil {
		return unmeasured
	}
	return agentwire.ObservationReport(def, out.Diagnostic)
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type live struct {
	ID        string
	Heartbeat int64
	Readiness string
	Reason    string                    `json:",omitempty"`
	Storage   agentwire.ScheduleRequest `json:",omitempty"`
}

func controlReason(err error) string {
	if errors.Is(err, revoked) {
		return agentwire.AgentRevoked
	}
	switch err.Error() {
	case agentwire.IdentityRejected, agentwire.IdentityUnreadable, agentwire.AgentDisabled, agentwire.CredentialExpired, agentwire.CoreTLSValidationFailed, agentwire.CoreUnreachable,
		"AgentConfigurationRejected", "AgentConfigurationOutsideDeploymentPolicy", "AgentStorageUnavailable", "AgentResultAcknowledgementMismatch":
		return err.Error()
	default:
		return agentwire.CoreRequestRejected
	}
}

func run(ctx context.Context) error {
	return runAgent(ctx, local)
}

func runAgent(ctx context.Context, loadPolicy func() (health.LocalPolicy, agentwire.Beat)) error {
	syncInterval := 15 * time.Second
	if value := os.Getenv("ALAUDA_AGENT_SYNC_INTERVAL"); value != "" {
		var err error
		syncInterval, err = time.ParseDuration(value)
		if err != nil || syncInterval < 5*time.Second || syncInterval > 30*time.Second {
			return errors.New("ALAUDA_AGENT_SYNC_INTERVAL must be between 5s and 30s")
		}
	}
	lock, e := lockFile(state + "/run.lock")
	if e != nil {
		return e
	}
	defer lock.Close()
	store, e := agentstate.Open(filepath.Join(state, "monitoring.db"))
	if e != nil {
		return errors.New("AgentStorageUnavailable")
	}
	defer store.Close()
	var requests sync.WaitGroup
	defer requests.Wait()
	var execution sync.Mutex
	var requestWaiting atomic.Bool
	var scheduledTurnUntil atomic.Int64
	scheduler, stopScheduler := context.WithCancel(ctx)
	schedulerDone := make(chan struct{})
	go func() {
		defer close(schedulerDone)
		runSchedule(scheduler, store, &execution, &requestWaiting, loadPolicy)
	}()
	defer func() {
		stopScheduler()
		<-schedulerDone
	}()
	var syncAttempt time.Time
	var nextRequestPoll time.Time
	var lastRequestPoll time.Time
	var requestPollSeconds int
	var stopRequest context.CancelFunc

	var c *channel
	var current localIdentity
	var rejected localIdentity
	var retryRenewal time.Time
	renewalDelay := time.Second
	var beat time.Time
	var status live
	statusPath := state + "/status.json"
	_ = readFile(statusPath, false, &status)
	var oldHeartbeatContract bool
	recordFailure := func(id, reason string) {
		if status.ID != id || status.Reason != reason {
			if status.ID != id {
				status = live{ID: id}
			}
			status.Reason = reason
			_ = save(statusPath, status, false)
			fmt.Fprintln(os.Stderr, "Agent:", reason)
		}
	}
	delay := time.Second
	if !sleep(ctx, time.Duration(rand.IntN(3000))*time.Millisecond) {
		return nil
	}
	for ctx.Err() == nil {
		var id localIdentity
		if err := readFile(identity, false, &id); err != nil {
			requestWaiting.Store(false)
			if stopRequest != nil {
				stopRequest()
			}
			if c != nil {
				c.client.CloseIdleConnections()
			}
			if !os.IsNotExist(err) {
				recordFailure("", agentwire.IdentityUnreadable)
			}
			c = nil
			current = localIdentity{}
			sleep(ctx, 3*time.Second)
			continue
		}
		if rejected.ID != "" && rejected == id {
			requestWaiting.Store(false)
			if c != nil {
				c.client.CloseIdleConnections()
				c = nil
			}
			sleep(ctx, 15*time.Second)
			continue
		}
		if current != id || c == nil {
			requestWaiting.Store(false)
			if stopRequest != nil {
				stopRequest()
			}
			if c != nil {
				c.client.CloseIdleConnections()
			}
			c, e = id.channel()
			if e != nil {
				if e.Error() == agentwire.CredentialExpired {
					_ = store.Suspend(ctx, id.ID)
				}
				recordFailure(id.ID, controlReason(e))
				delay = min(time.Minute, max(2*time.Second, delay*2))
				sleep(ctx, delay)
				continue
			}
			current = id
			e = nil
			beat, syncAttempt = time.Time{}, time.Time{}
			nextRequestPoll = time.Time{}
			lastRequestPoll, requestPollSeconds = time.Time{}, 0
			retryRenewal = time.Time{}
			renewalDelay = time.Second
			oldHeartbeatContract = false
		}
		if id.Mode == agentwire.Managed && id.RenewalAt > 0 && time.Now().Unix() >= id.RenewalAt && time.Now().After(retryRenewal) {
			_, err := renewIdentity(ctx, c, id)
			switch {
			case err == nil:
				fmt.Println("Agent certificate renewed")
				continue
			case errors.Is(err, revoked):
				e = revoked
			default:
				fmt.Fprintln(os.Stderr, "Agent certificate renewal unavailable; keeping the installed identity")
				renewalDelay = min(5*time.Minute, max(5*time.Second, renewalDelay*2))
				retryRenewal = time.Now().Add(renewalDelay + time.Duration(rand.Int64N(int64(renewalDelay/4))))
			}
		}
		if !errors.Is(e, revoked) {
			e = c.auth(ctx, id.Identity)
		}
		if errors.Is(e, revoked) {
			rejected = id
			requestWaiting.Store(false)
			if stopRequest != nil {
				stopRequest()
			}
			_ = store.Suspend(ctx, id.ID)
			recordFailure(id.ID, agentwire.AgentRevoked)
			continue
		}
		if e == nil && time.Since(beat) >= 15*time.Second {
			p, b := loadPolicy()
			if host, err := os.Hostname(); err == nil && agentwire.Label.MatchString(host) {
				b.Hostname = host
			}
			compat := b
			compat.Hostname = ""
			compat.Environment = ""
			compat.HTTP, compat.DNS = false, false
			if b.Readiness == "Ready" && b.Check == "" {
				compat = agentwire.Beat{Version: b.Version, Readiness: "Restricted"}
			} else if b.Readiness == agentwire.ExecutionPolicyUnavailable {
				compat = agentwire.Beat{Version: b.Version, Readiness: "Invalid policy"}
			}
			canRetry := b.CentralPolicy == nil && len(b.Definitions)+len(b.Destinations) == 0 && b.DNSName == "" && p.Definition.Objective != health.LocalHTTPVerification && (b.DNS || b.HTTP || b.Environment != "" || b.Hostname != "" || compat.Readiness != b.Readiness)
			if canRetry && oldHeartbeatContract {
				b = compat
			}
			code, err := c.send(ctx, "heartbeat", c.token, b, nil)
			e = err
			if canRetry && code == http.StatusBadRequest && !oldHeartbeatContract {
				oldHeartbeatContract = true
				b = compat
				_, e = c.send(ctx, "heartbeat", c.token, b, nil)
			}
			if e == nil {
				beat = time.Now()
				storageStatus, err := store.Status(ctx, id.ID)
				storageStatus.StorageError = storageStatus.StorageError || err != nil
				status = live{ID: id.ID, Heartbeat: beat.Unix(), Readiness: b.Readiness, Storage: storageStatus}
				_ = save(statusPath, status, false)
			}
		}
		if errors.Is(e, revoked) || e != nil && (e.Error() == agentwire.IdentityRejected || e.Error() == agentwire.AgentDisabled) {
			_ = store.Suspend(ctx, id.ID)
			if stopRequest != nil {
				stopRequest()
			}
		}
		var syncErr error
		if e == nil && time.Since(syncAttempt) >= syncInterval && !oldHeartbeatContract {
			p, b := loadPolicy()
			if b.Readiness == "Ready" {
				syncAttempt = time.Now()
				syncErr = renewSchedule(ctx, c, store, id.ID, b.Policy, p)
				if c.expires == 0 || errors.Is(syncErr, revoked) {
					e = syncErr
				} else if syncErr == nil {
					currentSnapshot, _, err := store.AppliedSchedule(ctx, id.ID)
					if err == nil && currentSnapshot.Runtime != nil && requestPollSeconds != currentSnapshot.Runtime.RequestPollSeconds {
						requestPollSeconds = currentSnapshot.Runtime.RequestPollSeconds
						nextRequestPoll = lastRequestPoll.Add(time.Duration(requestPollSeconds) * time.Second)
					}
				}
			}
		}
		if e == nil && !time.Now().Before(c.retryAfter) {
			e = deliverScheduledResults(ctx, c, store, id.ID)
		}
		now := time.Now()
		pollDue := e == nil && !now.Before(c.retryAfter) && !now.Before(nextRequestPoll) && now.UnixMilli() >= scheduledTurnUntil.Load()
		requestWaiting.Store(pollDue)
		if pollDue && execution.TryLock() {
			requestWaiting.Store(false)
			snapshot, suspended, err := store.AppliedSchedule(ctx, id.ID)
			if err != nil {
				execution.Unlock()
				recordFailure(id.ID, "AgentStorageUnavailable")
				sleep(ctx, 5*time.Second)
				continue
			}
			if snapshot.Runtime != nil {
				lastRequestPoll = time.Now()
				nextRequestPoll = lastRequestPoll.Add(time.Duration(snapshot.Runtime.RequestPollSeconds)*time.Second + time.Duration(rand.IntN(1000))*time.Millisecond)
			}
			var job agentwire.Job
			var code int
			code, e = c.send(ctx, "jobs/poll", c.token, nil, &job)
			if e != nil || code != 200 {
				execution.Unlock()
			} else if job.Monitor != "" {
				started := time.Now()
				err := validateRequestedCheck(job, snapshot, suspended, id.ID, started)
				reason := "AgentConfigurationChanged"
				if err == nil {
					if job.CentralPolicy {
						job.Request.Network = snapshot.Network
					}
					err = store.ReserveLease(ctx, job, started)
					reason = "AgentResultStorageUnavailable"
				}
				if err != nil {
					execution.Unlock()
					_, _ = c.send(ctx, "jobs/start", c.token, map[string]string{"id": job.Request.ID, "error": reason}, nil)
					recordFailure(id.ID, reason)
					continue
				}
				_, e = c.send(ctx, "jobs/start", c.token, map[string]string{"id": job.Request.ID}, nil)
				if e != nil {
					// A lost response may have started the Core lease. The operation
					// has not run and this reservation must never trigger a retry.
					_ = store.ReleaseLease(ctx, job)
					execution.Unlock()
				} else {
					work, cancel := context.WithDeadline(ctx, job.Request.Deadline)
					stopRequest = cancel
					requests.Add(1)
					go func(identity localIdentity, job agentwire.Job) {
						defer requests.Done()
						defer execution.Unlock()
						defer func() {
							// Give scheduled work a turn after a manual execution
							// even when another request poll is already due.
							scheduledTurnUntil.Store(time.Now().Add(2 * time.Second).UnixMilli())
							requestWaiting.Store(false)
						}()
						defer cancel()
						p, beat := loadPolicy()
						report := executeLocal(work, identity.Identity, job, p, beat)
						persist, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
						defer stop()
						if err := store.FinishLease(persist, job, started, time.Now(), report); err != nil {
							fmt.Fprintln(os.Stderr, "Agent: AgentResultStorageUnavailable")
						}
					}(id, job)
				}
			} else {
				started := time.Now()
				stored, err := store.Status(ctx, id.ID)
				durable := stored.Applied != ""
				if err == nil && durable {
					err = store.ReserveLease(ctx, job, started)
				}
				if err != nil {
					execution.Unlock()
					recordFailure(id.ID, "AgentResultStorageUnavailable")
					sleep(ctx, 5*time.Second)
					continue
				}
				jobctx, stop := context.WithCancel(ctx)
				done := make(chan struct{})
				go func() {
					defer close(done)
					last := time.Now()
					for sleep(jobctx, 250*time.Millisecond) {
						if _, err := os.Stat(identity); err != nil {
							stop()
							return
						}
						if time.Since(last) >= 3*time.Second {
							_, b := loadPolicy()
							if b.Policy != job.Request.Policy || b.Readiness != "Ready" {
								stop()
								return
							}
							if oldHeartbeatContract {
								b.Environment, b.HTTP, b.DNS = "", false, false
							}
							if _, err := c.send(jobctx, "heartbeat", c.token, b, nil); err != nil {
								stop()
								return
							}
							last = time.Now()
						}
					}
				}()
				report := execute(jobctx, id.Identity, job)
				finished := time.Now()
				stop()
				<-done
				execution.Unlock()
				if durable {
					persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
					e = store.FinishLease(persist, job, started, finished, report)
					cancel()
					if e == nil && ctx.Err() == nil {
						e = deliverScheduledResults(ctx, c, store, id.ID)
					}
				} else if _, err := os.Stat(identity); err == nil {
					_, e = c.send(ctx, "jobs/complete", c.token, report, nil)
					if e != nil && ctx.Err() == nil {
						if c.auth(ctx, id.Identity) == nil {
							_, e = c.send(ctx, "jobs/complete", c.token, report, nil)
						}
					}
				}
			}
		}
		if e != nil {
			recordFailure(id.ID, controlReason(e))
			delay = min(time.Minute, max(2*time.Second, 2*delay))
		} else {
			if syncErr != nil {
				recordFailure(id.ID, controlReason(syncErr))
			}
			delay = 5 * time.Second
		}
		sleep(ctx, max(delay, time.Until(c.retryAfter))+time.Duration(rand.IntN(1000))*time.Millisecond)
	}
	return nil
}
func lockFile(path string) (*os.File, error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e == nil {
		e = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if e != nil {
			f.Close()
		}
	}
	if e != nil {
		return nil, errors.New("Another agent operation is active")
	}
	return f, nil
}
func tokenInput(stdin bool) (string, error) {
	var rd io.Reader = os.Stdin
	var f *os.File
	if !stdin {
		var e error
		f, e = os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if e != nil {
			return "", errors.New("Use --token-stdin for noninteractive enrollment")
		}
		defer f.Close()
		fd := int(f.Fd())
		old, e := unix.IoctlGetTermios(fd, unix.TCGETS)
		if e != nil {
			return "", e
		}
		next := *old
		next.Lflag &^= unix.ECHO
		if unix.IoctlSetTermios(fd, unix.TCSETS, &next) != nil {
			return "", unavailable
		}
		defer unix.IoctlSetTermios(fd, unix.TCSETS, old)
		fmt.Fprint(f, "Enrollment token: ")
		defer fmt.Fprintln(f)
		rd = f
	}
	line, e := bufio.NewReader(io.LimitReader(rd, 128)).ReadString('\n')
	if e != nil && e != io.EOF {
		return "", unavailable
	}
	token := strings.TrimSpace(line)
	if len(token) != 46 {
		return "", errors.New("Invalid enrollment token")
	}
	return token, nil
}

func optionProvided(flags *flag.FlagSet, name string) bool {
	found := false
	flags.Visit(func(opt *flag.Flag) { found = found || opt.Name == name })
	return found
}

func enrollmentToken(value string, inline, stdin bool) (string, error) {
	if !inline {
		return tokenInput(stdin)
	}
	if len(value) != 46 || !strings.HasPrefix(value, "sr_") || strings.ContainsAny(value, " \t\r\n\x00") {
		return "", errors.New("Invalid enrollment token")
	}
	return value, nil
}
func verifyInstallation() error {
	for _, path := range []string{binary, filepath.Join(filepath.Dir(binary), "alauda-agent")} {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Uid != 0 || info.Mode().Perm()&022 != 0 {
			return errors.New("Invalid ownership or permissions on installed executables")
		}
		if unix.Access(path, unix.X_OK) != nil {
			return errors.New("Installed executable unavailable")
		}
	}
	for _, dir := range []string{state, filepath.Dir(identity)} {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || info.Mode().Perm() != 0700 {
			return errors.New("Invalid private runtime directory")
		}
	}
	return nil
}

func statusJSON(w io.Writer) error {
	_, beat := local()
	out := map[string]any{
		"version": agentwire.Version, "protocol": agentwire.Protocol, "localReadiness": beat.Readiness,
		"readiness": "Restricted", "enrollment": "Pending", "connectivity": "Never connected",
		"authentication": "Unverified", "reasonCode": agentwire.EnrollmentRequired,
	}
	var id localIdentity
	if err := readFile(identity, false, &id); err != nil {
		if !os.IsNotExist(err) {
			out["reasonCode"] = agentwire.IdentityUnreadable
		} else {
			var prior string
			if readFile(state+"/revoked.json", false, &prior) == nil && agentwire.ID(prior) {
				out["agentId"], out["enrollment"], out["reasonCode"], out["authentication"] = prior, "Revoked", agentwire.AgentRevoked, "Rejected"
			}
		}
	} else {
		mode := id.Mode
		if mode == "" {
			mode = agentwire.Legacy
		}
		out["agentId"], out["name"], out["identityMode"] = id.ID, id.Name, mode
		out["enrollment"], out["reasonCode"] = "Consumed", agentwire.HeartbeatStale
		var s live
		if readFile(state+"/status.json", false, &s) == nil && s.ID == id.ID {
			out["resultStorage"] = s.Storage
			if s.Readiness != "" {
				out["reportedReadiness"] = s.Readiness
			}
			if s.Heartbeat > 0 {
				out["lastHeartbeat"], out["connectivity"] = s.Heartbeat, "Offline"
			}
			switch s.Reason {
			case agentwire.IdentityRejected, agentwire.AgentRevoked, agentwire.AgentDisabled, agentwire.CredentialExpired:
				out["authentication"] = "Rejected"
			}
			if s.Reason != "" {
				out["reasonCode"] = s.Reason
			} else if s.Heartbeat > time.Now().Unix()-60 {
				out["authentication"], out["connectivity"] = "Authenticated", "Online"
				out["reasonCode"] = agentwire.LocalReadinessReason(beat.Readiness)
				if beat.Readiness == "Ready" && s.Readiness == "Ready" {
					out["readiness"] = "Ready"
				} else if beat.Readiness == "Ready" {
					out["reasonCode"] = "ReadinessNotReported"
				}
			}
		}
		out["policyRevision"], out["configurationRevision"] = beat.Policy, beat.Configuration
	}
	return json.NewEncoder(w).Encode(out)
}

func cli(ctx context.Context, args []string) error {
	if len(args) == 1 && args[0] == "version" {
		info := buildinfo.Current()
		fmt.Println("alauda-agent", agentwire.Version, "protocol", agentwire.Protocol)
		// Keep the installer compatibility check in step with localIdentity.
		fmt.Printf("Platform: %s/%s\nIdentity format: 1\nChannel: %s\n", runtime.GOOS, runtime.GOARCH, info.Channel)
		if info.Commit != "" {
			fmt.Println("Commit:", info.Commit)
		}
		if info.BuildDate != "" {
			fmt.Println("Build date:", info.BuildDate)
		}
		if info.Modified != nil {
			fmt.Println("Source modified:", *info.Modified)
		}
		return nil
	}
	if os.Geteuid() == 0 {
		return errors.New("Run as the dedicated alauda-agent user")
	}
	if len(args) == 3 && args[0] == "status" && args[1] == "--output" && args[2] == "json" {
		return statusJSON(os.Stdout)
	}
	if len(args) == 1 && args[0] == "run" {
		return run(ctx)
	}
	if len(args) == 2 && args[0] == "policy" && (args[1] == "show" || args[1] == "validate") {
		p, b := local()
		if args[1] == "show" && b.Readiness == "Ready" {
			_ = json.NewEncoder(os.Stdout).Encode(p)
		}
		fmt.Println(b.Readiness)
		if b.Readiness == "Invalid policy" {
			return errors.New("Invalid local policy")
		}
		if b.Readiness == agentwire.ExecutionPolicyUnavailable {
			return errors.New("Local execution policy is missing")
		}
		return nil
	}
	var id localIdentity
	if len(args) == 1 && (args[0] == "status" || args[0] == "doctor") {
		if args[0] == "doctor" {
			if err := verifyInstallation(); err != nil {
				return err
			}
			fmt.Println("Installed executables and private state permissions verified")
		}
		_, b := local()
		fmt.Printf("Version %s / protocol %s\nLocal policy: %s\n", agentwire.Version, agentwire.Protocol, b.Readiness)
		if reason := agentwire.LocalReadinessReason(b.Readiness); reason != "" {
			fmt.Println("Local execution:", reason)
		}
		if e := readFile(identity, false, &id); e != nil {
			if os.IsNotExist(e) {
				var previous string
				if readFile(state+"/revoked.json", false, &previous) == nil {
					fmt.Println("AgentIdentityRevoked", previous)
				} else {
					fmt.Println("Not enrolled")
				}
				return nil
			}
			return errors.New("Unreadable identity")
		}
		var s live
		_ = readFile(state+"/status.json", false, &s)
		online := s.ID == id.ID && s.Reason == "" && s.Heartbeat > time.Now().Unix()-60
		fmt.Printf("Enrolled: %s (%s)\nCore: %s\nEnvironment: %s\nRecent heartbeat: %t\n", id.Name, id.ID, id.Core, id.Environment, online)
		if s.ID == id.ID {
			if s.Heartbeat > 0 {
				fmt.Println("Last heartbeat:", time.Unix(s.Heartbeat, 0).UTC())
			}
			if s.Reason != "" {
				fmt.Println("Control channel:", s.Reason)
			}
		}
		if id.Mode == agentwire.Managed || id.Mode == agentwire.External {
			fmt.Println("Client certificate mode:", id.Mode)
			if certs, err := agentwire.Certificates(id.Certificate, 8); err == nil {
				fmt.Println("Client certificate expires:", certs[0].NotAfter.UTC())
			}
		}
		if args[0] == "doctor" {
			c, e := id.channel()
			if e != nil {
				return e
			}
			if _, e = c.send(ctx, "auth/status", id.Credential, nil, nil); e != nil {
				return e
			}
			fmt.Println("Core address resolution, TLS and individual authentication succeeded")
			if b.Readiness != "Ready" {
				return errors.New("Execution restricted by local policy")
			}
		}
		return nil
	}
	lock, e := lockFile(state + "/identity.lock")
	if e != nil {
		return e
	}
	defer lock.Close()
	if len(args) > 0 && (args[0] == "enroll" || args[0] == "enroll-external") {
		return enrollCertificate(ctx, args[1:], args[0] == "enroll-external")
	}
	if len(args) > 0 && args[0] == "join" {
		if _, e = os.Lstat(identity); !os.IsNotExist(e) {
			return errors.New("Leave the existing identity before joining")
		}
		return joinAgent(ctx, args[1:])
	}
	if len(args) == 1 && args[0] == "leave" {
		if readFile(identity, false, &id) != nil {
			return errors.New("Cannot read enrolled identity")
		}
		c, channelErr := id.channel()
		if channelErr != nil {
			return channelErr
		}
		defer c.client.CloseIdleConnections()
		if e = c.auth(ctx, id.Identity); e == nil {
			_, e = c.send(ctx, "leave", c.token, nil, nil)
		}
		if e != nil && !errors.Is(e, revoked) {
			return errors.New("Core did not confirm revocation. The local identity was retained.")
		}
		if e = os.Remove(identity); e != nil {
			return e
		}
		_ = os.Remove(identity + ".pending")
		fmt.Println("Identity revoked")
		return nil
	}
	return errors.New("Use run, join --core HTTPS_ORIGIN [--managed] [--server-ca PATH] [--token TOKEN | --token-stdin], enroll, enroll-external, status, doctor, version, policy validate|show, or leave")
}

func joinAgent(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("join", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // flag parser errors may include supplied credentials
	origin := flags.String("core", "", "trusted Core HTTPS origin")
	anchor := flags.String("server-ca", "", "provisioned Core CA PEM")
	managed := flags.Bool("managed", false, "use managed certificate enrollment")
	inline := flags.String("token", "", "one-time enrollment token")
	stdin := flags.Bool("token-stdin", false, "read token from standard input")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *origin == "" || *stdin && optionProvided(flags, "token") {
		return errors.New("Use join --core HTTPS_ORIGIN [--managed] [--server-ca PATH] [--token TOKEN | --token-stdin]")
	}
	if *managed {
		enroll := []string{"--core", *origin}
		if *anchor != "" {
			enroll = append(enroll, "--server-ca", *anchor)
		}
		if optionProvided(flags, "token") {
			enroll = append(enroll, "--token", *inline)
		}
		if *stdin {
			enroll = append(enroll, "--token-stdin")
		}
		return enrollCertificate(ctx, enroll, false)
	}
	if _, err := os.Lstat(identity + ".pending"); !os.IsNotExist(err) {
		return errors.New("Resolve the pending identity before joining")
	}
	id := localIdentity{Identity: agentwire.Identity{Core: *origin}, ServerCA: *anchor}
	c, e := id.channel()
	if e != nil {
		return e
	}
	_, b := local()
	fmt.Println("Local policy:", b.Readiness)
	defer c.client.CloseIdleConnections()
	token, e := enrollmentToken(*inline, optionProvided(flags, "token"), *stdin)
	if e != nil {
		return e
	}
	host, _ := os.Hostname()
	if !agentwire.Label.MatchString(host) {
		host = "linux-agent"
	}
	code, e := c.send(ctx, "enroll", token, agentwire.Enrollment{Host: host, Architecture: runtime.GOARCH, Version: agentwire.Version}, &id.Identity)
	if e != nil {
		if code == 0 {
			return errors.New("Enrollment unavailable. Verify the Core origin, server certificate trust, and connectivity")
		}
		return e
	}
	if !agentwire.ID(id.ID) || !agentwire.ID(id.Environment) || !agentwire.Label.MatchString(id.Name) || len(id.Credential) != 46 {
		return errors.New("Invalid enrollment response. Revoke the invitation in Core")
	}
	id.Core = c.origin
	if e = save(identity, id, true); e != nil {
		return errors.New("Enrollment consumed. Revoke this agent in Core and issue a new invitation")
	}
	_ = os.Remove(state + "/revoked.json")
	fmt.Println("Enrolled", id.ID)
	return nil
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := cli(ctx, os.Args[1:]); err != nil {
		// HTTP errors and executor output are normalized before reaching the CLI.
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
