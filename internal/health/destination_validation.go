package health

import (
	"context"
	"errors"
	"net/netip"
	"time"
)

var ErrDestinationValidationUnsupported = errors.New("Destination validation is available for Core service connections. Use Policy only for this execution context.")
var errDestinationAnswerLimit = errors.New("DNS returned too many destination addresses.")

const maxDestinationAnswers = 256

// lookupDestination is the forward lookup used by monitored connections and
// destination validation. An absolute name avoids resolver search suffixes.
func (e *Executor) lookupDestination(ctx context.Context, host string) ([]netip.Addr, error) {
	answers, err := e.resolver.LookupNetIP(ctx, "ip", host+".")
	if err == nil && len(answers) > maxDestinationAnswers {
		return nil, errDestinationAnswerLimit
	}
	return answers, err
}

// ValidateDestination uses the Core admission, resolver, and address checks
// without reaching the dial, credential or protocol execution paths.
func (e *Executor) ValidateDestination(ctx context.Context, scope ConnectionScope) (NetworkDecision, error) {
	if e.source != "Core" || !SupportsDestinationValidation(scope) {
		return NetworkDecision{}, ErrDestinationValidationUnsupported
	}
	scope, ip, err := normalizeEvaluationScope(scope)
	if err != nil {
		return NetworkDecision{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	explain := func(s PolicySnapshot, now time.Time) NetworkDecision {
		trace := newPolicyTrace()
		decision, _ := e.evaluatePolicyAt(scope, ip, s, now, trace, nil)
		decision = explainPolicyDecision(decision, trace)
		decision.Mode, decision.Phase = DestinationValidationMode, "DestinationValidation"
		if decision.Decision == "Denied" {
			decision.AddressStatus = "Denied"
		}
		return decision
	}
	snapshot, err := e.snapshot(ctx)
	if err != nil {
		return NetworkDecision{}, ErrNetworkPolicyUnavailable
	}
	now := time.Now().UTC()
	result := explain(snapshot, now)
	addresses := []netip.Addr{ip}
	if !ip.IsValid() {
		if result.Decision == "Denied" {
			return result, nil
		}
		release, acquired := e.acquire(ctx, "lookup:"+scope.Host)
		if !acquired {
			result.Decision, result.ReasonCode = "Indeterminate", "EvaluationCapacity"
			result.Message = "Destination validation could not start within the execution limit."
			result.Authorization, result.Resolution = "Not evaluated", "Try again when capacity is available."
			return result, nil
		}
		defer release()
		// Capacity waits must not admit a query on the authority of a revoked rule.
		snapshot, err = e.snapshot(ctx)
		if err != nil {
			return NetworkDecision{}, ErrNetworkPolicyUnavailable
		}
		now = time.Now().UTC()
		if current := e.evaluate(scope, ip, snapshot, now); current.Decision == "Denied" {
			return explain(snapshot, now), nil
		}
		addresses, err = e.lookupDestination(ctx, scope.Host)
		if err == nil {
			err = ctx.Err()
		}
		if err != nil || len(addresses) == 0 {
			result = explain(snapshot, time.Now().UTC())
			_, result.ReasonCode, result.Message, _ = networkError(err, true)
			if errors.Is(err, errDestinationAnswerLimit) {
				result.ReasonCode, result.Message = "DnsAnswerLimit", errDestinationAnswerLimit.Error()
			}
			result.Decision, result.DNSStatus, result.AddressStatus = "Indeterminate", "Failed", "Not evaluated"
			result.Authorization, result.Resolution = "Not evaluated", "Review DNS resolution for this name from Core."
			result.Trace = append(result.Trace, PolicyStage{Layer: "Destination DNS lookup", Status: "Failed", Message: result.Message, Origin: "Core"})
			return result, nil
		}
		// Do not report an address authorization or disclose the answers using
		// the pre-lookup snapshot after a revocation or expiry.
		snapshot, err = e.snapshot(ctx)
		if err != nil {
			return NetworkDecision{}, ErrNetworkPolicyUnavailable
		}
		now = time.Now().UTC()
		result = explain(snapshot, now)
		result.DNSStatus = "Passed"
		result.Trace = append(result.Trace, PolicyStage{Layer: "Destination DNS lookup", Status: "Passed", Message: "The trusted resolver returned destination addresses.", Origin: "Core"})
		if result.Decision == "Denied" {
			return result, nil
		}
	}
	current := e.evaluateAddressSet(scope, addresses, snapshot, now, func(address NetworkDecision) {
		address.Phase = "DestinationValidation"
		result.Addresses = append(result.Addresses, AddressEvidence{Address: address.ResolvedAddress, DiagnosticPolicy: address.DiagnosticPolicy, Message: address.Message})
	})
	result.DiagnosticPolicy, result.ResolvedAddress, result.Message = current.DiagnosticPolicy, current.ResolvedAddress, current.Message
	result.Phase = "DestinationValidation"
	result.Pending = nil
	result.Resolution = networkResolution(result)
	if current.Decision == "Allowed" {
		result.Authorization, result.AddressStatus = "Destination addresses authorized", "Passed"
		result.Message = "All evaluated destination addresses satisfy the applicable network policies and mandatory security protections. Connectivity has not been tested."
	} else {
		result.Authorization, result.AddressStatus = "Denied", "Denied"
	}
	return result, nil
}

func SupportsDestinationValidation(scope ConnectionScope) bool {
	return scope.Source == "Core" && scope.Protocol != "dns" && scope.Protocol != "secret-provider-https"
}
