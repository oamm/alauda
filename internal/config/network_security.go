package config

import (
	"bytes"
	"errors"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/company/service-registry/internal/health"
	"gopkg.in/yaml.v3"
)

type NetworkSecurityConfig struct {
	ManagementMode    string                `yaml:"managementMode"`
	DeploymentCeiling *NetworkCeilingConfig `yaml:"deploymentCeiling"`
}

func validateNetworkSecurityYAML(raw []byte) error {
	var root yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&root); err != nil && err != io.EOF {
		return errors.New("invalid deployment YAML")
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("use a single deployment YAML document")
	}
	if len(root.Content) == 0 {
		return nil
	}
	if root.Content[0].Kind != yaml.MappingNode {
		return errors.New("deployment YAML requires a mapping")
	}
	lookup := func(node *yaml.Node, key string) *yaml.Node {
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				return node.Content[i+1]
			}
		}
		return nil
	}
	if h := lookup(root.Content[0], "health"); h != nil {
		if h.Kind != yaml.MappingNode {
			return errors.New("health configuration requires a mapping")
		}
		if n := lookup(h, "allowedNetworks"); n != nil && n.Tag == "!!null" {
			return errors.New("health.allowedNetworks cannot be null; use an explicit empty list for a restrictive boundary")
		}
	}
	if n := lookup(root.Content[0], "networkSecurity"); n != nil {
		if n.Kind != yaml.MappingNode {
			return errors.New("networkSecurity requires a mapping")
		}
		if mode := lookup(n, "managementMode"); mode != nil && (mode.Kind != yaml.ScalarNode || mode.Tag == "!!null" || mode.Value == "") {
			return errors.New("networkSecurity.managementMode requires an explicit supported mode")
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value != "managementMode" && n.Content[i].Value != "deploymentCeiling" {
				return errors.New("unknown networkSecurity configuration property")
			}
		}
		if ceiling := lookup(n, "deploymentCeiling"); ceiling != nil {
			if ceiling.Kind != yaml.MappingNode {
				return errors.New("networkSecurity.deploymentCeiling requires a mapping")
			}
			for i := 0; i+1 < len(ceiling.Content); i += 2 {
				if ceiling.Content[i].Value != "enabled" && ceiling.Content[i].Value != "allowedNetworks" {
					return errors.New("unknown networkSecurity.deploymentCeiling property")
				}
			}
			if networks := lookup(ceiling, "allowedNetworks"); networks != nil && networks.Tag == "!!null" {
				return errors.New("networkSecurity.deploymentCeiling.allowedNetworks cannot be null")
			}
		}
	}
	return nil
}

type NetworkCeilingConfig struct {
	Enabled         *bool    `yaml:"enabled"`
	AllowedNetworks []string `yaml:"allowedNetworks"`
}

func (c *Config) loadNetworkSecurityEnvironment() error {
	if v, present := os.LookupEnv("REGISTRY_NETWORK_MANAGEMENT_MODE"); present {
		c.NetworkSecurity.ManagementMode = v
	}
	if v, present := os.LookupEnv("REGISTRY_NETWORK_CEILING_ENABLED"); present {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return errors.New("REGISTRY_NETWORK_CEILING_ENABLED must be a boolean")
		}
		if c.NetworkSecurity.DeploymentCeiling == nil {
			c.NetworkSecurity.DeploymentCeiling = &NetworkCeilingConfig{}
		}
		c.NetworkSecurity.DeploymentCeiling.Enabled = &b
	}
	if v, present := os.LookupEnv("REGISTRY_NETWORK_CEILING_NETWORKS"); present {
		if c.NetworkSecurity.DeploymentCeiling == nil {
			c.NetworkSecurity.DeploymentCeiling = &NetworkCeilingConfig{}
		}
		c.NetworkSecurity.DeploymentCeiling.AllowedNetworks = []string{}
		if v != "" {
			for _, n := range strings.Split(v, ",") {
				c.NetworkSecurity.DeploymentCeiling.AllowedNetworks = append(c.NetworkSecurity.DeploymentCeiling.AllowedNetworks, strings.TrimSpace(n))
			}
		}
	}
	_, err := c.NetworkDeployment()
	return err
}

// An omitted ceiling preserves a legacy network boundary. Removing that
// independent operator boundary requires an explicit enabled:false declaration.
func (c *Config) NetworkDeployment() (*health.NetworkDeployment, error) {
	mode := c.NetworkSecurity.ManagementMode
	legacy := c.Health.AllowedNetworks != nil || c.Health.AllowedNetworksAsBoundary
	if mode == "" {
		if legacy {
			mode = health.DeploymentManaged
		} else {
			mode = health.RuntimeManaged
		}
	}
	if mode != health.DeploymentManaged && mode != health.RuntimeManaged {
		return nil, errors.New("networkSecurity.managementMode must be deployment-managed or runtime-managed")
	}
	out := &health.NetworkDeployment{ManagementMode: mode, CeilingNetworks: []string{}, AutomaticMode: c.NetworkSecurity.ManagementMode == ""}
	ceiling := c.NetworkSecurity.DeploymentCeiling
	if ceiling == nil {
		if legacy && mode == health.RuntimeManaged {
			out.CeilingEnabled = true
			out.CeilingNetworks = append(out.CeilingNetworks, c.Health.AllowedNetworks...)
		}
	} else {
		out.CeilingDeclared = true
		if ceiling.Enabled == nil {
			return nil, errors.New("networkSecurity.deploymentCeiling.enabled must be explicitly true or false")
		}
		out.CeilingEnabled = *ceiling.Enabled
		out.CeilingNetworks = append(out.CeilingNetworks, ceiling.AllowedNetworks...)
		if !out.CeilingEnabled && len(out.CeilingNetworks) > 0 {
			return nil, errors.New("a disabled networkSecurity.deploymentCeiling cannot declare allowedNetworks")
		}
	}
	for _, n := range out.CeilingNetworks {
		p, err := netip.ParsePrefix(n)
		if err != nil || p.Addr().Is4In6() {
			return nil, errors.New("networkSecurity.deploymentCeiling.allowedNetworks requires valid native IPv4/IPv6 CIDRs")
		}
	}
	return out, nil
}

// Databases predating runtime management retain deployment mode even when their
// old empty network list was omitted. Only a genuinely new database defaults to
// runtime mode; a stored legacy installation requires an explicit transition.
func (c *Config) ResolveNetworkManagement(s health.PolicySnapshot) {
	if c.NetworkSecurity.ManagementMode != "" {
		return
	}
	if s.Authorization != nil && s.Authorization.ManagementMode == health.DeploymentManaged || s.Authorization == nil && s.DeploymentFingerprint != "" {
		c.NetworkSecurity.ManagementMode = health.DeploymentManaged
	}
}

func (c *Config) CorePolicy(provider health.NetworkPolicyProvider) health.TargetPolicy {
	p := c.Health.CorePolicy(provider)
	d, err := c.NetworkDeployment()
	if err != nil {
		d = &health.NetworkDeployment{ManagementMode: "invalid"}
	}
	p.NetworkSecurity = d
	return p
}
