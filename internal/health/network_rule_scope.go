package health

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type NetworkDestination struct {
	Type       string `json:"type"`
	Value      string `json:"value"`
	PathPrefix string `json:"pathPrefix,omitempty"`
}

type destinationMatch uint8

const (
	noDestination destinationMatch = iota
	hostnameDestination
	addressDestination
)

func (r NetworkRule) DestinationEntries() []NetworkDestination {
	if len(r.Destinations) > 0 {
		return r.Destinations
	}
	return []NetworkDestination{{Type: r.DestinationType, Value: r.Destination}}
}

func (r NetworkRule) DestinationLabel() string {
	values := make([]string, 0, len(r.DestinationEntries()))
	for _, d := range r.DestinationEntries() {
		values = append(values, d.Value)
	}
	return strings.Join(values, ", ")
}

func (r NetworkRule) Environments() []string {
	if len(r.EnvironmentIDs) > 0 {
		return r.EnvironmentIDs
	}
	return []string{r.EnvironmentID}
}

func (r NetworkRule) HasEnvironment(environment string) bool {
	return slices.Contains(r.Environments(), All) || slices.Contains(r.Environments(), environment)
}

func (r NetworkRule) HasExecutionSource(source string) bool {
	if len(r.ExecutionSources) == 0 {
		if agentUUID(source) {
			return r.Source == "Agent" || r.Source == All && r.Action == "Deny"
		}
		return r.Source == source || r.Source == All && (source != "Agent" || r.Action == "Deny")
	}
	return slices.Contains(r.ExecutionSources, source) || source == "Agent" &&
		slices.ContainsFunc(r.ExecutionSources, agentUUID) || agentUUID(source) && slices.Contains(r.ExecutionSources, "Agent")
}

func (r NetworkRule) protocols() []string {
	if len(r.Protocols) > 0 {
		return r.Protocols
	}
	return []string{r.Protocol}
}

func (r NetworkRule) protocolMatches(c ConnectionScope) bool {
	return slices.ContainsFunc(r.protocols(), func(p string) bool {
		return p == All || p == c.Protocol || p == "https" && c.Protocol == "secret-provider-https" && r.Action == "Deny"
	})
}

func (r NetworkRule) sourceMatches(c ConnectionScope) bool {
	if len(r.ExecutionSources) == 0 {
		return r.Source == c.Source || r.Source == All && (c.Source != "Agent" || r.Action == "Deny")
	}
	return slices.Contains(r.ExecutionSources, c.Source) ||
		c.Source == "Agent" && c.AgentID != "" && slices.Contains(r.ExecutionSources, c.AgentID)
}

func (r NetworkRule) sourceLabel() string {
	if len(r.ExecutionSources) == 0 {
		return r.Source
	}
	return strings.Join(r.ExecutionSources, ", ")
}

func (r NetworkRule) methodMatches(method string) bool {
	return len(r.HTTPMethods) == 0 || slices.Contains(r.HTTPMethods, method) || method == "" && r.Action == "Deny"
}

func (r *NetworkRule) normalizeScope() error {
	if r.ServiceID == "" || len(r.ServiceID) > 128 || len(r.Destinations) > 32 ||
		len(r.EnvironmentIDs) > 32 || len(r.ExecutionSources) > 32 || len(r.Protocols) > 16 ||
		len(r.HTTPMethods) > 2 {
		return errors.New("Select an explicit, bounded network policy scope.")
	}
	if len(r.Destinations) > 0 && (r.Destination != "" || r.DestinationType != "") ||
		len(r.Protocols) > 0 && r.Protocol != "" || len(r.EnvironmentIDs) > 0 && r.EnvironmentID != "" ||
		len(r.ExecutionSources) > 0 && r.Source != "" {
		return errors.New("Use either an individual field or a list for each policy dimension.")
	}
	for _, env := range r.Environments() {
		if env == "" || len(env) > 128 {
			return errors.New("Select an environment scope explicitly.")
		}
	}
	sources := r.ExecutionSources
	if len(sources) == 0 {
		sources = []string{r.Source}
	}
	agent := false
	for _, source := range sources {
		if source != "Core" && source != "Agent" && !(source == All && len(r.ExecutionSources) == 0) && !agentUUID(source) {
			return errors.New("Select Core, Agent health checks, or an Agent ID.")
		}
		if len(r.ExecutionSources) == 0 && agentUUID(source) {
			return errors.New("Specify Agent IDs in executionSources.")
		}
		agent = agent || source == "Agent" || agentUUID(source)
	}
	httpOnly := true
	for _, protocol := range r.protocols() {
		if !supportedPolicyProtocol(protocol) || agent && !agentPolicyProtocol(protocol) && !(r.Action == "Deny" && protocol == All) {
			return errors.New("Select a supported protocol. Agent sockets support TCP, TLS, HTTP and HTTPS.")
		}
		httpOnly = httpOnly && isPolicyHTTP(protocol)
		if protocol == "secret-provider-https" && r.Action == "Allow" &&
			(len(r.Destinations)+len(r.Protocols)+len(r.EnvironmentIDs)+len(r.ExecutionSources) > 0) {
			return errors.New("Secret provider grants require an exact origin, port, environment scope and Core execution.")
		}
	}
	if len(r.HTTPMethods) != 0 && !httpOnly {
		return errors.New("HTTP methods require HTTP or HTTPS protocols.")
	}
	for _, method := range r.HTTPMethods {
		if method != "GET" && method != "HEAD" {
			return errors.New("HTTP health checks support GET and HEAD.")
		}
	}
	for i, destination := range r.DestinationEntries() {
		if !httpOnly && (destination.PathPrefix != "" || destination.Type == "URL") {
			return errors.New("URL and path constraints require HTTP or HTTPS protocols.")
		}
		if err := destination.normalize(r.Action); err != nil {
			return err
		}
		if len(r.Destinations) > 0 {
			r.Destinations[i] = destination
		} else {
			r.Destination = destination.Value
		}
	}
	return nil
}

func isPolicyHTTP(protocol string) bool { return protocol == "http" || protocol == "https" }

func (d *NetworkDestination) normalize(action string) error {
	d.Value = strings.TrimSpace(d.Value)
	if len(d.Value) > 1024 || len(d.PathPrefix) > 512 || d.PathPrefix != "" &&
		(!plainPolicyPath(d.PathPrefix) || !strings.HasSuffix(d.PathPrefix, "/") || d.Type != "Hostname" && d.Type != "Wildcard") {
		return errors.New("Enter a canonical path prefix ending in / for a hostname or wildcard.")
	}
	switch d.Type {
	case "Hostname", "Wildcard":
		host := d.Value
		if d.Type == "Wildcard" {
			if !strings.HasPrefix(host, "*.") || !strings.Contains(strings.TrimPrefix(host, "*."), ".") {
				return errors.New("Enter a wildcard such as *.example.com.")
			}
			host = host[2:]
		}
		host, err := normalizeHost(host)
		if err != nil || !AgentHostname(host) {
			// Historical exact host entries may exist for loopback names. Mandatory
			// runtime protections still govern those entries.
			if err != nil || d.Type == "Wildcard" {
				return errors.New("Enter a valid DNS hostname.")
			}
			if _, err = netip.ParseAddr(host); err == nil {
				return errors.New("Select IP for a numeric address.")
			}
		}
		d.Value = host
		if d.Type == "Wildcard" {
			d.Value = "*." + host
		}
	case "IP":
		ip, err := netip.ParseAddr(d.Value)
		if err != nil || ip.Zone() != "" {
			return errors.New("Enter a valid IPv4 or IPv6 address.")
		}
		d.Value = ip.Unmap().String()
	case "CIDR":
		p, err := netip.ParsePrefix(d.Value)
		if err != nil || p.Addr().Is4In6() || p.Bits() == 0 && action == "Allow" {
			return errors.New("Enter a valid scoped IPv4 or IPv6 network.")
		}
		d.Value = p.Masked().String()
	case "URL":
		u, err := url.Parse(d.Value)
		if err != nil || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
			!isPolicyHTTP(u.Scheme) || strings.Contains(d.Value, "#") || !plainPolicyPath(u.EscapedPath()) {
			return errors.New("Enter an exact HTTP(S) URL with a canonical path and no credentials, query or fragment.")
		}
		host, err := normalizeHost(u.Hostname())
		port := u.Port()
		if port == "" {
			port = "80"
			if u.Scheme == "https" {
				port = "443"
			}
		}
		portNumber, portErr := strconv.Atoi(port)
		if err != nil || portErr != nil || portNumber < 1 || portNumber > 65535 {
			return errors.New("Enter a valid HTTP(S) hostname and port.")
		}
		u.Host = net.JoinHostPort(host, strconv.Itoa(portNumber))
		d.Value = u.String()
	default:
		return errors.New("Select Hostname, Wildcard, IP, CIDR or URL.")
	}
	return nil
}

func plainPolicyPath(path string) bool {
	return strings.HasPrefix(path, "/") && !strings.Contains(path, "//") &&
		!strings.ContainsAny(path, "%?#;\\\r\n\t ") && !slices.ContainsFunc(strings.Split(path, "/"), func(segment string) bool {
		return segment == "." || segment == ".."
	})
}

func (r NetworkRule) hasNumericDestination() bool {
	return slices.ContainsFunc(r.DestinationEntries(), func(d NetworkDestination) bool {
		return d.Type == "IP" || d.Type == "CIDR"
	})
}

func (r NetworkRule) destinationMatch(c ConnectionScope, ip netip.Addr, operation bool) destinationMatch {
	best := noDestination
	for _, d := range r.DestinationEntries() {
		if d.PathPrefix != "" && operation && (!isPolicyHTTP(c.Protocol) || !pathMatch(c.HTTPPath, d.PathPrefix, true, r.Action)) {
			continue
		}
		switch d.Type {
		case "Hostname":
			if d.Value == c.Host {
				best = hostnameDestination
			}
		case "Wildcard":
			if strings.HasPrefix(d.Value, "*.") && strings.HasSuffix(c.Host, d.Value[1:]) {
				best = hostnameDestination
			}
		case "IP":
			if ip.IsValid() && d.Value == ip.String() {
				return addressDestination
			}
		case "CIDR":
			if p, err := netip.ParsePrefix(d.Value); err == nil && p.Contains(ip) {
				return addressDestination
			}
		case "URL":
			u, err := url.Parse(d.Value)
			if err != nil || u.Hostname() != c.Host {
				continue
			}
			if !operation || u.Scheme == c.Protocol && u.Port() == strconv.Itoa(int(c.Port)) &&
				pathMatch(c.HTTPPath, u.EscapedPath(), false, r.Action) {
				best = hostnameDestination
			}
		}
	}
	return best
}

func pathMatch(request, rule string, prefix bool, action string) bool {
	path, _, _ := strings.Cut(request, "?")
	if !plainPolicyPath(path) {
		// An unrecognizable path cannot evade an otherwise applicable Deny.
		return action == "Deny"
	}
	if prefix {
		return strings.HasPrefix(path, rule)
	}
	return path == rule
}
